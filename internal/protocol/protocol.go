// Package protocol defines messages between bbflow's local clients and server.
package protocol

import (
	"bbflow/internal/history"
	"bbflow/internal/plugin"
)

const Version = "bbflow/86"
const MaxMessage = 16 << 20

// UploadPath is the HTTP path of an upload. In an upload, ProtocolHeader carries Version,
// and InstanceHeader carries the instance ID of the server that the client expects.
const UploadPath = "/upload"
const ProtocolHeader = "Bbflow-Protocol"
const InstanceHeader = "Bbflow-Instance"

// SessionStatus is the one status that the UI shows for a session. The server derives
// it. See SessionInfo.
type SessionStatus string

const (
	StatusDraft   SessionStatus = "draft"
	StatusRunning SessionStatus = "running"
	StatusWaiting SessionStatus = "waiting"
	StatusIdle    SessionStatus = "idle"
	StatusEnded   SessionStatus = "ended"
)

// StartupState is the state of the startup steps of a terminal, in a startup message.
// See plugin.Step.
type StartupState string

const (
	StartupWaiting StartupState = "waiting" // The steps wait for the CLI.
	StartupDone    StartupState = "done"    // Each step typed its value.
	StartupStopped StartupState = "stopped" // The steps stopped before the last one.
)

// UpdateState is the state of an update offer. See Update.
type UpdateState string

const (
	UpdateAvailable UpdateState = "available"
	UpdateUpdating  UpdateState = "updating"
)

type Size struct {
	Rows uint16 `json:"rows"`
	Cols uint16 `json:"cols"`
}

type Run struct {
	Command   string `json:"command,omitempty"`
	Workspace string `json:"workspace"`
	Title     string `json:"title"`
	Size      Size   `json:"size"`
}

// The server owns command and workspace snapshots. Forms cannot supply these fields.
// Model, Effort, and Permission are the choices of the draft. An empty value selects
// the default of the CLI. Inputs holds the values of the launch inputs of the plugin.
type PreparationConfig struct {
	Revision   int64                     `json:"revision"`
	ToolID     string                    `json:"toolId"`
	Model      string                    `json:"model"`
	Effort     string                    `json:"effort"`
	Permission string                    `json:"permission"`
	Inputs     map[plugin.InputID]string `json:"inputs,omitempty"`
	Chat       bool                      `json:"chat,omitempty"`
	Worktree   bool                      `json:"worktree"`
	Base       string                    `json:"base"`
	Branch     string                    `json:"branch"`
}

type RepositoryInfo struct {
	Available bool   `json:"available"`
	Root      string `json:"root"`
	Head      string `json:"head"`
	Branch    string `json:"branch"`
	Reason    string `json:"reason"`
}

type Configure struct {
	KeepDefaultMode bool               `json:"keepDefaultMode,omitempty"`
	Session         history.SessionID  `json:"session,omitempty"`
	Name            string             `json:"name,omitempty"`
	Preparation     *PreparationConfig `json:"preparation,omitempty"`
}

type Start struct {
	Session  history.SessionID `json:"session,omitempty"`
	Revision int64             `json:"revision,omitempty"`
	Message  int64             `json:"message,omitempty"`
	Size     Size              `json:"size,omitempty"`
}

type Continue struct {
	Config     map[string]string         `json:"config,omitempty"`
	Session    history.SessionID         `json:"session,omitempty"`
	LatestRun  history.RunID             `json:"latestRun,omitempty"` // The latest run that the view saw.
	Message    int64                     `json:"message,omitempty"`
	Size       Size                      `json:"size,omitempty"`
	Tool       string                    `json:"tool,omitempty"` // A tool ID from Settings. Empty selects Shell.
	Model      string                    `json:"model,omitempty"`
	Effort     string                    `json:"effort,omitempty"`
	Permission string                    `json:"permission,omitempty"`
	Inputs     map[plugin.InputID]string `json:"inputs,omitempty"`
}

type Preview struct {
	ToolType   string                    `json:"toolType,omitempty"` // The plugin ID of tool-models, tool-usage, and tool-preview.
	Base       string                    `json:"base,omitempty"`
	Path       string                    `json:"path,omitempty"`
	TitleTool  string                    `json:"titleTool,omitempty"`
	Chat       bool                      `json:"chat,omitempty"`
	Model      string                    `json:"model,omitempty"`
	Effort     string                    `json:"effort,omitempty"`
	Permission string                    `json:"permission,omitempty"`
	Inputs     map[plugin.InputID]string `json:"inputs,omitempty"`
}

