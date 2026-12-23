package server

import (
	"context"
	"encoding/json"
	"errors"

	pb "bbflow/internal/gen/bbflow/v1"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/protocol"
)

// The request context cancels reads. Once a command starts, server shutdown
// controls its lifetime, even if the client disconnects before the reply.
type workspaceAPI struct{ *Server }

func (s *workspaceAPI) GetServerInfo(context.Context, *pb.GetServerInfoRequest) (*pb.ServerInfo, error) {
	return bridge.ToServerInfo(s.info), nil
}

func (s *workspaceAPI) Stop(ctx context.Context, request *pb.StopRequest) (*pb.StopResult, error) {
	if request.Instance != s.info.Instance {
		return nil, errors.New("server instance changed; retry stop")
	}
	currentRPC(ctx).stop = true
	return &pb.StopResult{Stopping: true}, nil
}

func (s *workspaceAPI) UpdateCheck(ctx context.Context, request *pb.UpdateCheckRequest) (*pb.Checking, error) {
	err := s.checkNow()
	return &pb.Checking{Checking: err == nil}, err
}

func (s *workspaceAPI) UpdateStart(ctx context.Context, request *pb.UpdateStartRequest) (*pb.Updating, error) {
	var err error
	if request.PluginId != "" {
		err = s.startPluginUpdate(plugin.ID(request.PluginId), request.Version, request.Revision)
	} else {
		err = s.startUpdate(request.Version, request.Revision)
	}
	return &pb.Updating{Updating: err == nil}, err
}

func (s *workspaceAPI) Query(ctx context.Context, request *pb.QueryRequest) (*pb.QueryResult, error) {
	v, err := s.store.Query(ctx, request.Sql)
	if err != nil {
		return nil, err
	}
	result := &pb.QueryResult{Truncated: v.Truncated}
	for _, column := range v.Columns {
		result.Columns = append(result.Columns, protocol.WireText(column))
	}
	for _, row := range v.Rows {
		data, err := json.Marshal(row)
		if err != nil {
			return nil, err
		}
		result.Rows = append(result.Rows, data)
	}
	return result, nil
}

func (s *workspaceAPI) StorageReport(ctx context.Context, request *pb.StorageReportRequest) (*pb.StorageReport, error) {
	v, err := s.store.StorageReport(ctx)
	return bridge.ToStorageReport(v), err
}

func (s *workspaceAPI) ProjectList(ctx context.Context, request *pb.ProjectListRequest) (*pb.Projects, error) {
	result, err := s.store.Projects()
	out := &pb.Projects{}
	for _, v := range result {
		out.Projects = append(out.Projects, bridge.ToProject(v))
	}
	return out, err
}

func (s *workspaceAPI) ProjectAdd(ctx context.Context, request *pb.ProjectAddRequest) (*pb.Project, error) {
	v, err := s.addProject(request.Name, request.Workspace)
	return bridge.ToProject(v), err
}

func (s *workspaceAPI) ProjectEdit(ctx context.Context, request *pb.ProjectEditRequest) (*pb.Edited, error) {
	err := s.editProject(history.ProjectID(request.Project), request.Name, request.Workspace)
	return &pb.Edited{Edited: err == nil}, err
}

func (s *workspaceAPI) ProjectReorder(ctx context.Context, request *pb.ProjectReorderRequest) (*pb.Edited, error) {
	ids := make([]history.ProjectID, len(request.Projects))
	for i, id := range request.Projects {
		ids[i] = history.ProjectID(id)
	}
	err := s.store.ReorderProjects(ids)
	return &pb.Edited{Edited: err == nil}, err
}

func (s *workspaceAPI) ProjectRemove(ctx context.Context, request *pb.ProjectRemoveRequest) (*pb.Removed, error) {
	err := s.store.RemoveProject(history.ProjectID(request.Project))
	return &pb.Removed{Removed: err == nil}, err
}

func (s *workspaceAPI) WorkspaceInspect(ctx context.Context, request *pb.WorkspaceInspectRequest) (*pb.RepositoryInfo, error) {
	v := inspectRepository(ctx, request.Workspace)
	return bridge.ToRepositoryInfo(v), nil
}

