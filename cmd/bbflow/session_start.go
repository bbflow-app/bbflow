package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"bbflow/internal/client"
	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/history"
	"bbflow/internal/protocol"
	"golang.org/x/term"
)

func terminalSize() *pb.Size {
	size := &pb.Size{Cols: 80, Rows: 24}
	if cols, rows, err := term.GetSize(int(os.Stdout.Fd())); err == nil && cols > 0 && rows > 0 {
		size = &pb.Size{Cols: uint32(min(512, max(20, cols))), Rows: uint32(min(256, max(5, rows)))}
	}
	return size
}

// Leave the view as soon as the server accepts the launch. A session event
// does not confirm that the agent is ready or that a startup step ran.
func startTerminal(target client.Target, id string, control *pb.Control) (string, error) {
	conn, err := target.Connect(control)
	if err != nil {
		return "", fmt.Errorf("check session show before trying again: %w", err)
	}
	defer conn.Close()
	for {
		conn.SetReadDeadline(time.Now().Add(30 * time.Second))
		event, err := conn.Receive()
		if err != nil {
			return "", fmt.Errorf("launch outcome unknown, check session show: %w", err)
		}
		if problem := event.GetError(); problem != "" {
			return "", errors.New(problem)
		}
		if opened := event.GetSession(); opened != nil && opened.Session == id && opened.Active {
			return opened.Notice, nil
		}
		if event.GetStatus() == "" {
			return "", errors.New("unexpected launch reply, check session show")
		}
	}
}

type launchOptions struct {
	project, parent, title, mode, base, branch string
	tool, profile, model, effort, permission   string
	worktree, draft, sendDraft, handoff        bool
	now, queue                                 bool
	message                                    string
	files                                      []string
	inputs                                     map[string]string
	set                                        map[string]bool
}

func launchCommand(target client.Target, action string, flags *flag.FlagSet, args []string) error {
	o := launchOptions{inputs: map[string]string{}, set: map[string]bool{}}
	if action == "create" || action == "start" {
		flags.StringVar(&o.project, "project", "", "project name")
		flags.StringVar(&o.parent, "parent", "", "parent session")
	}
	if action == "fork" {
		flags.BoolVar(&o.draft, "draft", false, "save without starting")
	}
	if action != "continue" && action != "send" {
		flags.StringVar(&o.title, "name", "", "session title")
		flags.StringVar(&o.mode, "mode", "", "terminal or chat")
		flags.BoolVar(&o.worktree, "worktree", false, "use a Git worktree")
		flags.StringVar(&o.base, "base", "", "base ref")
		flags.StringVar(&o.branch, "branch", "", "new branch")
	}
	flags.StringVar(&o.tool, "tool", "", "tool name")
	flags.StringVar(&o.profile, "profile", "", "profile name")
	flags.StringVar(&o.model, "model", "", "model")
	flags.StringVar(&o.effort, "effort", "", "effort")
	flags.StringVar(&o.permission, "permission", "", "permission mode")
	flags.Func("input", "launch input", func(pair string) error {
		key, value, ok := strings.Cut(pair, "=")
		if !ok || key == "" {
			return errors.New("use --input KEY=VALUE")
		}
		if _, dup := o.inputs[key]; dup {
			return fmt.Errorf("duplicate input %q", key)
		}
		o.inputs[key] = value
		return nil
	})
	if action == "start" || action == "continue" || action == "send" {
		flags.BoolVar(&o.sendDraft, "send-draft", false, "submit the saved message")
	}
	if action == "send" {
		flags.BoolVar(&o.now, "now", false, "send to the running chat turn")
		flags.BoolVar(&o.queue, "queue", false, "queue for the next chat turn")
	} else {
		flags.StringVar(&o.message, "message", "", "message text")
	}
	flags.BoolVar(&o.handoff, "handoff", false, "include the handoff prompt")
	flags.Func("attach", "file", func(path string) error { o.files = append(o.files, path); return nil })
	if err := flags.Parse(args); err != nil {
		return err
	}
	flags.Visit(func(f *flag.Flag) { o.set[f.Name] = true })
	newDraft := o.set["project"] || o.set["parent"]
	want := 1
	if newDraft {
		want = 0
	}
	if action == "send" && flags.NArg() == 2 {
		want = 2
		o.message = flags.Arg(1)
		o.set["message"] = true
	}
	if flags.NArg() != want || (want > 0 && flags.Arg(0) == "") || (action == "create" && !newDraft) ||
		(o.set["project"] && (o.set["parent"] || strings.TrimSpace(o.project) == "")) || (o.set["parent"] && o.parent == "") ||
		(o.sendDraft && (newDraft || o.set["message"] || len(o.files) > 0)) ||
		(action == "configure" && flags.NFlag() == 0) || (action == "send" && !o.hasMessage()) {
		return errors.New(sessionUsage)
	}
	if o.set["mode"] && o.mode != "terminal" && o.mode != "chat" {
		return errors.New("use --mode terminal or --mode chat")
	}
	if o.now && o.queue {
		return errors.New("choose either --now or --queue")
	}
	if (o.now || o.queue) && (o.choicesChanged() || o.handoff) {
		return errors.New("--now and --queue cannot change launch settings or include --handoff")
	}
	if (o.branch != "" || o.base != "") && o.set["worktree"] && !o.worktree {
		return errors.New("a base or branch needs a worktree")
	}
	if o.message == "-" {
		data, err := io.ReadAll(io.LimitReader(os.Stdin, (64<<10)+1))
		if err != nil {
			return err
		}
		o.message = string(data)
	}
	if o.set["message"] && strings.TrimSpace(o.message) == "" {
		return errors.New("provide a nonempty message")
	}
	if len(o.files) > 8 || len(o.message) > 64<<10 || !utf8.ValidString(o.message) {
		return errors.New("provide up to 64 KiB of UTF-8 text and 8 files")
	}
	session, err := o.open(target, action, flags.Arg(0))
	if err != nil {
		return err
	}
	if err = o.run(target, action, session); err != nil {
		return fmt.Errorf("session %s: %w", session.ID, err)
	}
	fmt.Println(session.ID)
	return nil
}