// DiffRequest selects the changes and a file in the workspace of the request session.
// Baseline is "base" for the changes since the session base, "head" for the
// uncommitted changes, or "commit" for the commits from From to To. An empty To ends
// the "commit" changes at the current files. An empty baseline selects "base" when it
// is available. Path and OldPath are relative to the session workspace. OldPath names
// the old side of a rename. Folders names the folders of a folder list. An empty folder
// path names the workspace folder.
type DiffRequest struct {
	Baseline string   `json:"baseline,omitempty"`
	From     string   `json:"from,omitempty"`
	To       string   `json:"to,omitempty"`
	Path     string   `json:"path,omitempty"`
	OldPath  string   `json:"oldPath,omitempty"`
	Folders  []string `json:"folders,omitempty"`
}

// Baseline identifies the old side of a diff. Commit is the empty tree in a
// repository without commits. For the "commit" kind, From is the oldest commit that
// the diff includes, and Commit is its first parent. To is the newest commit that the
// diff includes. Without To, the new side is the current files.
type Baseline struct {
	Kind   string `json:"kind"`
	Label  string `json:"label"`
	Commit string `json:"commit"`
	From   string `json:"from,omitempty"`
	To     string `json:"to,omitempty"`
}

// Base is the start of the "base" baseline. Branch names the branch of a merge
// base. Fixed marks a commit chosen by ID. Otherwise the worktree supplies the commit.
type Base struct {
	Commit string `json:"commit"`
	Branch string `json:"branch,omitempty"`
	Fixed  bool   `json:"fixed,omitempty"`
}

// WorkspaceBases lists the choices for the session diff. Selected is a full branch
// ref or a commit ID. An empty value uses the session default.
type WorkspaceBases struct {
	Selected       string       `json:"selected"`
	WorktreeCommit string       `json:"worktreeCommit"`
	Branches       []DiffBranch `json:"branches"`
	Truncated      bool         `json:"truncated"`
}

type DiffBranch struct {
	Ref    string `json:"ref"`
	Commit string `json:"commit"`
}

// Commit is one commit of the list. Files counts the files that the commit changes in
// the session workspace.
type Commit struct {
	ID      string `json:"id"`
	Subject string `json:"subject"`
	Files   int    `json:"files"`
}

// WorkspaceChanges lists the changed files of a session workspace. Repository is
// false, with a reason, for a folder that Git does not manage. Base is present when the
// "base" baseline is available. Commits lists the commits since the base, newest
// first. MoreCommits reports that older commits are not in the list. Added and Removed
// are -1 when they are unknown.
type WorkspaceChanges struct {
	Repository  bool          `json:"repository"`
	Reason      string        `json:"reason,omitempty"`
	BaseWarning string        `json:"baseWarning,omitempty"`
	Base        *Base         `json:"base,omitempty"`
	Baseline    Baseline      `json:"baseline"`
	Commits     []Commit      `json:"commits"`
	MoreCommits bool          `json:"moreCommits,omitempty"`
	Files       []ChangedFile `json:"files"`
	Truncated   bool          `json:"truncated"`
}

// ChangedFile is one changed path. Status is the Git status letter: A, M, D, R, or T.
// An untracked file has Untracked. Its status is A, or M when the baseline has the
// path, for example after `git rm --cached`.
type ChangedFile struct {
	Path      string `json:"path"`
	OldPath   string `json:"oldPath,omitempty"`
	Status    string `json:"status"`
	Added     int    `json:"added"`
	Removed   int    `json:"removed"`
	Binary    bool   `json:"binary,omitempty"`
	Untracked bool   `json:"untracked,omitempty"`
}

// WorkspaceFiles lists the paths that Git tracks or does not ignore.
type WorkspaceFiles struct {
	Repository bool     `json:"repository"`
	Reason     string   `json:"reason,omitempty"`
	Paths      []string `json:"paths"`
	Truncated  bool     `json:"truncated"`
}

