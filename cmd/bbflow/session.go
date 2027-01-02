package main

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"strings"

	"bbflow/internal/client"
	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/history"
	"bbflow/internal/protocol"
)

const sessionUsage = `Usage:
  bbflow [--dir DIR] session list [--project NAME] [--archived] [--json]
  bbflow [--dir DIR] session show SESSION
  bbflow [--dir DIR] session create (--project NAME | --parent SESSION) [OPTIONS]
  bbflow [--dir DIR] session configure [OPTIONS] SESSION
  bbflow [--dir DIR] session start [OPTIONS] (--project NAME | --parent SESSION | SESSION)
  bbflow [--dir DIR] session fork [--draft] [OPTIONS] SESSION
  bbflow [--dir DIR] session continue [OPTIONS] SESSION
  bbflow [--dir DIR] session send [--now|--queue] [OPTIONS] SESSION [TEXT]
  bbflow [--dir DIR] session attach [--fit] SESSION
  bbflow [--dir DIR] session rename SESSION TITLE
  bbflow [--dir DIR] session pin|unpin SESSION
  bbflow [--dir DIR] session archive [--yes] SESSION
  bbflow [--dir DIR] session restore SESSION
  bbflow [--dir DIR] session stop [--family] [--yes] SESSION

Use the full session ID from list. show prints the session as JSON.
Put flags before session IDs. Use - for text from stdin.
Draft options: --name TITLE --mode terminal|chat --worktree[=false] --base REF --branch NAME
Launch options: --tool NAME --profile NAME --model MODEL --effort LEVEL
                --permission MODE --input KEY=VALUE (repeatable)
Message options: --message TEXT --attach FILE (repeatable) --handoff
Use --send-draft to submit saved content with start, continue or send.
send takes text as an argument. A live shell can execute that text.
Use send --now to update a running built-in Codex or Claude Code chat turn.
send --queue saves one follow-up for the next turn after a successful result.
Both use the current launch settings and exclude --handoff.
continue and send keep the session mode and workspace.
Launches print the ID and leave the session running. Ctrl+] detaches a view.
--fit resizes the shared terminal to this view.
An empty title clears the user title. Pin a top-level session to pin its family.
Archive and restore include sub-sessions.
Stop ends the terminal, chat turn or idle ACP agent.
Use --family to stop a top-level session and its sub-sessions together.`

func sessionCommand(target client.Target, args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Println(sessionUsage)
		return nil
	}
	action := args[0]
	flags := flag.NewFlagSet("session "+action, flag.ContinueOnError)
	flags.Usage = func() { fmt.Println(sessionUsage) }
	var archived, json, yes, family bool
	var project string
	want := 1
	if action == "list" {
		flags.Func("project", "project name", func(value string) error {
			project = strings.TrimSpace(value)
			if project == "" {
				return errors.New("provide a project name")
			}
			return nil
		})
	}
	switch action {
	case "create", "configure", "start", "fork", "continue", "send":
		return launchCommand(target, action, flags, args[1:])
	case "attach":
		fit := flags.Bool("fit", false, "resize the shared terminal")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 1 || flags.Arg(0) == "" {
			return errors.New(sessionUsage)
		}
		return attachSession(target, flags.Arg(0), *fit)
	case "list":
		want = 0
		flags.BoolVar(&archived, "archived", false, "list archived sessions")
		flags.BoolVar(&json, "json", false, "print JSON")
	case "show", "pin", "unpin", "restore":
	case "rename":
		want = 2
	case "stop", "archive":
		flags.BoolVar(&yes, "yes", false, "skip confirmation")
		if action == "stop" {
			flags.BoolVar(&family, "family", false, "stop the family")
		}
	default:
		return fmt.Errorf("unknown session command %q\n%s", action, sessionUsage)
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != want || (want > 0 && flags.Arg(0) == "") {
		return errors.New(sessionUsage)
	}
	id := flags.Arg(0)
	switch action {
	case "list":
		return listSessions(target, project, archived, json)
	case "show":
		detail, err := readSession(target, id)
		if err != nil {
			return err
		}
		var name string
		if detail.ProjectID != "" {
			projects, err := listProjects(target)
			if err != nil {
				return err
			}
			for _, p := range projects {
				if p.ID == detail.ProjectID {
					name = p.Name
					break
				}
			}
		}
		return printJSON(struct {
			protocol.SessionDetail
			Project string `json:"project"`
		}{detail, name})
	case "rename":
		_, err := client.Call(target, rpc.WorkspaceServiceClient.SessionRename, &pb.SessionRenameRequest{Session: id, Name: flags.Arg(1)})
		return err
	case "pin", "unpin":
		_, err := client.Call(target, rpc.WorkspaceServiceClient.SessionPin, &pb.SessionPinRequest{Session: id, Pinned: action == "pin"})
		return err
	case "archive", "restore":
		req := &pb.SessionArchiveRequest{Session: id, Archived: action == "archive"}
		if req.Archived {
			children, err := sessionChildren(target, id)
			if err != nil {
				return err
			}
			req.Members = children
			if len(children) > 0 && !yes {
				fmt.Printf("Archive %s and its sub-sessions %s?\n", id, strings.Join(children, ", "))
				if err = confirm("archive"); err != nil {
					return err
				}
			}
		}
		_, err := client.Call(target, rpc.WorkspaceServiceClient.SessionArchive, req)
		return err
	case "stop":
		req := &pb.SessionStopRequest{Session: id}
		ids := []string{id}
		if family {
			children, err := sessionChildren(target, id)
			if err != nil {
				return err
			}
			ids = append(ids, children...)
			req.Members = &pb.Family{Ids: ids}
		}
		if !yes {
			fmt.Printf("Stop the terminals, chat turns and idle ACP agents in %s?\n", strings.Join(ids, ", "))
			if err := confirm("stop"); err != nil {
				return err
			}
		}
		result, err := client.Call(target, rpc.WorkspaceServiceClient.SessionStop, req)
		if err == nil && !result.Stopped {
			fmt.Println("No terminal, chat turn or idle ACP agent stopped.")
		}
		return err
	}
	return nil
}

