package server

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	pb "bbflow/internal/gen/bbflow/v1"
	"bbflow/internal/guard"
	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/protocol"
	agent "bbflow/internal/runtime"
)

// prepareProject creates a draft in a project. With parentID, it creates a sub-session
// draft in the family of that session, in the project of the family. Its default Git base
// is the current checkout of the managed worktree of the parent. See parentBase.
func (s *Server) prepareProject(ctx context.Context, projectID history.ProjectID, parentID history.SessionID) (history.Session, error) {
	s.launchMu.Lock()
	defer s.launchMu.Unlock()
	var parent history.Session
	var err error
	if parentID != "" {
		if parent, err = s.store.Session(parentID); err != nil {
			return history.Session{}, err
		}
		// A family has one level. A sub-session of a sub-session joins the same family.
		if parent.ParentID != "" {
			if parent, err = s.store.Session(parent.ParentID); err != nil {
				return history.Session{}, err
			}
		}
		if parent.ProjectID == "" {
			return history.Session{}, errors.New("this session has no project; add its project again before you add a sub-session")
		}
		projectID = parent.ProjectID
	}
	p, workspace, err := s.draftDefaults(ctx, projectID)
	if err != nil {
		return history.Session{}, err
	}
	if parent.ID == "" {
		return s.store.CreatePreparation("", workspace, projectID, p)
	}
	if base := parentBase(ctx, parent.Worktree); base != "" {
		p.Base = base
	}
	return s.store.CreateSubPreparation(parent.ID, workspace, projectID, p)
}

// hasChat tells if tool is on and its plugin has chat.
func hasChat(reg *plugin.Registry, tool history.Tool) bool {
	plug, err := history.SessionPlugin(reg, tool.Type)
	if err != nil || !tool.Enabled {
		return false
	}
	return plug.Manifest().Chat != nil
}

// chatTool returns the default tool when it has chat, or else the first enabled tool
// with chat in the order of the tool menu.
func (s *Server) chatTool(settings history.Settings) (string, bool) {
	reg, err := settings.Registry()
	if err != nil {
		return "", false
	}
	var first *history.Tool
	for i, tool := range settings.Tools {
		if !hasChat(reg, tool) {
			continue
		}
		if tool.ID == settings.DefaultTool {
			return tool.ID, true
		}
		if first == nil || strings.ToLower(tool.Name) < strings.ToLower(first.Name) {
			first = &settings.Tools[i]
		}
	}
	if first == nil {
		return "", false
	}
	return first.ID, true
}

// draftDefaults returns the preparation of a new draft in a project, with the defaults of
// Settings, and the project folder. The draft has the mode that the user chose last. It
// gets the choices of the default profile of the default tool. Without a default profile,
// it adds no options. In chat mode, a default tool without chat gives way to the first
// tool with chat. Without such a tool, the draft is a terminal session.
func (s *Server) draftDefaults(ctx context.Context, projectID history.ProjectID) (history.Preparation, string, error) {
	project, err := s.store.Project(projectID)
	if err != nil {
		return history.Preparation{}, "", err
	}
	settings, err := s.store.ToolSettings()
	if err != nil {
		return history.Preparation{}, "", err
	}
	p := history.Preparation{ToolID: settings.DefaultTool, ToolName: "Shell", Base: settings.Base}
	if settings.Chat {
		if id, ok := s.chatTool(settings); ok {
			p.ToolID, p.Chat = id, true
		}
	}
	for _, tool := range settings.Tools {
		if tool.ID == p.ToolID {
			p.ToolName, p.ToolType, p.Command = tool.Name, tool.Type, tool.Command
			if profile := tool.Default(); profile != nil {
				p.Model, p.Effort, p.Permission = profile.Model, profile.Effort, profile.Permission
			}
		}
	}
	workspace, err := agent.Canonical(project.Workspace)
	if err != nil {
		return history.Preparation{}, "", err
	}
	p.Worktree = settings.Worktree && inspectRepository(ctx, workspace).Available
	return p, workspace, nil
}

