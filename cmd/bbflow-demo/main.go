// Command bbflow-demo adds simulated projects, tools, and sessions to a new bbflow
// instance, and removes that demo instance after use. It starts and restarts the demo
// server with the regular bbflow commands, without the variables of an agent session.
// The regular bbflow commands stop the server. It is a developer tool for the
// demo-instance project skill. It is not a bbflow command and is not released.
//
// See .agents/skills/demo-instance/SKILL.md for the procedure.
package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"bbflow/internal/client"
	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/history"
	"bbflow/internal/protocol"
)

const usage = `Usage: bbflow-demo [--dir DIR] start|restart|seed|clean [--force]

  start    Start the server of the demo instance.
  restart  Restart the server of the demo instance. This ends its live terminals.
  seed     Add the demo data to the running server of a new instance.
  clean    Stop the server and remove the demo instance directory.

start and restart leave out the variables that mark an agent session, such as
CLAUDECODE, CODEX_THREAD_ID, and BBFLOW_DIR, and set DISABLE_AUTO_UPDATE=true. restart
refuses an instance that seed did not mark.

DIR is the instance directory, as in "bbflow --dir DIR". The default is .bbflow-demo
next to the bin folder of this executable. BBFLOW_DIR has no effect.`

// failure carries an error from a helper up to run. Each step of a command stops the
// command at its first error, so the helpers do not return errors.
type failure struct{ err error }

func check(err error) {
	if err != nil {
		panic(failure{err})
	}
}

func fail(format string, args ...any) {
	panic(failure{fmt.Errorf(format, args...)})
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "bbflow-demo: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			f, ok := r.(failure)
			if !ok {
				panic(r)
			}
			err = f.err
		}
	}()
	dir := ""
	if len(args) >= 2 && args[0] == "--dir" {
		dir, args = args[1], args[2:]
	}
	command := ""
	if len(args) > 0 {
		command = args[0]
	}
	switch {
	case command == "-h" || command == "--help" || command == "help":
		fmt.Println(usage)
	case len(args) == 1 && (command == "start" || command == "restart"):
		locate(dir).server(command)
	case len(args) == 1 && command == "seed":
		locate(dir).seed()
	case command == "clean" && (len(args) == 1 || len(args) == 2 && args[1] == "--force"):
		locate(dir).clean(len(args) == 2)
	default:
		return errors.New(usage)
	}
	return nil
}

// demo holds the paths of one demo instance. The demo files are in the demo folder of
// the instance directory.
type demo struct {
	dir      string // The instance directory.
	projects string // The simulated repositories.
	agent    string // The copy of the simulated agent tool.
	marker   string // Shows that this tool owns the instance directory.
	seeded   string // Shows that the seed is complete.
	binary   string // The bbflow executable next to this executable.
	target   client.Target
	locked   *os.File // The open instance directory that holds the lock.
}

// lock takes an exclusive lock on the instance directory for the rest of the process.
// seed and clean take it, so that only one of them runs at a time. The system releases
// it when the process ends, also after a crash or a kill.
func (d *demo) lock() {
	dir, err := os.Open(d.dir)
	check(err)
	if err = syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); errors.Is(err, syscall.EWOULDBLOCK) {
		dir.Close()
		fail("another seed or clean of %s runs now; wait for it to end, then try again", d.dir)
	}
	check(err)
	// Keep the file open. Its finalizer would close it and release the lock.
	d.locked = dir
}

