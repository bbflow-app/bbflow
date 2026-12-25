package history

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"bbflow/internal/guard"
	"github.com/ncruces/go-sqlite3"
	_ "github.com/ncruces/go-sqlite3/driver"
)

const (
	sessionColumns = "id,title,auto_title,workspace,created,COALESCE(project_id,''),archived,COALESCE(parent_id,''),pinned_at IS NOT NULL,COALESCE(fork_source,''),fork_cutoff"
	runColumns     = "id,session_id,status,started,ended,pid,detail"
	eventColumns   = "seq,session_id,run_id,kind,data,text,created"
)

var ErrNotFound = errors.New("session not found")
var ErrRunNotFound = errors.New("terminal not found in this session")

// Title is the title that the user set, or empty. AutoTitle is derived: the tool name
// and folder at launch, then a summary from the title tool. It is empty for a session
// from before format 10. Use DisplayTitle to show. ParentID is the top-level session of
// a sub-session, or empty for a top-level session. Pinned is true for a pinned top-level
// session.
//
// ForkSource is the source session of a fork, or empty. A fork inherits the history of
// its source up to the event sequence ForkCutoff. The history stays in the source. The
// cutoff never changes, so later events of the source are not part of the fork. The
// source can be a fork too. A session list does not read these two fields.
type Session struct {
	Archived    bool         `json:"archived"`
	Pinned      bool         `json:"pinned"`
	ProjectID   ProjectID    `json:"projectId"`
	ParentID    SessionID    `json:"parentId"`
	ForkSource  SessionID    `json:"forkSource"`
	ForkCutoff  int64        `json:"forkCutoff"`
	ID          SessionID    `json:"id"`
	Title       string       `json:"title"`
	AutoTitle   string       `json:"autoTitle"`
	Workspace   string       `json:"workspace"`
	Created     string       `json:"created"`
	Run         *Run         `json:"run,omitempty"`
	Preparation *Preparation `json:"preparation,omitempty"`
	Worktree    *Worktree    `json:"worktree,omitempty"`
}

type Run struct {
	ID        RunID     `json:"id"`
	SessionID SessionID `json:"sessionId"`
	Status    RunStatus `json:"status"`
	Started   string    `json:"started"`
	Ended     string    `json:"ended"`
	PID       int       `json:"pid"`
	Detail    string    `json:"detail"`
}

type Event struct {
	Seq       int64     `json:"seq"`
	SessionID SessionID `json:"sessionId"`
	RunID     RunID     `json:"runId"`
	Kind      EventKind `json:"kind"`
	Data      []byte    `json:"data"`
	Text      string    `json:"text"`
	Created   string    `json:"created"`
}

type Store struct {
	db         *sql.DB
	Path       string
	stmts      statements
	writes     chan writeRequest
	closing    chan struct{}
	writerDone chan struct{}
	closeOnce  sync.Once
	closeErr   error
}

func ID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func Now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	// Set private permissions before SQLite creates its database and WAL.
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = file.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err = initialize(db); err != nil {
		db.Close()
		return nil, err
	}
	stmts, err := prepareStatements(db)
	if err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{db: db, Path: path, stmts: stmts, writes: make(chan writeRequest), closing: make(chan struct{}), writerDone: make(chan struct{})}
	guard.Go("the history writer", s.runWriter)
	return s, nil
}

// Close stops the writer after its current batch, then closes the database. A write
// after Close fails.
func (s *Store) Close() error {
	s.closeOnce.Do(func() {
		close(s.closing)
		<-s.writerDone
		s.stmts.close()
		s.closeErr = s.db.Close()
	})
	return s.closeErr
}

// Port returns the loopback port that the server of this archive last used. It returns
// 0 when no server has saved a port.
func (s *Store) Port() (int, error) {
	var port int
	err := s.db.QueryRow("SELECT port FROM server WHERE id=1").Scan(&port)
	return port, err
}

func (s *Store) SavePort(port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("invalid server port %d", port)
	}
	_, err := s.db.Exec("UPDATE server SET port=? WHERE id=1", port)
	return err
}

// DisplayTitle returns the user title. Without it, it returns the derived title.
func (s Session) DisplayTitle() string {
	if s.Title != "" {
		return s.Title
	}
	return s.AutoTitle
}