// forkSession creates the draft of a fork of a session, its source. The fork is a
// top-level session in the project of the source. It inherits the history of the source
// up to this time. See history.Session. The start of the draft writes that history to
// the handoff folder of the fork. The draft has the workspace choices of a sub-session:
// the workspace of the source, or a new worktree. The default Git base is the current
// checkout of the managed worktree of the source. See parentBase.
func (s *Server) forkSession(ctx context.Context, sourceID history.SessionID) (history.Session, error) {
	s.launchMu.Lock()
	defer s.launchMu.Unlock()
	source, err := s.store.Session(sourceID)
	if err != nil {
		return history.Session{}, err
	}
	if source.ProjectID == "" {
		return history.Session{}, errors.New("this session has no project; add its project again before you fork it")
	}
	p, workspace, err := s.draftDefaults(ctx, source.ProjectID)
	if err != nil {
		return history.Session{}, err
	}
	if base := parentBase(ctx, source.Worktree); base != "" {
		p.Base = base
	}
	return s.store.CreateFork(source.ID, forkTitle(source.DisplayTitle()), workspace, source.ProjectID, p)
}

// forkTitle names a fork after the title of its source, inside the rules of a session
// name: at most 200 characters, without control characters. A source without a title
// gives a fork without a title.
func forkTitle(source string) string {
	source = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, source))
	if source == "" {
		return ""
	}
	title := []rune("Fork of " + source)
	return strings.TrimSpace(string(title[:min(len(title), 200)]))
}