func (s *workspaceAPI) ProjectDraft(ctx context.Context, request *pb.ProjectDraftRequest) (*pb.SessionDetail, error) {
	result, err := s.prepareProject(s.ctx, history.ProjectID(request.Project), history.SessionID(request.Parent))
	return bridge.ToSessionDetail(s.sessionDetail(result)), err
}

func (s *workspaceAPI) SessionFork(ctx context.Context, request *pb.SessionForkRequest) (*pb.SessionDetail, error) {
	result, err := s.forkSession(s.ctx, history.SessionID(request.Session))
	return bridge.ToSessionDetail(s.sessionDetail(result)), err
}

func (s *workspaceAPI) SessionConfig(ctx context.Context, req *pb.SessionConfigRequest) (*pb.SessionDetail, error) {
	request := bridge.FromSessionConfigRequest(req)
	if request.Preparation == nil {
		result, err := s.store.Session(request.Session)
		return bridge.ToSessionDetail(s.sessionDetail(result)), err
	}
	result, err := s.savePreparation(&request)
	return bridge.ToSessionDetail(s.sessionDetail(result)), err
}

func (s *workspaceAPI) SessionList(ctx context.Context, req *pb.SessionListRequest) (*pb.SessionPage, error) {
	// Groups bound the reply. An unfiltered read could list every project.
	if len(req.Groups) == 0 {
		return nil, errors.New("session-list needs groups")
	}
	v, err := s.listSessions(history.SessionFilter{
		Limit: int(req.Limit), Groups: req.Groups, Offset: int(req.Offset),
		Include: history.SessionID(req.Session), Archived: req.Archived,
	})
	return bridge.ToSessionPage(v), err
}

func (s *workspaceAPI) SessionRename(ctx context.Context, request *pb.SessionRenameRequest) (*pb.Renamed, error) {
	err := s.store.RenameSession(history.SessionID(request.Session), request.Name)
	if err == nil {
		s.titles.Add(1)
	}
	return &pb.Renamed{Renamed: err == nil}, err
}

// Preserve an explicit empty selection. Nil means stop the root session.
func sessionIDs(ids []string) []history.SessionID {
	result := make([]history.SessionID, len(ids))
	for i, id := range ids {
		result[i] = history.SessionID(id)
	}
	return result
}

func (s *workspaceAPI) SessionArchive(ctx context.Context, req *pb.SessionArchiveRequest) (*pb.Archived, error) {
	err := s.archiveSession(history.SessionID(req.Session), req.Archived, sessionIDs(req.Members))
	return &pb.Archived{Archived: req.Archived}, err
}

func (s *workspaceAPI) SessionPin(ctx context.Context, request *pb.SessionPinRequest) (*pb.Pinned, error) {
	err := s.store.SetSessionPinned(history.SessionID(request.Session), request.Pinned)
	return &pb.Pinned{Pinned: request.Pinned}, err
}

func (s *workspaceAPI) SessionReorderPins(ctx context.Context, request *pb.SessionReorderPinsRequest) (*pb.Edited, error) {
	err := s.store.ReorderPins(sessionIDs(request.Sessions))
	return &pb.Edited{Edited: err == nil}, err
}

func (s *workspaceAPI) SessionStop(ctx context.Context, request *pb.SessionStopRequest) (*pb.Stopped, error) {
	var members []history.SessionID
	if request.Members != nil {
		members = sessionIDs(request.Members.Ids)
	}
	stopped, err := s.stopRun(history.SessionID(request.Session), members, history.RunID(request.Run))
	return &pb.Stopped{Stopped: stopped}, err
}

func (s *workspaceAPI) SideTerminalStop(ctx context.Context, request *pb.SideTerminalStopRequest) (*pb.Stopped, error) {
	stopped, err := s.stopSide(history.SessionID(request.Session), request.Shell)
	return &pb.Stopped{Stopped: stopped}, err
}