func enableWAL(db *sql.DB) error {
	// A journal mode change needs an exclusive lock. SQLite can return BUSY without its
	// busy handler when concurrent openers upgrade locks. After the schema commits, retry
	// only this idempotent setting.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		_, err := db.ExecContext(ctx, "PRAGMA journal_mode=WAL")
		if err == nil {
			return nil
		}
		if !errors.Is(err, sqlite3.BUSY) {
			return fmt.Errorf("enable history WAL: %w", err)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("enable history WAL: %w", ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func checkSchema(ctx context.Context, conn *sql.Conn) error {
	for _, query := range []string{
		"SELECT id,name,workspace,created,position FROM projects INDEXED BY projects_name LIMIT 0",
		"SELECT " + sessionColumns + ",mode,pin_position FROM sessions LIMIT 0",
		"SELECT " + runColumns + ",row_log,blocks,recency,recency_seq FROM runs LIMIT 0",
		"SELECT run_id,row,wrapped,text,seq FROM search_rows LIMIT 0",
		"SELECT run_id,first_seq,last_seq,events,bytes,meta,data FROM terminal_blocks LIMIT 0",
		"SELECT " + eventColumns + ",quiet FROM events LIMIT 0",
		"SELECT revision,appearance,default_tool_id,shell_enabled,default_mode,use_worktree,git_base,title_plugin_id,title_model,title_effort,check_tools,check_updates,port,remote_enabled,remote_host,remote_login FROM settings LIMIT 0",
		"SELECT id,position,plugin_id,origin,name,enabled,path,command,first_message,default_profile_id FROM tools LIMIT 0",
		"SELECT id,tool_id,position,name,model,effort,permission FROM tool_profiles LIMIT 0",
		"SELECT id,position,name FROM prompt_groups LIMIT 0",
		"SELECT id,position,group_id,name,text FROM prompts LIMIT 0",
		"SELECT id,position,manifest FROM external_plugins LIMIT 0",
		"SELECT run_id,protocol,tool_id,tool_name,model,effort,permission,message_seq,message_source,parsed_through_seq,parser_version,native_session_id,has_result,reply,reply_error,problem,duration_ms FROM chat_turns LIMIT 0",
		"SELECT run_id,position,kind,text,name,input,output,started,ended,duration_ms,done,error FROM chat_steps LIMIT 0",
		"SELECT run_id,position,text,step_position FROM chat_denials LIMIT 0",
		"SELECT session_id FROM runs INDEXED BY runs_session LIMIT 0",
		"SELECT seq FROM event_log INDEXED BY events_draft_session WHERE kind='draft' LIMIT 0",
		"SELECT id,session_id,revision FROM artifacts LIMIT 0",
		"SELECT artifact_id,path,data FROM artifact_files LIMIT 0",
		"SELECT port FROM server LIMIT 0",
		"SELECT id,private_key,public_key FROM push_keys LIMIT 0",
		"SELECT endpoint,auth,p256dh,host,login FROM push_subscriptions LIMIT 0",
		"SELECT session_id,revision,state,data FROM preparations LIMIT 0",
		"SELECT session_id,base FROM diff_bases LIMIT 0",
		"SELECT session_id,path,repository,base,commit_id,branch,state FROM worktrees LIMIT 0",
		"SELECT seq FROM event_log INDEXED BY events_run WHERE run_id='' LIMIT 0",
		"SELECT row FROM search_rows WHERE run_id='' AND row=0 LIMIT 0",
		"SELECT seq FROM event_log INDEXED BY events_start_run WHERE run_id='' AND kind='start' LIMIT 0",
		"SELECT id FROM sessions INDEXED BY sessions_parent WHERE parent_id='' LIMIT 0",
	} {
		rows, err := conn.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		if err = rows.Close(); err != nil {
			return err
		}
	}
	return nil
}

type scanner interface{ Scan(...any) error }

func scanSession(row scanner) (Session, error) {
	var s Session
	err := row.Scan(&s.ID, &s.Title, &s.AutoTitle, &s.Workspace, &s.Created, &s.ProjectID, &s.Archived, &s.ParentID, &s.Pinned, &s.ForkSource, &s.ForkCutoff)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return s, err
}

func scanRun(row scanner) (Run, error) {
	var r Run
	err := row.Scan(&r.ID, &r.SessionID, &r.Status, &r.Started, &r.Ended, &r.PID, &r.Detail)
	return r, err
}