// WorkspaceFolders lists the entries of the requested folders, in request order.
// IgnoreError holds the first Git failure that kept the server from marking ignored
// entries. The entries are still complete.
type WorkspaceFolders struct {
	Folders     []WorkspaceFolder `json:"folders"`
	IgnoreError string            `json:"ignoreError,omitempty"`
}

// WorkspaceFolder lists one folder. Missing reports that the path is not a folder now.
// Truncated reports that the folder has more entries than the reply holds.
type WorkspaceFolder struct {
	Path      string        `json:"path"`
	Missing   bool          `json:"missing,omitempty"`
	Entries   []FolderEntry `json:"entries"`
	Truncated bool          `json:"truncated,omitempty"`
}

// FolderEntry is one name in a folder. Kind is "folder", "file", "symlink", or "other"
// for a special file. Ignored reports that Git ignores the entry.
type FolderEntry struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Ignored bool   `json:"ignored,omitempty"`
}

// WorkspaceFile holds both sides of one file. Old comes from the baseline commit. New
// comes from the To commit of the baseline, or else from the current workspace files.
// Without Git, Baseline is empty and Old is missing. Changes holds the changed lines
// when both sides are text and Git is available. It is nil otherwise.
type WorkspaceFile struct {
	Path     string       `json:"path"`
	Baseline Baseline     `json:"baseline"`
	Old      FileSide     `json:"old"`
	New      FileSide     `json:"new"`
	Changes  []LineChange `json:"changes"`
}

// LineChange is one block of changed lines that Git found between the two sides. Lines
// count from 0, and each range ends before its To line. An empty range on one side is
// an insertion or a deletion at that line.
type LineChange struct {
	OldFrom int `json:"oldFrom"`
	OldTo   int `json:"oldTo"`
	NewFrom int `json:"newFrom"`
	NewTo   int `json:"newTo"`
}

// FileSide is one version of a file. State is "text", "missing", "binary", "image",
// "tooLarge", or "other" for a directory, a submodule, or a special file. Text is set
// only for "text". MediaType and Data are set only for "image", which is binary data in
// a format that the file views show. A symlink holds its target text, as in Git.
type FileSide struct {
	State     string `json:"state"`
	Text      string `json:"text,omitempty"`
	MediaType string `json:"mediaType,omitempty"`
	Data      []byte `json:"data,omitempty"`
	Size      int64  `json:"size"`
	Symlink   bool   `json:"symlink,omitempty"`
}

// Drafts contain editable text and attachments. They are not agent messages. Pending
// means that an input write may have occurred. Clients must never retry it
// automatically.
type Draft struct {
	Revision    int64   `json:"revision"`
	Text        string  `json:"text"`
	Attachments []int64 `json:"attachments"`
	Pending     bool    `json:"pending"`
}

type Attachment struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	MediaType string `json:"mediaType"`
	Size      int    `json:"size"`
	Path      string `json:"path"`
}

// Composer holds a whole draft and its attachment metadata. Rejected is set only in a
// save reply. It reports that the server kept a send from another view and did not
// store the save. The reply then holds the latest draft.
type Composer struct {
	Draft       Draft        `json:"draft"`
	Attachments []Attachment `json:"attachments"`
	Rejected    bool         `json:"rejected,omitempty"`
	Queued      bool         `json:"queued,omitempty"`
}

// SentMessage is one send from the message editor. It is derived from the pending draft
// revision that the editor saves before it writes input. Confirmed reports that the
// editor got an input receipt and then cleared the draft. A receipt does not confirm
// that the application accepted the message.
type SentMessage struct {
	Revision    int64        `json:"revision"`
	Created     string       `json:"created"`
	Text        string       `json:"text"`
	Attachments []Attachment `json:"attachments"`
	Confirmed   bool         `json:"confirmed"`
}

// SentPage lists sent messages, newest first. More reports older messages.
type SentPage struct {
	Messages []SentMessage `json:"messages"`
	More     bool          `json:"more"`
}