func (s *workspaceAPI) SessionTerminals(ctx context.Context, request *pb.SessionTerminalsRequest) (*pb.Terminals, error) {
	result, err := s.terminals(history.SessionID(request.Session))
	out := &pb.Terminals{}
	for _, v := range result {
		out.Terminals = append(out.Terminals, bridge.ToTerminal(v))
	}
	return out, err
}

func (s *workspaceAPI) SessionHandoff(ctx context.Context, request *pb.SessionHandoffRequest) (*pb.Handoff, error) {
	v, err := s.handoffInfo(history.SessionID(request.Session))
	return bridge.ToHandoff(v), err
}

func (s *workspaceAPI) WorktreeRemove(ctx context.Context, request *pb.WorktreeRemoveRequest) (*pb.Removed, error) {
	err := s.removeWorktree(s.ctx, history.SessionID(request.Session))
	return &pb.Removed{Removed: err == nil}, err
}

func (s *workspaceAPI) ChatStart(ctx context.Context, req *pb.ChatStartRequest) (*pb.SessionDetail, error) {
	request := protocol.Start{Session: history.SessionID(req.Session), Revision: req.Revision, Message: req.Message}
	v, err := s.startChatDraft(s.ctx, &request)
	return bridge.ToSessionDetail(v), err
}

func inputs(values map[string]string) map[plugin.InputID]string {
	out := make(map[plugin.InputID]string, len(values))
	for k, v := range values {
		out[plugin.InputID(k)] = v
	}
	return out
}

func (s *workspaceAPI) ChatSend(ctx context.Context, req *pb.ChatSendRequest) (*pb.SessionDetail, error) {
	request := protocol.Continue{
		Session: history.SessionID(req.Session), LatestRun: history.RunID(req.LatestRun),
		Tool: req.Tool, Model: req.Model, Effort: req.Effort, Permission: req.Permission,
		Inputs: inputs(req.Inputs), Message: req.Message, Config: req.Config,
	}
	v, err := s.sendChat(&request)
	return bridge.ToSessionDetail(v), err
}

func (s *workspaceAPI) ChatSteer(ctx context.Context, req *pb.ChatSteerRequest) (*pb.Composer, error) {
	v, err := s.steerChat(history.SessionID(req.Session), history.RunID(req.Run), req.Revision)
	return bridge.ToComposer(v), err
}

func (s *workspaceAPI) ChatQueue(ctx context.Context, req *pb.ChatQueueRequest) (*pb.Composer, error) {
	v, err := s.queueChat(history.SessionID(req.Session), history.RunID(req.Run), req.Revision, req.Queued)
	return bridge.ToComposer(v), err
}

func (s *workspaceAPI) ChatPermission(ctx context.Context, request *pb.ChatPermissionRequest) (*pb.ChatAnswer, error) {
	err := s.connection(history.SessionID(request.Session)).Respond(history.RunID(request.Run), protocol.ChatPermissionID(request.Request), request.Allow)
	return &pb.ChatAnswer{Answered: err == nil}, err
}

func (s *workspaceAPI) ChatTurns(ctx context.Context, request *pb.ChatTurnsRequest) (*pb.ChatTurns, error) {
	v, err := s.chatTurnPage(ctx, history.SessionID(request.Session), history.RunID(request.Run), request.Since)
	return bridge.ToChatTurns(v), err
}

func (s *workspaceAPI) HistorySearch(ctx context.Context, req *pb.HistorySearchRequest) (*pb.SearchPage, error) {
	if req.Search == nil {
		return nil, errors.New("missing history search")
	}
	v, err := s.store.Search(ctx, bridge.FromSearchFilter(req.Search), s.liveRows)
	return bridge.ToSearchPage(v), err
}

func (s *workspaceAPI) HistoryContext(ctx context.Context, req *pb.HistoryContextRequest) (*pb.SearchContext, error) {
	if req.Context == nil {
		return nil, errors.New("missing history context")
	}
	v, err := s.store.SearchContext(ctx, bridge.FromRowContext(req.Context), s.liveRows)
	return bridge.ToSearchContext(v), err
}