func readSession(target client.Target, id string) (protocol.SessionDetail, error) {
	reply, err := client.Call(target, rpc.WorkspaceServiceClient.SessionConfig, &pb.SessionConfigRequest{Session: id})
	return bridge.FromSessionDetail(reply), err
}

// Include the whole family even if the parent is outside the first page.
func sessionChildren(target client.Target, id string) ([]string, error) {
	parent, err := readSession(target, id)
	if err != nil || parent.ParentID != "" {
		return nil, err
	}
	group := string(parent.ProjectID)
	if parent.Pinned {
		group = history.PinnedGroup
	}
	page, err := client.Call(target, rpc.WorkspaceServiceClient.SessionList, &pb.SessionListRequest{Groups: []string{group}, Session: id, Limit: 1})
	if err != nil {
		return nil, err
	}
	var children []string
	found := false
	for _, s := range page.Sessions {
		if s.Id == id {
			found = true
		}
		if s.ParentId == id {
			children = append(children, s.Id)
		}
	}
	if !found && !parent.Archived {
		return nil, errors.New("session group changed, check session list")
	}
	return children, nil
}

func listSessions(target client.Target, project string, archived, json bool) error {
	projects, err := listProjects(target)
	if err != nil {
		return err
	}
	names := map[history.ProjectID]string{}
	var groups []string
	// Pinned sessions leave their project group. Read them even with --project.
	if !archived {
		groups = append(groups, history.PinnedGroup)
	}
	if project != "" {
		p, err := findProject(projects, project)
		if err != nil {
			return err
		}
		projects = []history.Project{p}
	} else {
		groups = append(groups, "")
	}
	for _, p := range projects {
		names[p.ID] = p.Name
		groups = append(groups, string(p.ID))
	}
	type row struct {
		protocol.SessionInfo
		Project string `json:"project"`
	}
	rows := []row{}
	seen := map[history.SessionID]bool{}
	for _, group := range groups {
		req := &pb.SessionListRequest{Groups: []string{group}, Archived: archived, Limit: history.MaxSessionLimit}
		for {
			page, err := client.Call(target, rpc.WorkspaceServiceClient.SessionList, req)
			if err != nil {
				return err
			}
			for _, wire := range page.Sessions {
				s := bridge.FromSessionInfo(wire)
				name, match := names[s.ProjectID]
				if s.Context || seen[s.ID] || (project != "" && !match) {
					continue
				}
				seen[s.ID] = true
				rows = append(rows, row{s, name})
			}
			if len(page.More) == 0 {
				break
			}
			req.Offset += req.Limit
		}
	}
	if json {
		return printJSON(rows)
	}
	for _, s := range rows {
		fmt.Printf("%s\t%s\t%s\t%s\n", s.ID, s.Project, s.Status, listField(cmp.Or(s.Title, s.AutoTitle)))
	}
	return nil
}