// Handoff identifies the folder that bbflow writes before it starts a new terminal in
// an ended session, or the first terminal of a fork, and the prompt that points a new
// agent to it. Available reports that the prompt can be used now: the folder has a
// README, the latest terminal ended, or the session is the draft of a fork. The next start
// writes the folder. Offer
// reports that a view puts the prompt at the top of the message by itself: the latest
// terminal ended and the draft did not change after that, or the session is the draft of
// a fork with no saved draft. Resume is the tool ID whose next chat turn resumes the
// native session of the chat, or empty. A chat turn with another tool starts a new
// native session, so a view puts the prompt in its message. AlternatePrompt
// lets the view recognize sent messages that used the other chat wording.
type Handoff struct {
	Folder          string `json:"folder"`
	Prompt          string `json:"prompt"`
	Available       bool   `json:"available"`
	Offer           bool   `json:"offer"`
	Resume          string `json:"resume,omitempty"`
	AlternatePrompt string `json:"alternatePrompt,omitempty"`
}

// Terminal is one terminal of a session. Each terminal is one run. Number counts from 1
// in start order. A new terminal has no run ID until its process starts. Tool is empty
// when the start event of an older run has no tool. ToolID is the tool ID of Settings,
// and empty for Shell. It is nil when the start event of an older run has no tool ID.
// Inputs holds the values of the launch inputs that the start event recorded. Choices
// are the model, the effort, and the permission mode of the run. They are nil when the
// start event of an older run has none.
type Terminal struct {
	Number  int                       `json:"number"`
	Run     history.RunID             `json:"run"`
	Tool    string                    `json:"tool"`
	ToolID  *string                   `json:"toolId,omitempty"`
	Choices *history.Choices          `json:"choices,omitempty"`
	Inputs  map[plugin.InputID]string `json:"inputs,omitempty"`
	Status  history.RunStatus         `json:"status"`
	Started string                    `json:"started"`
	Ended   string                    `json:"ended"`
}

type NativeSessionID = history.NativeSessionID
type ChatStep = history.ChatStep
type ChatStepKind = history.ChatStepKind

const (
	ChatThinking = history.ChatThinking
	ChatText     = history.ChatText
	ChatTool     = history.ChatTool
)

// ChatAgent describes only the current connection. Recorded requests cannot be answered.
type ChatAgent struct {
	Tool     string           `json:"tool"`
	Run      history.RunID    `json:"run"`
	Options  []ChatOption     `json:"options"`
	Commands []ChatCommand    `json:"commands"`
	Requests []ChatPermission `json:"requests"`
}

type ChatOptionID string

type ChatOption struct {
	ID       ChatOptionID `json:"id"`
	Name     string       `json:"name"`
	Category string       `json:"category"`
	Current  string       `json:"current"`
	Values   []ChatValue  `json:"values"`
}

type ChatValue struct {
	Value string `json:"value"`
	Name  string `json:"name"`
}

type ChatCommand struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Hint        string `json:"hint"`
}

type ChatPermissionID string

type ChatPermission struct {
	ID      ChatPermissionID `json:"id"`
	Title   string           `json:"title"`
	Input   string           `json:"input"`
	Allow   bool             `json:"allow"`
	ForTurn bool             `json:"forTurn,omitempty"`
}

// ChatTurns is a page of chat-turns: turns in start order, and More when earlier turns
// exist. Through is the last run event sequence covered by a latest page.
type ChatTurns struct {
	Agent   *ChatAgent `json:"agent,omitempty"`
	Turns   []ChatTurn `json:"turns"`
	More    bool       `json:"more"`
	Through int64      `json:"through"`
}

// ChatTurn is one message and its result in a chat. Tool and ToolID name the
// tool of the run. ToolType is its plugin ID when the settings still have the tool, or
// when the turn is the first one. Message is the sent message of the turn, or nil. Result tells that the
// CLI printed its result, and Reply is that result. Problem holds the output lines that
// are not events, for example an error of the CLI, when the run ended without a result.
// Omitted counts the earliest steps that a page leaves out of a large turn.
type ChatTurn struct {
	Commands   []ChatCommand     `json:"commands,omitempty"`
	Number     int               `json:"number"`
	Run        history.RunID     `json:"run"`
	Status     history.RunStatus `json:"status"`
	Started    string            `json:"started"`
	Ended      string            `json:"ended"`
	Tool       string            `json:"tool"`
	ToolID     string            `json:"toolId"`
	ToolType   string            `json:"toolType,omitempty"`
	Choices    *history.Choices  `json:"choices,omitempty"`
	Message    *SentMessage      `json:"message,omitempty"`
	Native     NativeSessionID   `json:"native,omitempty"`
	Steps      []ChatStep        `json:"steps"`
	Reply      string            `json:"reply"`
	Result     bool              `json:"result"`
	ReplyError bool              `json:"replyError,omitempty"`
	Denials    []string          `json:"denials,omitempty"`
	DurationMS int64             `json:"durationMs,omitempty"`
	Problem    string            `json:"problem,omitempty"`
	Omitted    int               `json:"omitted,omitempty"`
}