func diffRequest(d *pb.DiffRequest) *protocol.DiffRequest {
	if d == nil {
		return nil
	}
	v := bridge.FromDiffRequest(d)
	return &v
}

func (s *workspaceAPI) WorkspaceBases(ctx context.Context, req *pb.WorkspaceBasesRequest) (*pb.WorkspaceBases, error) {
	v, err := s.workspaceBases(ctx, history.SessionID(req.Session))
	return bridge.ToWorkspaceBases(v), err
}

func (s *workspaceAPI) WorkspaceBaseSet(ctx context.Context, req *pb.WorkspaceBaseSetRequest) (*pb.WorkspaceBaseSetResult, error) {
	base, err := s.setWorkspaceBase(ctx, history.SessionID(req.Session), req.Base)
	return &pb.WorkspaceBaseSetResult{Base: base}, err
}

func (s *workspaceAPI) WorkspaceChanges(ctx context.Context, req *pb.WorkspaceChangesRequest) (*pb.WorkspaceChanges, error) {
	v, err := s.workspaceChanges(ctx, history.SessionID(req.Session), diffRequest(req.Diff))
	return bridge.ToWorkspaceChanges(v), err
}

func (s *workspaceAPI) WorkspaceFiles(ctx context.Context, request *pb.WorkspaceFilesRequest) (*pb.WorkspaceFiles, error) {
	v, err := s.workspaceFiles(ctx, history.SessionID(request.Session))
	return bridge.ToWorkspaceFiles(v), err
}

func (s *workspaceAPI) WorkspaceFolders(ctx context.Context, req *pb.WorkspaceFoldersRequest) (*pb.WorkspaceFolders, error) {
	v, err := s.workspaceFolders(ctx, history.SessionID(req.Session), diffRequest(req.Diff))
	return bridge.ToWorkspaceFolders(v), err
}

func (s *workspaceAPI) WorkspaceFile(ctx context.Context, req *pb.WorkspaceFileRequest) (*pb.WorkspaceFile, error) {
	file, err := s.workspaceFile(ctx, history.SessionID(req.Session), diffRequest(req.Diff))
	return bridge.ToWorkspaceFile(file), err
}

func (s *workspaceAPI) WorkspaceOpen(ctx context.Context, req *pb.WorkspaceOpenRequest) (*pb.Opened, error) {
	if currentRPC(ctx).remoteLogin != "" {
		return nil, errors.New("open the file from a local connection")
	}
	err := s.workspaceOpen(s.ctx, history.SessionID(req.Session), diffRequest(req.Diff))
	return &pb.Opened{Opened: err == nil}, err
}

func (s *workspaceAPI) WorkspaceReveal(ctx context.Context, req *pb.WorkspaceRevealRequest) (*pb.Revealed, error) {
	err := s.workspaceReveal(s.ctx, history.SessionID(req.Session), diffRequest(req.Diff))
	return &pb.Revealed{Revealed: err == nil}, err
}

func (s *workspaceAPI) ComposerDraft(ctx context.Context, req *pb.ComposerDraftRequest) (*pb.Composer, error) {
	var draft *protocol.Draft
	if req.Draft != nil {
		d := bridge.FromDraft(req.Draft)
		draft = &d
	}
	v, err := s.composerDraft(history.SessionID(req.Session), draft, req.Latest)
	return bridge.ToComposer(v), err
}

func (s *workspaceAPI) ComposerHandoff(ctx context.Context, request *pb.ComposerHandoffRequest) (*pb.Composer, error) {
	v, err := s.addHandoff(history.SessionID(request.Session), request.Revision)
	return bridge.ToComposer(v), err
}

func (s *workspaceAPI) ComposerSent(ctx context.Context, request *pb.ComposerSentRequest) (*pb.SentPage, error) {
	v, err := s.sentMessages(history.SessionID(request.Session), request.Revision)
	return bridge.ToSentPage(v), err
}

func (s *workspaceAPI) SettingsGet(ctx context.Context, request *pb.SettingsGetRequest) (*pb.Settings, error) {
	v, err := s.store.Settings()
	return bridge.ToSettings(v), err
}