func (o launchOptions) open(target client.Target, action, id string) (protocol.SessionDetail, error) {
	var draft *pb.SessionDetail
	var err error
	switch {
	case action == "fork":
		draft, err = client.Call(target, rpc.WorkspaceServiceClient.SessionFork, &pb.SessionForkRequest{Session: id})
	case o.project != "" || o.parent != "":
		req := &pb.ProjectDraftRequest{Parent: o.parent}
		if o.project != "" {
			projects, e := listProjects(target)
			if e != nil {
				return protocol.SessionDetail{}, e
			}
			project, e := findProject(projects, strings.TrimSpace(o.project))
			if e != nil {
				return protocol.SessionDetail{}, e
			}
			req.Project = string(project.ID)
		}
		draft, err = client.Call(target, rpc.WorkspaceServiceClient.ProjectDraft, req)
	default:
		return readSession(target, id)
	}
	if err != nil {
		return protocol.SessionDetail{}, fmt.Errorf("create draft: %w (check session list before trying again)", err)
	}
	return bridge.FromSessionDetail(draft), nil
}

func (o launchOptions) choicesChanged() bool {
	return o.set["tool"] || o.set["profile"] || o.set["model"] || o.set["effort"] || o.set["permission"] || o.set["input"]
}

func (o launchOptions) choices(target client.Target, c *pb.PreparationConfig) error {
	if o.set["tool"] || o.set["profile"] {
		settings, err := loadSettings(target)
		if err != nil {
			return err
		}
		var selected history.Tool
		for _, t := range settings.Tools {
			if (o.set["tool"] && t.Name == o.tool) || (!o.set["tool"] && t.ID == c.ToolId) {
				selected = t
				break
			}
		}
		if selected.ID == "" {
			if !o.set["tool"] || o.tool != "Shell" || o.set["profile"] {
				return errors.New("choose an enabled tool by name")
			}
		} else if !selected.Enabled {
			return fmt.Errorf("tool %q is disabled", selected.Name)
		}
		var profile *history.Profile
		if selected.ID != c.ToolId {
			c.ToolId, c.Model, c.Effort, c.Permission, c.Inputs = selected.ID, "", "", "", nil
			profile = selected.Default()
		}
		if o.set["profile"] {
			profile = nil
			for i, p := range selected.Profiles {
				if p.Name == o.profile {
					profile = &selected.Profiles[i]
					break
				}
			}
			if profile == nil {
				return fmt.Errorf("unknown profile %q for %s", o.profile, selected.Name)
			}
		}
		if profile != nil {
			c.Model, c.Effort, c.Permission = profile.Model, profile.Effort, profile.Permission
		}
	}
	if o.set["model"] {
		c.Model = o.model
	}
	if o.set["effort"] {
		c.Effort = o.effort
	}
	if o.set["permission"] {
		c.Permission = o.permission
	}
	if c.Inputs == nil {
		c.Inputs = map[string]string{}
	}
	for k, v := range o.inputs {
		c.Inputs[k] = v
	}
	return nil
}