// SessionDetail is a session with its Status.
type SessionDetail struct {
	history.Session
	Status SessionStatus `json:"status"`
	// Notice is a warning of a chat-start, such as a base that the server could not fetch.
	Notice string `json:"notice,omitempty"`
}

// SessionPage lists the requested groups. More names the groups with more families.
type SessionPage struct {
	Sessions []SessionInfo    `json:"sessions"`
	More     []string         `json:"more"`
	Totals   map[string]int32 `json:"totals"`
}

// SessionInfo is a session summary. Status is draft, running, idle, or ended. The
// server derives it. Running means that a live terminal had application output in the
// last seconds, or that the session starts. Idle means a live terminal without recent
// output. It does not mean that the application is ready for input. Pinned is true for
// a pinned top-level session, also in Archived, which ignores pins.
type SessionInfo struct {
	Archived    bool                 `json:"archived"`
	Pinned      bool                 `json:"pinned"`
	ParentID    history.SessionID    `json:"parentId"`
	Context     bool                 `json:"context,omitempty"`
	Preparation *history.Preparation `json:"preparation,omitempty"`
	Worktree    *history.Worktree    `json:"worktree,omitempty"`
	ProjectID   history.ProjectID    `json:"projectId"`
	ID          history.SessionID    `json:"id"`
	Title       string               `json:"title"`
	AutoTitle   string               `json:"autoTitle"`
	Workspace   string               `json:"workspace"`
	Updated     string               `json:"updated"`
	Status      SessionStatus        `json:"status"`
	RunStatus   history.RunStatus    `json:"runStatus,omitempty"` // The stored status of the latest run. Empty without a run.
	Viewers     int                  `json:"viewers"`
}

// ToolModels is the model list of a plugin. Loaded is the time of the list command in
// RFC 3339 format. It is empty for a static list.
type ToolModels struct {
	plugin.Catalog
	Loaded string `json:"loaded"`
}

// ToolUsage is the reply of tool-usage: the last usage report of a plugin. Checked is
// the time of the report in RFC 3339 format, and it is empty without a report. Error is
// the error of the last check. With a report, the report is then from an earlier check.
type ToolUsage struct {
	Type string `json:"type"`
	plugin.UsageReport
	Checked string `json:"checked,omitempty"`
	Error   string `json:"error,omitempty"`
}

// PluginList is the reply of plugin-list: the active built-in and external plugins and
// the current plugin revision of the server.
type PluginList struct {
	Revision int64               `json:"revision"`
	Plugins  []plugin.Descriptor `json:"plugins"`
}

// ToolPreview is the reply of tool-preview: the exact startup or title command built by
// the server, or a validation error for the supplied path or options.
type ToolPreview struct {
	Command string `json:"command"`
	Error   string `json:"error,omitempty"`
}

// PluginCheck is the reply of plugin-check for a manifest that plugin-add accepts.
// Plugin describes its capabilities. Update tells that a plugin with its ID is
// installed. Session is its startup command without options, and Title is its title
// command with the default model and effort. Models and Usage are its models.command
// and usage.command. Reset is set when the update makes saved defaults invalid. It
// tells which ones, and plugin-add then needs resetInvalidDefaults.
type PluginCheck struct {
	Tools   []plugin.Descriptor `json:"tools,omitempty"`
	Updates string              `json:"updates,omitempty"`
	Plugin  plugin.Descriptor   `json:"plugin"`
	Update  bool                `json:"update,omitempty"`
	Session string              `json:"session,omitempty"`
	Title   string              `json:"title,omitempty"`
	Models  string              `json:"models,omitempty"`
	Usage   string              `json:"usage,omitempty"`
	Reset   string              `json:"reset,omitempty"`
}