// parentBase returns the current branch of a managed worktree, or its commit when the
// checkout is detached. Thus a new worktree of a sub-session starts from the latest
// commit of its parent, also after the parent switched branches. When Git cannot read the
// checkout, for example after its removal, parentBase returns the branch that the
// worktree was created with. Without a worktree, it returns an empty string.
func parentBase(ctx context.Context, w *history.Worktree) string {
	if w == nil {
		return ""
	}
	if branch, err := git(ctx, w.Path, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil && branch != "" {
		return branch
	}
	if commit, err := git(ctx, w.Path, "rev-parse", "--verify", "HEAD"); err == nil && commit != "" {
		return commit
	}
	return w.Branch
}

func (s *Server) savePreparation(request *protocol.Configure) (history.Session, error) {
	s.launchMu.Lock()
	defer s.launchMu.Unlock()
	if request.Preparation == nil {
		return history.Session{}, errors.New("missing launch settings")
	}
	session, err := s.store.Session(request.Session)
	if err != nil {
		return history.Session{}, err
	}
	if session.Preparation == nil || session.Preparation.State != history.PreparationDraft {
		return history.Session{}, errors.New("session already started; reload the session")
	}
	p, edit := *session.Preparation, request.Preparation
	// A change of the tool copies its name, type, and command. The view sends the model,
	// the effort, and the permission mode, also the defaults of a newly selected tool.
	if edit.ToolID != p.ToolID {
		p.ToolID, p.ToolName, p.ToolType, p.Command = edit.ToolID, "Shell", "", ""
		settings, err := s.store.ToolSettings()
		if err != nil {
			return history.Session{}, err
		}
		if edit.ToolID == "" {
			if err = shellChoice(settings); err != nil {
				return history.Session{}, err
			}
		} else {
			tool, err := enabledTool(settings, edit.ToolID)
			if err != nil {
				return history.Session{}, err
			}
			p.ToolName, p.ToolType, p.Command = tool.Name, tool.Type, tool.Command
		}
	}
	p.Revision, p.Worktree, p.Base, p.Branch = edit.Revision, edit.Worktree, edit.Base, edit.Branch
	p.Model, p.Effort, p.Permission = edit.Model, edit.Effort, edit.Permission
	p.Inputs = plugin.FilledInputs(edit.Inputs)
	changed := p.Chat != edit.Chat
	p.Chat = edit.Chat
	saved, err := s.store.SavePreparation(session.ID, request.Name, p)
	if err == nil && changed && !request.KeepDefaultMode {
		err = s.store.SetDraftMode(p.Chat)
	}
	return saved, err
}

// Claim launch before filesystem or process changes. After a lost connection, only
// reattach. Reconnect and restart must not repeat a possibly delivered command.
//
// message names the draft revision that the startup command passes to the agent as its
// first message, or zero. See firstMessage. chatStart tells that the request starts a
// chat, which must match the mode of the draft.
func (s *Server) launchPrepared(ctx context.Context, id history.SessionID, revision, message int64, size protocol.Size, chatStart bool) (history.Session, *agent.Launch, error) {
	session, err := s.store.Session(id)
	if err != nil {
		return session, nil, err
	}
	p := session.Preparation
	if session.Archived {
		return session, nil, errors.New("restore this draft before starting it")
	}
	if p == nil || p.State != history.PreparationDraft || p.Revision != revision {
		return session, nil, errors.New("session already started or launch settings changed; reload the session")
	}
	if p.Chat != chatStart {
		return session, nil, errors.New("the mode of this draft changed; reload the session")
	}
	// A sub-session without a worktree starts in the current workspace of its parent. The
	// parent has its launch workspace only after its first terminal started. A launch that
	// stopped before that keeps the project folder as its workspace.
	workspace := session.Workspace
	if session.ParentID != "" && !p.Worktree {
		parent, err := s.store.Session(session.ParentID)
		if err != nil {
			return session, nil, err
		}
		if parent.Run == nil {
			return session, nil, errors.New("start the parent session first, or choose a new worktree")
		}
		workspace = parent.Workspace
	}
	// A fork without a worktree starts in the current workspace of its source.
	if session.ForkSource != "" && !p.Worktree {
		source, err := s.store.Session(session.ForkSource)
		if err != nil {
			return session, nil, err
		}
		if _, err = agent.Canonical(source.Workspace); err != nil {
			return session, nil, fmt.Errorf("the workspace of the source session is not available: %w; choose a new worktree", err)
		}
		workspace = source.Workspace
	}
	// Read the inherited history of a fork before the claim. A failure then keeps the
	// draft.
	var histories []handoffHistory
	if session.ForkSource != "" {
		if histories, err = s.handoffHistories(session); err != nil {
			return session, nil, fmt.Errorf("read the history of the fork: %w", err)
		}
	}
	var command string
	choices := history.Choices{Model: p.Model, Effort: p.Effort, Permission: p.Permission}
	var plug *plugin.Plugin
	var m plugin.Manifest
	var settings history.Settings
	mode := plugin.ModeTerminal
	if p.ToolType == "" {
		command = p.Command
	} else {
		var reg *plugin.Registry
		reg, settings, err = s.registry()
		if err != nil {
			return session, nil, err
		}
		if plug, err = history.SessionPlugin(reg, p.ToolType); err != nil {
			return session, nil, fmt.Errorf("%w; edit the draft and choose another tool before starting", err)
		}
		m = plug.Manifest()
		// A chat turn has the arguments of its own mode, so its command starts from the
		// CLI path of the tool, not from the terminal command that the draft saved.
		base := p.Command
		if mode = m.SessionMode(p.Chat); mode == plugin.ModeChat {
			base = plugin.BaseCommand(m, mode, settings.PluginPath(m.ID))
		}
		if err = plugin.ValidateChoices(m, mode, p.Model, p.Effort, p.Permission); err != nil {
			return session, nil, fmt.Errorf("the launch options of this draft are no longer valid for %s: %w; choose them again before starting", m.Name, err)
		}
		if err = plugin.ValidateInputs(m, p.Inputs, true); err != nil {
			return session, nil, err
		}
		command = plugin.WithChoices(m, mode, base, p.Model, p.Effort, p.Permission, p.Inputs)
	}
	var chat *agent.Chat
	if p.Chat {
		folder := ""
		if session.ForkSource != "" {
			folder = s.handoff(session).Folder
		}
		if command, chat, err = s.chatLaunch(m, command, choices, "", folder, message); err != nil {
			return session, nil, err
		}
	}
	// Check the message, the length of its command, and the startup steps before the
	// claim. A failure then keeps the draft.
	var first *firstMessage
	if message != 0 {
		if first, err = s.firstMessage(session, m, mode, settings, p.ToolID, message); err != nil {
			return session, nil, err
		}
		if inCommand(m, mode) {
			if err = plugin.ValidateCommand(plugin.WithMessage(m, mode, command, first.file)); err != nil {
				return session, nil, err
			}
		}
	}
	startup, err := s.startup(id, m, mode, choices, p.Inputs, first)
	if err != nil {
		return session, nil, err
	}
	run, err := prepareRun(&protocol.Run{Workspace: workspace, Title: session.Title, Command: command, Size: size}, chat)
	if err != nil {
		return session, nil, err
	}
	source, err := agent.Canonical(run.Workspace)
	if err != nil {
		return session, nil, err
	}
	run.Workspace = source
	if err = s.store.SetPreparationState(id, revision, history.PreparationDraft, history.PreparationCreating); err != nil {
		return session, nil, err
	}
	if p.Worktree {
		var worktree history.Worktree
		run.Workspace, worktree, err = s.createWorktree(ctx, id, source, p.Base, p.Branch)
		if err != nil {
			// Return to preparation only if no checkout could have been created.
			current, readErr := s.store.Session(id)
			if readErr == nil && (current.Worktree == nil || current.Worktree.State == history.WorktreeRemoved) {
				err = errors.Join(err, s.store.SetPreparationState(id, revision, history.PreparationCreating, history.PreparationDraft))
			} else {
				err = errors.Join(err, s.store.SetPreparationState(id, revision, history.PreparationCreating, history.PreparationInterrupted))
			}
			return session, nil, err
		}
		session.Worktree = &worktree
	}
	// The workspace is known only now. A sub-session without its own worktree can start
	// in the managed worktree of its parent.
	if !chat.UsesACP() {
		run.Command = s.trustWorktree(plug, run.Command, run.Workspace)
	}
	// The handoff folder of a fork names the launch workspace, so write it now. The new
	// agent reads the inherited history there.
	if histories != nil {
		histories[0].Session.Workspace, histories[0].Session.Worktree = run.Workspace, session.Worktree
		if err = s.replaceHandoff(id, handoffFiles(histories, s.info, time.Now().UTC())); err != nil {
			// Without a new worktree, the start changed nothing else. Return to the draft,
			// so that the user can start the fork again with the same cutoff.
			state := history.PreparationDraft
			if p.Worktree {
				state = history.PreparationInterrupted
			}
			return session, nil, errors.Join(fmt.Errorf("write the handoff folder: %w", err), s.store.SetPreparationState(id, revision, history.PreparationCreating, state))
		}
		run.Handoff = s.handoff(session).Folder
	}
	// A startup step of the terminal types a message that the command does not pass.
	if first != nil && (inCommand(m, mode) || chat.UsesACP()) {
		if err = s.sendAtStart(run, m, mode, command, first); err != nil {
			return session, nil, errors.Join(err, s.store.SetPreparationState(id, revision, history.PreparationCreating, history.PreparationInterrupted))
		}
	}
	run.ToolType = m.ID
	run.Startup = startup
	// Each launch records the derived title, also under a user title. A session from
	// before the upgrade has none, so it never gets an automatic title. The title names
	// the project folder, also for a sub-session in the workspace of its parent.
	autoTitle := p.ToolName + " · " + filepath.Base(source)
	if workspace != session.Workspace {
		autoTitle = p.ToolName + " · " + filepath.Base(session.Workspace)
	}
	if run.Title == "" {
		run.Title = autoTitle
	}
	run.Tool, run.ToolID, run.Inputs = p.ToolName, p.ToolID, p.Inputs
	run.Choices = choices
	if err = s.store.SetLaunchWorkspace(id, autoTitle, run.Workspace); err != nil {
		return session, nil, err
	}
	if err = s.store.SetPreparationState(id, revision, history.PreparationCreating, history.PreparationLaunched); err != nil {
		return session, nil, err
	}
	session.Workspace, session.AutoTitle = run.Workspace, autoTitle
	session.Preparation.State = history.PreparationLaunched
	return session, run, nil
}

// refreshPreparedBase fetches the remote-tracking base of a worktree draft. It runs
// before launchMu, so that a slow remote does not delay other launches. A fetch changes
// only the remote-tracking ref. launchPrepared still checks the draft and its revision.
// See refreshBase for the problem and the error.
func (s *Server) refreshPreparedBase(ctx context.Context, id history.SessionID, revision int64) (string, error) {
	session, err := s.store.Session(id)
	if err != nil {
		return "", nil
	}
	p := session.Preparation
	if p == nil || !p.Worktree || p.State != history.PreparationDraft || p.Revision != revision || session.Archived {
		return "", nil
	}
	return refreshBase(ctx, session.Workspace, p.Base)
}

// startKeepalive is the interval of running statuses before the session message. The
// browser closes a request with no reply after 12 seconds. A base fetch and a checkout
// can take longer. Tests make it shorter.
var startKeepalive = 5 * time.Second

// keepStarting sends a running status to the starting view at each interval until the
// returned function stops it. The function returns after the last send.
func keepStarting(conn *protocol.Conn) func() {
	done, finished := make(chan struct{}), make(chan struct{})
	guard.Go("start status", func() {
		defer close(finished)
		ticker := time.NewTicker(startKeepalive)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				conn.Send(&pb.Event{Body: &pb.Event_Status{Status: string(protocol.StatusRunning)}})
			}
		}
	})
	return func() { close(done); <-finished }
}