func (s *workspaceAPI) SettingsSave(ctx context.Context, req *pb.SettingsSaveRequest) (*pb.Settings, error) {
	if req.Settings == nil {
		return nil, errors.New("missing settings")
	}
	if err := s.checkPort(int(req.Settings.Port)); err != nil {
		return nil, err
	}
	result, err := s.store.SaveSettings(bridge.FromSettings(req.Settings))
	if err != nil {
		return nil, err
	}
	s.updates.saved(result)
	s.remote.saved(result, currentRPC(ctx).conn)
	return bridge.ToSettings(result), nil
}

func (s *workspaceAPI) PluginList(ctx context.Context, request *pb.PluginListRequest) (*pb.PluginList, error) {
	v, err := s.listPlugins()
	return bridge.ToPluginList(v), err
}

func (s *workspaceAPI) PluginCheck(ctx context.Context, req *pb.PluginCheckRequest) (*pb.PluginCheck, error) {
	v, err := s.checkPlugin(req.Plugin)
	return bridge.ToPluginCheck(v), err
}

func (s *workspaceAPI) PluginAdd(ctx context.Context, req *pb.PluginAddRequest) (*pb.PluginAddResult, error) {
	v, err := s.addPlugin(req)
	return bridge.ToPluginAddResult(v), err
}

func (s *workspaceAPI) PluginRemove(ctx context.Context, request *pb.PluginRemoveRequest) (*pb.PluginRemoveResult, error) {
	v, err := s.removePlugin(plugin.ID(request.PluginId))
	return bridge.ToPluginRemoveResult(v), err
}

func (s *workspaceAPI) ToolPreview(ctx context.Context, req *pb.ToolPreviewRequest) (*pb.ToolPreview, error) {
	request := bridge.FromToolPreviewRequest(req)
	v, err := s.previewTool(&request)
	return bridge.ToToolPreview(v), err
}

func (s *workspaceAPI) ToolCheck(ctx context.Context, request *pb.ToolCheckRequest) (*pb.Installed, error) {
	installed, err := InstalledTools(ctx, s.programs())
	return &pb.Installed{Installed: installed}, err
}

func (s *workspaceAPI) ToolModels(ctx context.Context, request *pb.ToolModelsRequest) (*pb.ToolModels, error) {
	// A disconnect stops the list command.
	v, err := s.toolModels(ctx, request.ToolType, request.Refresh)
	return bridge.ToToolModels(v), err
}

func (s *workspaceAPI) ToolUsage(ctx context.Context, request *pb.ToolUsageRequest) (*pb.ToolUsage, error) {
	// A disconnect stops the usage check.
	v, err := s.toolUsage(ctx, request.ToolType, request.Refresh)
	return bridge.ToToolUsage(v), err
}

func (s *workspaceAPI) TitleTools(ctx context.Context, request *pb.TitleToolsRequest) (*pb.TitleTools, error) {
	v, err := s.listTitleTools()
	return bridge.ToTitleTools(v), err
}

func (s *workspaceAPI) TitleTest(ctx context.Context, req *pb.TitleTestRequest) (*pb.TitleTest, error) {
	if req.Settings == nil {
		return nil, errors.New("missing title tool")
	}
	choice := history.TitleChoice{Tool: req.Settings.TitleTool, Model: req.Settings.TitleModel, Effort: req.Settings.TitleEffort}
	v, err := s.testTitleTool(ctx, choice)
	return bridge.ToTitleTest(v), err
}

func (s *workspaceAPI) TitleToolSet(ctx context.Context, req *pb.TitleToolSetRequest) (*pb.TitleToolSet, error) {
	if req.Settings == nil {
		return nil, errors.New("missing title tool")
	}
	choice := history.TitleChoice{Tool: req.Settings.TitleTool, Model: req.Settings.TitleModel, Effort: req.Settings.TitleEffort}
	v, err := s.setTitleTool(ctx, choice)
	return bridge.ToTitleToolSet(v), err
}