// PluginAddResult is the reply of plugin-add.
type PluginAddResult struct {
	Settings        history.Settings `json:"settings"`
	Added           bool             `json:"added"`
	PluginsRevision int64            `json:"pluginsRevision"`
}

// PluginRemoveResult is the reply of plugin-remove. TitleReset is true when removing the
// plugin reset automatic titles back to none.
type PluginRemoveResult struct {
	Settings        history.Settings `json:"settings"`
	Name            string           `json:"name"`
	TitleReset      bool             `json:"titleReset,omitempty"`
	PluginsRevision int64            `json:"pluginsRevision"`
}

// TitleTool is a built-in or external plugin that can make automatic session titles.
// Command is the command with the default model and effort. Type is the plugin ID when
// the title tool accepts model and effort options. Model and Effort are the defaults.
type TitleTool struct {
	ID      string        `json:"id"`
	Name    string        `json:"name"`
	Origin  plugin.Origin `json:"origin,omitempty"`
	Command string        `json:"command"`
	Type    string        `json:"type,omitempty"`
	Model   string        `json:"model,omitempty"`
	Effort  string        `json:"effort,omitempty"`
}

// TitleTools lists the title tools. Sample is the message that a title test sends.
type TitleTools struct {
	Tools  []TitleTool `json:"tools"`
	Sample string      `json:"sample"`
}

// TitleTest is the title that a title test made from the sample message.
type TitleTest struct {
	Title string `json:"title"`
}

// TitleToolSet holds the settings after a title tool change, and the title of its test.
// Title is empty for none, which has no test.
type TitleToolSet struct {
	Settings history.Settings `json:"settings"`
	Title    string           `json:"title"`
}

// Release is the release check state of the server. Version is the version of the
// running server. CanUpdate is false for a build that cannot check or update, such as a
// development build. Checking is true while a check runs. Checks counts the checks that
// ended, so that a view can tell two checks of the same second apart. Checked is the end
// time of the last check, and Error tells why that check failed. Offer is the newer
// release that the last successful check found. Failed tells why the last update
// failed. A new update removes it.
type Release struct {
	Plugins   []PluginRelease `json:"plugins,omitempty"`
	Version   string          `json:"version"`
	CanUpdate bool            `json:"canUpdate,omitempty"`
	Checking  bool            `json:"checking,omitempty"`
	Checks    int64           `json:"checks,omitempty"`
	Checked   string          `json:"checked,omitempty"`
	Error     string          `json:"error,omitempty"`
	Offer     *Update         `json:"offer,omitempty"`
	Failed    *UpdateFailure  `json:"failed,omitempty"`
}

// PluginRelease holds the latest check of one executable plugin.
type PluginRelease struct {
	AvailableAPI int       `json:"-"`
	ID           plugin.ID `json:"id"`
	Name         string    `json:"name"`
	Version      string    `json:"version"`
	Available    string    `json:"available,omitempty"`
	Error        string    `json:"error,omitempty"`
	Warning      string    `json:"warning,omitempty"`
	Revision     int64     `json:"revision,omitempty"`
	Updating     bool      `json:"updating,omitempty"`
}

// UpdateFailure tells why an update failed. Available is the release of that update.
type UpdateFailure struct {
	Available string `json:"available"`
	Error     string `json:"error"`
}

// Update offers a newer bbflow release to the server. Revision identifies the offer.
// It changes when a check finds another release or another action. Version is the
// version of the running server. Available is the newer release. Installed reports that
// the executable already has that release, so the update only restarts the server.
// State is "available" or "updating". Release.Failed tells why an update failed.
type Update struct {
	PluginAPIs string      `json:"-"`
	Warning    string      `json:"warning,omitempty"`
	Revision   int64       `json:"revision"`
	Version    string      `json:"version"`
	Available  string      `json:"available"`
	Installed  bool        `json:"installed,omitempty"`
	State      UpdateState `json:"state"`
}

type ServerInfo struct {
	Protocol   string `json:"protocol"`
	Instance   string `json:"instance"`
	PID        int    `json:"pid"`
	DataDir    string `json:"dataDir"`
	Port       int    `json:"port"`
	Executable string `json:"executable"`
}

// TerminalControl carries a validated action to the PTY.
type TerminalControl struct {
	Type   string
	ID     string
	Data   []byte
	Report bool
	Size   Size
	Signal int
}
