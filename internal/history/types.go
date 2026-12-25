package history

// SessionID identifies a session. RunID identifies a run, which is one terminal of a
// session. ProjectID identifies a project. ArtifactID identifies a static site.
// Each is a type of its own, so the compiler
// rejects one ID in the place of another. A bbflow ID is never the session ID or the
// turn ID of an agent CLI.
type (
	ArtifactID string
	SessionID  string
	RunID      string
	ProjectID  string
)

// RunStatus is the stored status of a run. A run starts as RunStarting and becomes
// RunRunning when its process starts. Each other status is the end of the run.
type RunStatus string

const (
	RunStarting RunStatus = "starting"
	RunRunning  RunStatus = "running"
	// RunExited is the end of a process by itself.
	RunExited RunStatus = "exited"
	// RunStopped is the end of a process after a session stop or a server stop.
	RunStopped RunStatus = "stopped"
	// RunFailed is a process that did not start, or a capture that failed.
	RunFailed RunStatus = "failed"
	// RunInterrupted is a run that a server found live in the archive at its start.
	RunInterrupted RunStatus = "interrupted"
)

// Ended tells whether the status is the end of a run.
func (s RunStatus) Ended() bool {
	switch s {
	case RunExited, RunStopped, RunFailed, RunInterrupted:
		return true
	case RunStarting, RunRunning:
	}
	return false
}

// PreparationState is the stored state of a draft and of its launch.
type PreparationState string

const (
	// PreparationDraft is a draft that the user can change and start.
	PreparationDraft PreparationState = "draft"
	// PreparationCreating is a start that makes the worktree and the first run.
	PreparationCreating PreparationState = "creating"
	// PreparationLaunched is a session whose first run started.
	PreparationLaunched PreparationState = "launched"
	// PreparationInterrupted is a start that did not complete.
	PreparationInterrupted PreparationState = "interrupted"
)

// WorktreeState is the stored state of the managed worktree of a session.
type WorktreeState string

const (
	WorktreeCreating WorktreeState = "creating"
	WorktreeReady    WorktreeState = "ready"
	WorktreeFailed   WorktreeState = "failed"
	WorktreeRemoved  WorktreeState = "removed"
)

// EventKind is the kind of an event. cmd/bbflow/skill-search.md describes the data of each
// kind.
type EventKind string

const (
	EventOutput           EventKind = "output"
	EventInput            EventKind = "input"
	EventStart            EventKind = "start"
	EventRun              EventKind = "run"
	EventResize           EventKind = "resize"
	EventNotice           EventKind = "notice"
	EventDraft            EventKind = "draft"
	EventAttachment       EventKind = "attachment"
	EventTitle            EventKind = "title"
	EventTerminalResponse EventKind = "terminal-response"
	EventTerminalScreen   EventKind = "terminal-screen"
	// A chat turn runs its CLI without a PTY. A stdin event holds a line that bbflow
	// wrote to the standard input of the CLI. A stdout or a stderr event holds a line
	// that the CLI wrote. A line longer than 1 MiB takes more than one event.
	EventStdin  EventKind = "stdin"
	EventStdout EventKind = "stdout"
	EventStderr EventKind = "stderr"
)