func (s *Server) startPrepared(ctx context.Context, conn *protocol.Conn, request *protocol.Start) {
	attach, err := s.prepareStart(ctx, conn, request)
	if err != nil {
		viewError(conn, err)
		return
	}
	attach()
}

// prepareStart prepares the launch of a draft and returns the function that attaches
// the view. The view gets the start statuses until prepareStart returns, also after a
// panic.
func (s *Server) prepareStart(ctx context.Context, conn *protocol.Conn, request *protocol.Start) (func(), error) {
	// The deferred calls run in reverse order. Thus the statuses stop outside launchMu,
	// and a slow view does not delay other launches.
	defer keepStarting(conn)()
	problem, err := s.refreshPreparedBase(ctx, request.Session, request.Revision)
	if err != nil {
		return nil, err
	}
	s.launchMu.Lock()
	defer s.launchMu.Unlock()
	session, run, err := s.launchPrepared(ctx, request.Session, request.Revision, request.Message, request.Size, false)
	if err != nil {
		return nil, err
	}
	return s.sessionAttachment(ctx, conn, session, run, baseNotice(problem, session.Worktree)), nil
}

// startChatDraft starts a chat draft with the first turn. The reply comes after the
// worktree and the process start, with the new run, and the turn then runs without a
// view.
func (s *Server) startChatDraft(ctx context.Context, request *protocol.Start) (protocol.SessionDetail, error) {
	problem, err := s.refreshPreparedBase(ctx, request.Session, request.Revision)
	if err != nil {
		return protocol.SessionDetail{}, err
	}
	s.launchMu.Lock()
	defer s.launchMu.Unlock()
	session, run, err := s.launchPrepared(ctx, request.Session, request.Revision, request.Message, protocol.Size{}, true)
	if err != nil {
		return protocol.SessionDetail{}, err
	}
	if err = s.startChat(session, run, 0); err != nil {
		return protocol.SessionDetail{}, err
	}
	if session, err = s.store.Session(session.ID); err != nil {
		return protocol.SessionDetail{}, err
	}
	detail := s.sessionDetail(session)
	detail.Notice = baseNotice(problem, session.Worktree)
	return detail, nil
}