func (o launchOptions) run(target client.Target, action string, session protocol.SessionDetail) error {
	id := string(session.ID)
	p := session.Preparation
	if action == "send" || action == "continue" {
		return o.followup(target, action, session)
	}
	if p == nil || p.State != history.PreparationDraft || session.Archived {
		return errors.New("session must be an unarchived draft")
	}
	if o.choicesChanged() || o.set["name"] || o.set["worktree"] || o.set["base"] || o.set["branch"] || o.set["mode"] {
		title := session.Title
		if o.set["name"] {
			title = o.title
		}
		c := bridge.ToPreparationConfig(protocol.PreparationConfig{Revision: p.Revision, ToolID: p.ToolID, Model: p.Model, Effort: p.Effort, Permission: p.Permission, Inputs: p.Inputs, Chat: p.Chat, Worktree: p.Worktree, Base: p.Base, Branch: p.Branch})
		if err := o.choices(target, c); err != nil {
			return err
		}
		if o.set["mode"] {
			chat := o.mode == "chat"
			c.Chat = &chat
		}
		if o.set["worktree"] {
			c.Worktree = o.worktree
		}
		if o.set["base"] {
			c.Base = o.base
		}
		if o.set["branch"] {
			c.Branch = o.branch
		}
		if o.base != "" || o.branch != "" {
			c.Worktree = true
		}
		if !c.Worktree {
			c.Branch = ""
		}
		saved, err := client.Call(target, rpc.WorkspaceServiceClient.SessionConfig, &pb.SessionConfigRequest{Session: id, Name: title, Preparation: c})
		if err != nil {
			return err
		}
		p = bridge.FromSessionDetail(saved).Preparation
		if p == nil {
			return errors.New("missing saved launch settings")
		}
	}
	message, err := o.prepareMessage(target, id, p.ToolID)
	if err != nil || action == "create" || action == "configure" || o.draft {
		return err
	}
	if p.Chat {
		if message == 0 {
			return errors.New("a chat needs a first message")
		}
		reply, err := client.CallWithin(target, rpc.WorkspaceServiceClient.ChatStart, &pb.ChatStartRequest{Session: id, Revision: p.Revision, Message: message}, 5*time.Minute)
		return launchResult(reply.GetNotice(), err)
	}
	start := &pb.Start{Session: id, Size: terminalSize(), Revision: p.Revision, Message: message}
	return launchResult(startTerminal(target, id, &pb.Control{Body: &pb.Control_SessionStart{SessionStart: start}}))
}

func launchResult(notice string, err error) error {
	if err != nil {
		return fmt.Errorf("%w (check session show before trying again)", err)
	}
	if notice != "" {
		fmt.Fprintln(os.Stderr, notice)
	}
	return nil
}

func (o launchOptions) followup(target client.Target, action string, session protocol.SessionDetail) error {
	id := string(session.ID)
	chat := session.Preparation != nil && session.Preparation.Chat
	run := session.Run
	if session.Archived || run == nil {
		return errors.New("choose a started, unarchived session")
	}
	if o.now || o.queue {
		if !chat || run.Status.Ended() {
			return errors.New("--now and --queue require a running chat turn")
		}
		if o.now && !session.CanSteer {
			return errors.New("--now requires a running built-in Codex or Claude Code chat turn")
		}
		return o.sendDuringTurn(target, id, string(run.ID))
	}
	if !chat && action == "send" {
		if run.Status.Ended() {
			return errors.New("terminal ended, use session continue")
		}
		if o.choicesChanged() {
			return errors.New("a live terminal cannot change launch settings")
		}
		message, err := o.prepareMessage(target, id, "")
		if err != nil {
			return err
		}
		return submitTerminal(target, id, string(run.ID), message)
	}
	if chat && action == "continue" {
		return errors.New("use session send for a chat")
	}
	if !run.Status.Ended() {
		if session.CanSteer {
			return errors.New("use --now for the running turn or --queue for the next turn")
		}
		if chat {
			return errors.New("wait for the current turn to end or use --queue for the next turn")
		}
		return errors.New("the current run must end first")
	}
	list, err := client.Call(target, rpc.WorkspaceServiceClient.SessionTerminals, &pb.SessionTerminalsRequest{Session: id})
	if err != nil {
		return err
	}
	if len(list.Terminals) == 0 {
		return errors.New("missing last run")
	}
	last := list.Terminals[len(list.Terminals)-1]
	if last.Run != string(run.ID) {
		return errors.New("the latest run changed")
	}
	if last.ToolId == nil && !o.set["tool"] {
		return errors.New("choose a tool with --tool")
	}
	c := &pb.PreparationConfig{ToolId: last.GetToolId(), Inputs: last.Inputs, Model: last.Choices.GetModel(), Effort: last.Choices.GetEffort(), Permission: last.Choices.GetPermission()}
	if err = o.choices(target, c); err != nil {
		return err
	}
	message, err := o.prepareMessage(target, id, c.ToolId)
	if err != nil {
		return err
	}
	if chat {
		reply, err := client.CallWithin(target, rpc.WorkspaceServiceClient.ChatSend, &pb.ChatSendRequest{Session: id, LatestRun: last.Run, Tool: c.ToolId, Model: c.Model, Effort: c.Effort, Permission: c.Permission, Inputs: c.Inputs, Message: message}, 5*time.Minute)
		return launchResult(reply.GetNotice(), err)
	}
	next := &pb.Continue{Session: id, LatestRun: last.Run, Size: terminalSize(), Tool: c.ToolId, Model: c.Model, Effort: c.Effort, Permission: c.Permission, Inputs: c.Inputs, Message: message}
	return launchResult(startTerminal(target, id, &pb.Control{Body: &pb.Control_SessionContinue{SessionContinue: next}}))
}