// locate does not read BBFLOW_DIR. Inside a bbflow session, it selects the instance
// that owns the session, which holds real history.
func locate(dir string) *demo {
	executable, err := os.Executable()
	check(err)
	executable, err = filepath.EvalSymlinks(executable)
	check(err)
	bin := filepath.Dir(executable)
	if dir == "" {
		dir = filepath.Join(filepath.Dir(bin), ".bbflow-demo")
	}
	dir, err = filepath.Abs(dir)
	check(err)
	// bbflow resolves a symbolic link to its target, but os.RemoveAll removes only the
	// link. Refuse it, so that each step uses the same directory.
	if info, err := os.Lstat(dir); err == nil && info.Mode()&os.ModeSymlink != 0 {
		fail("%s is a symbolic link; use the path of its target directory", dir)
	}
	files := filepath.Join(dir, "demo")
	return &demo{
		dir:      dir,
		projects: filepath.Join(files, "projects"),
		agent:    filepath.Join(files, "demo-agent.sh"),
		marker:   filepath.Join(files, "DEMO"),
		seeded:   filepath.Join(files, "seeded"),
		binary:   filepath.Join(bin, "bbflow"),
		target:   client.Target{Dir: dir},
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func must[T any](v T, err error) T { check(err); return v }

func queryRows(target client.Target, sql string) [][]any {
	result := must(client.Call(target, rpc.WorkspaceServiceClient.Query, &pb.QueryRequest{Sql: sql}))
	rows := make([][]any, len(result.Rows))
	for i, row := range result.Rows {
		check(json.Unmarshal(row, &rows[i]))
	}
	return rows
}

// server runs "bbflow server start" or "bbflow server restart" for the demo instance.
// Each session inherits the environment of the server, so the command gets serverEnv.
// A restart ends the live terminals, so it needs the marker of a demo instance. A start
// stops nothing, and it comes before the seed writes the marker.
func (d *demo) server(action string) {
	if action == "restart" && !exists(d.marker) {
		fail("%s is not a demo instance; bbflow-demo restarts only an instance that it seeded", d.dir)
	}
	if !exists(d.binary) {
		fail("%s does not exist; run \"make build\" first", d.binary)
	}
	command := exec.Command(d.binary, "--dir", d.dir, "server", action)
	command.Env = serverEnv(os.Environ())
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	if err := command.Run(); err != nil {
		fail("%s the demo server: %w", action, err)
	}
}

// serverEnv returns env without the variables that mark an agent session, and with
// DISABLE_AUTO_UPDATE=true. That setting stops the update question of Oh My Zsh, which
// can take the input of the seed. Other variables stay, because they can be settings of
// the user, such as CLAUDE_CONFIG_DIR or GIT_EDITOR=vim.
func serverEnv(env []string) []string {
	var kept []string
	for _, variable := range env {
		name, _, _ := strings.Cut(variable, "=")
		// Claude Code sets GIT_EDITOR=true, so that Git does not wait for an editor.
		if !sessionMarkers[name] && name != "DISABLE_AUTO_UPDATE" && variable != "GIT_EDITOR=true" {
			kept = append(kept, variable)
		}
	}
	return append(kept, "DISABLE_AUTO_UPDATE=true")
}

// sessionMarkers are the variables that an agent session sets for its commands. They
// come from Claude Code 2.1.333, Codex 0.172.0, and bbflow. In a demo session, Claude
// Code would act as a child session of the agent and save no transcript. A command
// would see the Codex thread or sandbox of the agent, and BBFLOW_DIR would select the
// real instance of the agent session.
var sessionMarkers = map[string]bool{
	"AI_AGENT": true, "CLAUDECODE": true, "CLAUDE_EFFORT": true, "CLAUDE_PID": true,
	"CLAUDE_CODE_CHILD_NOTES_DIR": true, "CLAUDE_CODE_CHILD_SESSION": true,
	"CLAUDE_CODE_ENTRYPOINT": true, "CLAUDE_CODE_EXECPATH": true,
	"CLAUDE_CODE_MESSAGING_SOCKET": true, "CLAUDE_CODE_MESSAGING_TOKEN": true,
	"CLAUDE_CODE_SESSION_ATTENDED": true, "CLAUDE_CODE_SESSION_ID": true,
	"CODEX_SESSION_ID": true, "CODEX_THREAD_ID": true, "CODEX_TOOL_CALL_ID": true,
	"CODEX_SANDBOX": true, "CODEX_SANDBOX_NETWORK_DISABLED": true,
	"BBFLOW_DIR": true, "BBFLOW_SESSION": true,
}

func (d *demo) seed() {
	info, err := d.target.Health()
	if err != nil {
		fail("no bbflow server runs in %s: %w\nStart it first:\n  %s --dir %s start", d.dir, err, filepath.Join(filepath.Dir(d.binary), "bbflow-demo"), d.dir)
	}
	d.lock()
	if exists(d.seeded) {
		fmt.Printf("%s already has the demo data.\n", d.dir)
		d.sessions(info.Port)
		return
	}
	// With the lock, no other seed runs. A marker without the seed record comes from a
	// seed that stopped. clean can remove that instance.
	if exists(d.marker) {
		fail("an earlier seed of %s stopped before it completed; run \"clean\", start the server, and seed again", d.dir)
	}
	d.requireNew()
	// The marker comes before each change, so that clean can remove the result of a seed
	// that stops after this point.
	check(os.MkdirAll(filepath.Dir(d.marker), 0o755))
	check(os.WriteFile(d.marker, []byte("bbflow demo instance. \"bbflow-demo clean\" removes this instance directory.\n"), 0o644))
	d.addData()
	check(os.WriteFile(d.seeded, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644))
	fmt.Printf("Added the demo data to %s.\n", d.dir)
	d.sessions(info.Port)
}

// newInstanceFiles are the entries of an instance directory after the first server
// start.
var newInstanceFiles = map[string]bool{
	"history.sqlite": true, "history.sqlite-shm": true, "history.sqlite-wal": true,
	"server.json": true, "server.log": true, "server.lock": true, "server-control.lock": true,
}

// requireNew refuses an instance with data that a new server did not create. The
// marker lets clean remove the directory, so it must go only on a new instance.
func (d *demo) requireNew() {
	const sql = "SELECT (SELECT count(*) FROM projects), (SELECT count(*) FROM sessions), (SELECT count(*) FROM events), (SELECT revision FROM settings WHERE id=1)"
	if rows := queryRows(d.target, sql); fmt.Sprint(rows) != "[[0 0 0 0]]" {
		fail("%s already has projects, sessions, events, or saved settings; seed only a new instance", d.dir)
	}
	entries, err := os.ReadDir(d.dir)
	check(err)
	var other []string
	for _, entry := range entries {
		// An empty demo folder comes from a seed that stopped before the marker.
		if entry.Name() == "demo" && entry.IsDir() {
			if files, err := os.ReadDir(filepath.Join(d.dir, "demo")); err == nil && len(files) == 0 {
				continue
			}
		}
		if !newInstanceFiles[entry.Name()] {
			other = append(other, entry.Name())
		}
	}
	if len(other) > 0 {
		fail("%s has files that a new server does not create: %s; seed only a new instance", d.dir, strings.Join(other, ", "))
	}
}

// sessions prints the URL of each session.
func (d *demo) sessions(port int) {
	address := fmt.Sprintf("http://localhost:%d", port)
	fmt.Printf("URL: %s/\n", address)
	// Archived groups all sessions by project.
	groups := []string{history.PinnedGroup, ""}
	for _, project := range must(client.Call(d.target, rpc.WorkspaceServiceClient.ProjectList, &pb.ProjectListRequest{})).Projects {
		groups = append(groups, project.Id)
	}
	var sessions []protocol.SessionInfo
	for _, archived := range []bool{false, true} {
		for _, group := range groups {
			if archived && group == history.PinnedGroup {
				continue
			}
			request := &pb.SessionListRequest{Limit: history.MaxSessionLimit, Groups: []string{group}, Archived: archived}
			sessions = append(sessions, bridge.FromSessionPage(must(client.Call(d.target, rpc.WorkspaceServiceClient.SessionList, request))).Sessions...)
		}
	}
	for _, session := range sessions {
		// A context row is the parent of an archived sub-session. Its own row prints it.
		if session.Context {
			continue
		}
		state := string(session.Status)
		if session.Archived {
			state = "archived"
		}
		fmt.Printf("  %-9s%-36s%s/sessions/%s\n", state, cmp.Or(session.Title, session.AutoTitle), address, url.PathEscape(string(session.ID)))
	}
}

// foreignWorktrees returns the managed worktrees whose repository is outside the
// instance directory or is not known. A managed worktree is a folder with a .git file
// that holds the path of its repository. Git can write this path relative to the
// folder.
func (d *demo) foreignWorktrees() []string {
	folder := filepath.Join(d.dir, "worktrees")
	entries, err := os.ReadDir(folder)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	check(err)
	inside, err := filepath.EvalSymlinks(d.dir)
	check(err)
	var foreign []string
	for _, entry := range entries {
		// Removal of a symbolic link or a file does not change its target.
		path := filepath.Join(folder, entry.Name())
		if entry.IsDir() && !ownedRepository(path, inside) {
			foreign = append(foreign, path)
		}
	}
	return foreign
}

// ownedRepository reports whether the files of a folder belong to a repository inside
// the directory inside. A folder with files but no .git entry can be a worktree whose
// pointer moved, so its repository is not known. An empty folder holds no files.
func ownedRepository(path, inside string) bool {
	info, err := os.Lstat(filepath.Join(path, ".git"))
	if errors.Is(err, os.ErrNotExist) {
		entries, err := os.ReadDir(path)
		return err == nil && len(entries) == 0
	}
	if err != nil || info.IsDir() {
		// A .git folder holds its own repository, inside the instance directory.
		return err == nil
	}
	pointer, err := os.ReadFile(filepath.Join(path, ".git"))
	if err != nil || !strings.HasPrefix(string(pointer), "gitdir: ") {
		return false
	}
	gitDir := strings.TrimSpace(strings.TrimPrefix(string(pointer), "gitdir: "))
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(path, gitDir)
	}
	gitDir, err = filepath.EvalSymlinks(gitDir)
	return err == nil && strings.HasPrefix(gitDir, inside+string(filepath.Separator))
}

func (d *demo) clean(force bool) {
	if !exists(d.dir) {
		fmt.Printf("No demo instance in %s.\n", d.dir)
		return
	}
	d.lock()
	requireMarker := func() {
		if !exists(d.marker) {
			fail("%s is not a demo instance; bbflow-demo removes only an instance that it seeded", d.dir)
		}
	}
	requireMarker()
	refuse := func(foreign []string) {
		if len(foreign) > 0 && !force {
			fail("these worktrees belong to repositories outside the demo instance, or to unknown repositories:\n  %s\nRemove each worktree in the UI, or run \"clean --force\" to discard their files",
				strings.Join(foreign, "\n  "))
		}
	}
	refuse(d.foreignWorktrees())
	if !exists(d.binary) {
		fail("%s does not exist; run \"make build\" first, so that clean can stop the server", d.binary)
	}
	// The regular stop command ends the sessions and waits for the server to release
	// the archive.
	stop := exec.Command(d.binary, "--dir", d.dir, "server", "stop")
	stop.Stdout, stop.Stderr = os.Stdout, os.Stderr
	if err := stop.Run(); err != nil {
		fail("stop the demo server: %w; stop it with Quit bbflow in the menu bar, then run \"clean\" again", err)
	}
	// The server can create a worktree before it stops. Examine the directory again
	// just before the removal.
	outside := d.foreignWorktrees()
	refuse(outside)
	requireMarker()
	check(os.RemoveAll(d.dir))
	fmt.Printf("Removed %s.\n", d.dir)
	if len(outside) > 0 {
		fmt.Println(`Run "git worktree prune" in each repository that had a worktree in the demo instance.`)
	}
}
