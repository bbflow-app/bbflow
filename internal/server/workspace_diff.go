package server

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"bbflow/internal/history"
	"bbflow/internal/protocol"
	agent "bbflow/internal/runtime"
)

// Limits of the read-only diff and file views. Tests make them smaller.
var (
	maxDiffFiles     = 5000  // Changed files in one list.
	maxFolderEntries = 20000 // Entries in one reply of folder lists.
)

const (
	maxFolderRequest  = 200      // Folders in one request.
	maxWorkspaceFiles = 20000    // Paths in the list that the Files filter searches.
	maxFileSide       = 1 << 20  // Bytes of one side of one file.
	maxImageSide      = 5 << 20  // Bytes per side. Two sides fit even with base64 in ProtoJSON.
	sniffLength       = 512      // Bytes that identify the format of a file.
	maxGitList        = 16 << 20 // Bytes of one Git list output.
	maxCountBudget    = 32 << 20 // Bytes read to count lines of untracked files.
	gitReadTimeout    = 10 * time.Second
)

// gitEnv removes Git variables of the server's launcher. Git state belongs to the
// selected repository. The server has no user at a terminal, so Git and SSH must not
// prompt. GIT_ASKPASS overrides core.askPass and SSH_ASKPASS. A failed askpass program
// with no terminal prompt stops the command. Credential helpers and SSH agents still
// work.
func gitEnv() []string {
	var env []string
	for _, item := range os.Environ() {
		if !strings.HasPrefix(item, "GIT_") && !strings.HasPrefix(item, "SSH_ASKPASS") {
			env = append(env, item)
		}
	}
	return append(env, "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=false", "SSH_ASKPASS_REQUIRE=never")
}

// gitCommand prepares a read-only Git command in dir. The command does not take
// optional locks, so it does not block Git commands of a live agent. An fsmonitor hook
// from the repository configuration does not run. Messages use the C locale, so that
// callers can identify a missing repository.
func gitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	base := []string{"-C", dir, "-c", "core.fsmonitor=false", "-c", "core.quotePath=false"}
	cmd := exec.CommandContext(ctx, "git", append(base, args...)...)
	cmd.Env = append(gitEnv(), "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
	// Resolve revisions and check object types locally. A partial clone can
	// still fetch missing blobs when Git reads the actual changes.
	if len(args) > 0 && (args[0] == "rev-parse" || (args[0] == "cat-file" && len(args) > 1 && args[1] == "-t")) {
		cmd.Env = append(cmd.Env, "GIT_NO_LAZY_FETCH=1")
	}
	return cmd
}

// gitRead runs a read-only Git command in dir and returns at most limit bytes of
// stdout. More reports that Git wrote more output. Paths are literal. Clean filters
// from the repository configuration, such as Git LFS, still run when Git compares work
// files.
func gitRead(ctx context.Context, dir string, limit int, args ...string) (out []byte, more bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, gitReadTimeout)
	defer cancel()
	cmd := gitCommand(ctx, dir, args...)
	cmd.Env = append(cmd.Env, "GIT_LITERAL_PATHSPECS=1")
	var stderr bytes.Buffer
	cmd.Stderr = &limitedWriter{buffer: &stderr, limit: 4096}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, err
	}
	if err = cmd.Start(); err != nil {
		return nil, false, err
	}
	out, readErr := io.ReadAll(io.LimitReader(stdout, int64(limit)+1))
	if len(out) > limit {
		out, more = out[:limit], true
		cancel()
	}
	err = cmd.Wait()
	if more {
		return out, true, nil
	}
	if ctx.Err() == context.DeadlineExceeded {
		return nil, false, fmt.Errorf("git %s took more than %s", args[0], gitReadTimeout) //nolint:nilaway // Each caller gives a Git command.
	}
	if err != nil {
		return nil, false, &gitError{command: args[0], err: err, stderr: strings.TrimSpace(stderr.String())}
	}
	return out, false, readErr
}

// gitError is a failed Git command. Stderr holds the first part of its error output.
type gitError struct {
	command string
	err     error
	stderr  string
}

func (e *gitError) Error() string { return fmt.Sprintf("git %s: %v: %s", e.command, e.err, e.stderr) }
func (e *gitError) Unwrap() error { return e.err }

// isNotRepository reports that Git found no repository. Other failures, such as a
// missing Git executable, a timeout, or a safe.directory refusal, are real errors.
func isNotRepository(err error) bool {
	var failure *gitError
	return errors.As(err, &failure) && strings.Contains(strings.ToLower(failure.stderr), "not a git repository")
}

// withoutGit reports that the workspace is not in a Git repository, or that the server
// has no Git executable. The file views then show the current files without Git data.
func withoutGit(err error) bool {
	return errors.Is(err, errNotRepository) || isNotRepository(err) || errors.Is(err, exec.ErrNotFound)
}

// isQuietMiss reports that `git rev-parse --verify --quiet` found no commit. Git then
// exits with status 1 and writes no error.
func isQuietMiss(err error) bool {
	var failure *gitError
	var exit *exec.ExitError
	return errors.As(err, &failure) && failure.stderr == "" && errors.As(err, &exit) && exit.ExitCode() == 1
}

type limitedWriter struct {
	buffer *bytes.Buffer
	limit  int
}

func (w *limitedWriter) Write(data []byte) (int, error) {
	if room := w.limit - w.buffer.Len(); room > 0 {
		w.buffer.Write(data[:min(room, len(data))])
	}
	return len(data), nil
}

// diffTarget is the resolved workspace and baseline of a diff request.
type diffTarget struct {
	workspace   string
	baseWarning string
	base        *protocol.Base // The start of the "base" baseline. Nil without a base.
	baseline    protocol.Baseline
	commits     []listedCommit // The commits since the base, newest first.
	moreCommits bool
}

// listedCommit is a commit of the commit list and its first parent. The parent of a
// root commit is empty.
type listedCommit struct {
	protocol.Commit
	parent string
}

var errNotRepository = errors.New("not a Git repository")

const notRepository = "Not a Git repository."

// resolveDiff finds the session workspace, the base, the commit list, and the baseline
// of the request. It never accepts a workspace path from the client.
func (s *Server) resolveDiff(ctx context.Context, id history.SessionID, request *protocol.DiffRequest) (diffTarget, error) {
	var target diffTarget
	session, err := s.store.Session(id)
	if err != nil {
		return target, err
	}
	target.workspace, err = agent.Canonical(session.Workspace)
	if err != nil {
		return target, fmt.Errorf("the session workspace is not available: %w", err)
	}
	if _, _, err = gitRead(ctx, target.workspace, 4096, "rev-parse", "--show-toplevel"); err != nil {
		if isNotRepository(err) {
			return target, errNotRepository
		}
		return target, err
	}
	head, err := revision(ctx, target.workspace, "HEAD")
	if err != nil {
		return target, err
	}
	selected, err := s.store.DiffBase(id)
	if err != nil {
		return target, err
	}
	target.base, target.baseWarning, err = resolveBase(ctx, target.workspace, head, managedWorktree(session, target.workspace), selected)
	if err != nil {
		return target, err
	}
	if head != "" {
		base := ""
		if target.base != nil {
			base = target.base.Commit
		}
		if target.commits, target.moreCommits, err = listCommits(ctx, target.workspace, head, base); err != nil {
			return target, err
		}
	}
	var kind, from, to string
	if request != nil {
		kind, from, to = request.Baseline, request.From, request.To
	}
	if to != "" && kind != "commit" {
		return target, errors.New("only the commit baseline accepts a to commit")
	}
	if kind == "commit" {
		ok, err := target.commitBaseline(ctx, from, to)
		if err != nil || ok {
			return target, err
		}
		// A commit is not in the list now, for example after a rebase. Use the default
		// baseline. The reply names the baseline that the diff uses.
		kind = ""
	}
	if kind == "base" && target.base == nil {
		// The base can go away, for example when the session changes to the default
		// branch. Use the default baseline, as for a commit that left the list.
		kind = ""
	}
	switch {
	case kind == "base", kind == "" && target.base != nil:
		label := "Since worktree base"
		base := *target.base //nolint:nilaway // The check above resets kind when there is no base.
		if base.Fixed {
			label = "Since commit " + base.Commit[:7]
		} else if base.Branch != "" {
			label = "Since the merge base with " + base.Branch
		}
		target.baseline = protocol.Baseline{Kind: "base", Label: label, Commit: base.Commit}
	case kind == "" || kind == "head":
		commit := head
		if commit == "" {
			// Compare with the empty tree in a repository without commits.
			if commit, err = emptyTree(ctx, target.workspace); err != nil {
				return target, err
			}
		}
		target.baseline = protocol.Baseline{Kind: "head", Label: "Uncommitted changes", Commit: commit}
	default:
		return target, errors.New("unknown diff baseline")
	}
	return target, nil
}

// commitBaseline sets the baseline of the commits from the from commit to the to
// commit. An empty to ends the diff at the current files. It reports false when a
// commit is not in the list now.
func (target *diffTarget) commitBaseline(ctx context.Context, from, to string) (bool, error) {
	index := func(id string) int {
		return slices.IndexFunc(target.commits, func(c listedCommit) bool { return c.ID == id })
	}
	oldest, newest := index(from), -1
	if to != "" {
		newest = index(to)
	}
	if oldest < 0 || (to != "" && newest < 0) {
		return false, nil
	}
	// The list is newest first.
	if newest > oldest {
		return false, errors.New("the to commit is older than the from commit")
	}
	parent := target.commits[oldest].parent
	if parent == "" {
		var err error
		if parent, err = emptyTree(ctx, target.workspace); err != nil {
			return false, err
		}
	}
	short := func(id string) string { return id[:min(7, len(id))] }
	label := "Changes from commit " + short(from)
	switch {
	case from == to:
		label = "Commit " + short(from)
	case to != "":
		label = "Commits " + short(from) + " to " + short(to)
	}
	target.baseline = protocol.Baseline{Kind: "commit", Label: label, Commit: parent, From: from, To: to}
	return true, nil
}

// maxCommits limits the commit list. Tests make it smaller.
var maxCommits = 30

// maxCommitList limits the bytes of the Git output of the commit list. Tests make it
// smaller.
var maxCommitList = 1 << 20

// listCommits lists the commits since the base, newest first. It follows the first
// parent from HEAD and stops at the base. Without a base, it lists the latest commits
// of HEAD. Each commit counts the files that it changes in the workspace folder. More
// reports that older commits are not in the list.
func listCommits(ctx context.Context, dir, head, base string) (commits []listedCommit, more bool, err error) {
	// One more commit than the limit detects more commits. Each record starts with a
	// record separator, so that the line with the file count stays with its commit. The
	// count uses the rules of the file list: -M finds renames, and --root counts the
	// files of a root commit. Thus diff.renames and log.showRoot have no effect.
	args := []string{"log", "--first-parent", "--no-show-signature", "--no-color", "--no-ext-diff", "--no-textconv",
		"--relative", "-M", "--root", "--shortstat", "--format=%x1e%H %P%x09%s", "-n", strconv.Itoa(maxCommits + 1), head}
	if base != "" {
		args = append(args, "^"+base)
	}
	out, truncated, err := gitRead(ctx, dir, maxCommitList, append(args, "--")...)
	if err != nil {
		return nil, false, err
	}
	commits = []listedCommit{}
	records := strings.Split(string(out), "\x1e")[1:]
	if truncated && len(records) > 0 {
		records = records[:len(records)-1] // A partial record.
	}
	more = truncated
	for _, record := range records {
		line, stat, _ := strings.Cut(record, "\n")
		ids, subject, found := strings.Cut(line, "\t")
		fields := strings.Fields(ids)
		if !found || len(fields) == 0 {
			continue
		}
		commit := listedCommit{Commit: protocol.Commit{ID: fields[0], Subject: subject}}
		// The file count starts the stat line, as in " 2 files changed, 3 insertions(+)".
		// A commit without changes in the folder has no stat line.
		if count, _, ok := strings.Cut(strings.TrimSpace(stat), " "); ok {
			commit.Files, _ = strconv.Atoi(count)
		}
		if len(fields) > 1 {
			commit.parent = fields[1]
		}
		if commit.parent == "" {
			// Git shows no parent for the last commit of a shallow clone. Only a true
			// root commit compares with the empty tree.
			root, err := rootCommit(ctx, dir, commit.ID)
			if err != nil {
				return nil, false, err
			}
			if !root {
				more = true
				continue
			}
		}
		if len(commits) == maxCommits {
			more = true
			break
		}
		commits = append(commits, commit)
	}
	return commits, more, nil
}

// rootCommit reports that a commit object has no parent. It reads the object itself,
// because Git hides the parents of a shallow clone boundary.
func rootCommit(ctx context.Context, dir, id string) (bool, error) {
	out, _, err := gitRead(ctx, dir, 64<<10, "cat-file", "commit", id)
	if err != nil {
		return false, err
	}
	header, _, _ := strings.Cut(string(out), "\n\n")
	for _, line := range strings.Split(header, "\n") {
		if strings.HasPrefix(line, "parent ") {
			return false, nil
		}
	}
	return true, nil
}

// emptyTree returns the ID of the empty tree. A diff with it shows every file as added.
func emptyTree(ctx context.Context, dir string) (string, error) {
	out, _, err := gitRead(ctx, dir, 4096, "hash-object", "-t", "tree", os.DevNull)
	return strings.TrimSpace(string(out)), err
}

// revision resolves a commit. It returns an empty commit, without an error, when Git
// has no such commit. Other failures are errors.
func revision(ctx context.Context, dir, name string) (string, error) {
	out, _, err := gitRead(ctx, dir, 4096, "rev-parse", "--verify", "--quiet", "--end-of-options", name+"^{commit}")
	if isQuietMiss(err) {
		return "", nil
	}
	return strings.TrimSpace(string(out)), err
}

// diffOptions starts each `git diff` of the changed files and of their changed lines.
// --relative limits a repository subfolder session to its own folder.
var diffOptions = []string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--relative", "-M"}

// sides gives the commits that Git compares. Without a to commit, Git compares the
// baseline commit with the current files.
func (target *diffTarget) sides() []string {
	if target.baseline.To != "" {
		return []string{target.baseline.Commit, target.baseline.To}
	}
	return []string{target.baseline.Commit}
}

func (s *Server) workspaceChanges(ctx context.Context, id history.SessionID, request *protocol.DiffRequest) (protocol.WorkspaceChanges, error) {
	result := protocol.WorkspaceChanges{Commits: []protocol.Commit{}, Files: []protocol.ChangedFile{}}
	target, err := s.resolveDiff(ctx, id, request)
	if errors.Is(err, errNotRepository) {
		result.Reason = notRepository
		return result, nil
	}
	if err != nil {
		return result, err
	}
	result.BaseWarning = target.baseWarning
	result.Repository, result.Base, result.Baseline = true, target.base, target.baseline
	for _, commit := range target.commits {
		result.Commits = append(result.Commits, commit.Commit)
	}
	result.MoreCommits = target.moreCommits
	sides := target.sides()
	diff := slices.Concat(diffOptions, []string{"-z"})
	names, moreNames, err := gitRead(ctx, target.workspace, maxGitList, slices.Concat(diff, []string{"--name-status"}, sides, []string{"--"})...)
	if err != nil {
		return result, err
	}
	counts, moreCounts, err := gitRead(ctx, target.workspace, maxGitList, slices.Concat(diff, []string{"--numstat"}, sides, []string{"--"})...)
	if err != nil {
		return result, err
	}
	result.Files = parseNameStatus(names)
	applyNumstat(result.Files, parseNumstat(counts))
	result.Truncated = moreNames || moreCounts
	if len(result.Files) > maxDiffFiles {
		result.Files, result.Truncated = result.Files[:maxDiffFiles], true
	}
	// Untracked files are part of the current files only.
	if target.baseline.To != "" {
		return result, nil
	}
	untracked, moreUntracked, err := gitRead(ctx, target.workspace, maxGitList, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return result, err
	}
	result.Truncated = result.Truncated || moreUntracked
	root, err := os.OpenRoot(target.workspace)
	if err != nil {
		return result, err
	}
	defer root.Close()
	// After `git rm --cached`, a path is deleted from Git and also untracked. Show one row.
	deleted := map[string]int{}
	for i, file := range result.Files {
		if file.Status == "D" {
			deleted[file.Path] = i
		}
	}
	budget := maxCountBudget
	for _, path := range splitZ(untracked) {
		if err = ctx.Err(); err != nil {
			return result, err
		}
		// Git lists an untracked nested repository as a folder with a final slash.
		path = strings.TrimSuffix(path, "/")
		if i, ok := deleted[path]; ok {
			result.Files[i] = protocol.ChangedFile{Path: path, Status: "M", Added: -1, Removed: -1, Untracked: true}
			continue
		}
		if len(result.Files) >= maxDiffFiles {
			result.Truncated = true
			break
		}
		file := protocol.ChangedFile{Path: path, Status: "A", Untracked: true}
		file.Added, file.Binary = countLines(root, path, &budget)
		result.Files = append(result.Files, file)
	}
	return result, nil
}

// splitZ splits NUL-terminated records. It drops the text after the last NUL, which is
// empty or the partial record of truncated output.
func splitZ(out []byte) []string {
	records := strings.Split(string(out), "\x00")
	return records[:len(records)-1]
}

func parseNameStatus(out []byte) []protocol.ChangedFile {
	files := []protocol.ChangedFile{}
	records := splitZ(out)
	for i := 0; i < len(records); {
		status := records[i]
		if status == "" {
			break
		}
		file := protocol.ChangedFile{Status: status[:1], Added: -1, Removed: -1}
		paths := 1
		if file.Status == "R" || file.Status == "C" {
			paths = 2
		}
		if i+paths >= len(records) {
			break // A partial record of truncated output.
		}
		if paths == 2 {
			file.OldPath, file.Path = records[i+1], records[i+2]
			if file.Status == "C" {
				file.Status, file.OldPath = "A", ""
			}
		} else {
			file.Path = records[i+1]
		}
		files = append(files, file)
		i += 1 + paths
	}
	return files
}

type lineCount struct {
	added, removed int
	binary         bool
}

// parseNumstat reads `git diff --numstat -z` records by their new path.
func parseNumstat(out []byte) map[string]lineCount {
	counts := map[string]lineCount{}
	records := splitZ(out)
	for i := 0; i < len(records); i++ {
		fields := strings.SplitN(records[i], "\t", 3)
		if len(fields) != 3 {
			break
		}
		path := fields[2]
		if path == "" { // A rename: the old path and the new path follow.
			if i+2 >= len(records) {
				break
			}
			path = records[i+2]
			i += 2
		}
		var count lineCount
		if fields[0] == "-" {
			count = lineCount{added: -1, removed: -1, binary: true}
		} else {
			count.added, _ = strconv.Atoi(fields[0])
			count.removed, _ = strconv.Atoi(fields[1])
		}
		counts[path] = count
	}
	return counts
}

func applyNumstat(files []protocol.ChangedFile, counts map[string]lineCount) {
	for i := range files {
		if count, ok := counts[files[i].Path]; ok {
			files[i].Added, files[i].Removed, files[i].Binary = count.added, count.removed, count.binary
		}
	}
}

// countLines counts the lines of an untracked file. It reads at most budget bytes over
// all calls. It returns -1 for an unknown count.
func countLines(root *os.Root, path string, budget *int) (int, bool) {
	side := readSide(root, path, min(*budget, maxFileSide), 0)
	switch side.State {
	case "binary", "image":
		*budget -= int(side.Size)
		return -1, true
	case "tooLarge":
		// An image can be larger than a text side. Its first bytes are binary data with
		// the signature of an image.
		if *budget < sniffLength {
			return -1, false
		}
		head := readHead(root, path)
		*budget -= len(head)
		return -1, imageType(head) != "" && !textStart(head)
	case "text":
		*budget -= int(side.Size)
		lines := strings.Count(side.Text, "\n")
		if side.Text != "" && !strings.HasSuffix(side.Text, "\n") {
			lines++
		}
		return lines, false
	}
	return -1, false
}

func (s *Server) workspaceFiles(ctx context.Context, id history.SessionID) (protocol.WorkspaceFiles, error) {
	result := protocol.WorkspaceFiles{Paths: []string{}}
	session, err := s.store.Session(id)
	if err != nil {
		return result, err
	}
	workspace, err := agent.Canonical(session.Workspace)
	if err != nil {
		return result, fmt.Errorf("the session workspace is not available: %w", err)
	}
	out, more, err := gitRead(ctx, workspace, maxGitList, "ls-files", "--cached", "--others", "--exclude-standard", "--deduplicate", "-z")
	if isNotRepository(err) {
		result.Reason = notRepository
		return result, nil
	}
	if err != nil {
		return result, err
	}
	result.Repository = true
	for _, path := range splitZ(out) {
		result.Paths = append(result.Paths, strings.TrimSuffix(path, "/"))
	}
	slices.Sort(result.Paths)
	result.Truncated = more
	if len(result.Paths) > maxWorkspaceFiles {
		result.Paths, result.Truncated = result.Paths[:maxWorkspaceFiles], true
	}
	return result, nil
}

// workspacePath reports that path is a clean path below the session workspace.
func workspacePath(path string) bool {
	return filepath.IsLocal(path) && path == filepath.Clean(path) && path != "." && !strings.ContainsRune(path, 0)
}

// workspaceFile reads both sides of one file. Without Git, the baseline is empty, the
// old side is missing, and the new side is the current file.
func (s *Server) workspaceFile(ctx context.Context, id history.SessionID, request *protocol.DiffRequest) (protocol.WorkspaceFile, error) {
	var result protocol.WorkspaceFile
	if request == nil {
		return result, errors.New("missing diff request")
	}
	oldPath := request.OldPath
	if oldPath == "" {
		oldPath = request.Path
	}
	if !workspacePath(request.Path) || !workspacePath(oldPath) {
		return result, errors.New("the file path must name a file in the session workspace")
	}
	result.Path, result.Old = request.Path, protocol.FileSide{State: "missing"}
	target, err := s.resolveDiff(ctx, id, request)
	switch {
	case err == nil:
		result.Baseline = target.baseline
		if result.Old, err = treeSide(ctx, target.workspace, target.baseline.Commit, oldPath); err != nil {
			return result, err
		}
		if target.baseline.To != "" {
			if result.New, err = treeSide(ctx, target.workspace, target.baseline.To, request.Path); err != nil {
				return result, err
			}
		} else if result.New, err = currentSide(target.workspace, request.Path); err != nil {
			return result, err
		}
		if result.Old.State == "text" && result.New.State == "text" {
			result.Changes, err = lineChanges(ctx, &target, oldPath, request.Path, result.Old.Text, result.New.Text)
		}
		return result, err
	case withoutGit(err) && target.workspace != "":
		result.New, err = currentSide(target.workspace, request.Path)
		return result, err
	default:
		return result, err
	}
}

// currentSide reads one path of the current workspace files.
func currentSide(workspace, path string) (protocol.FileSide, error) {
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return protocol.FileSide{}, err
	}
	defer root.Close()
	return readSide(root, path, maxFileSide, maxImageSide), nil
}

// maxLineChanges limits the changed blocks of one file. Thus a reply with two text sides
// at the size limit stays below the message limit. Tests make it smaller.
var maxLineChanges = 10000

// hunkOptions make `git diff` give each block of changed lines as one hunk, without
// unchanged lines. A diff.interHunkContext setting would join near hunks.
var hunkOptions = []string{"-U0", "--inter-hunk-context=0"}

// lineChanges finds the changed lines of a file. It runs `git diff` with the commits and
// paths of the line counts, so that the file attributes apply, such as an eol setting.
// Those lines must fit the two sides of the reply. They do not fit when the file changed
// after its read, or when Git does not compare these two sides, as after `git rm
// --cached`. Then Git compares copies of the two sides.
func lineChanges(ctx context.Context, target *diffTarget, oldPath, path, oldText, newText string) ([]protocol.LineChange, error) {
	if oldText == newText {
		return []protocol.LineChange{}, nil
	}
	paths := []string{oldPath}
	if path != oldPath {
		paths = append(paths, path)
	}
	changes, err := gitHunks(ctx, target.workspace, slices.Concat(diffOptions, hunkOptions, target.sides(), []string{"--"}, paths)...)
	if err != nil || !fits(changes, oldText, newText) {
		if changes, err = copyChanges(ctx, target.workspace, oldText, newText); err != nil {
			return nil, err
		}
	}
	return joinNear(changes), nil
}

// fits reports that changes describe the two texts. The blocks must follow each other,
// and the lines between them must be equal.
func fits(changes []protocol.LineChange, oldText, newText string) bool {
	oldLines, newLines := gitLines(oldText), gitLines(newText)
	same := func(oldLine, newLine, count int) bool {
		for i := range count {
			if !sameLine(oldLines[oldLine+i], newLines[newLine+i]) {
				return false
			}
		}
		return true
	}
	oldLine, newLine := 0, 0
	for _, c := range changes {
		if c.OldFrom < oldLine || c.NewFrom < newLine || c.OldTo < c.OldFrom || c.NewTo < c.NewFrom ||
			c.OldTo > len(oldLines) || c.NewTo > len(newLines) || c.OldFrom-oldLine != c.NewFrom-newLine ||
			!same(oldLine, newLine, c.OldFrom-oldLine) {
			return false
		}
		oldLine, newLine = c.OldTo, c.NewTo
	}
	return len(oldLines)-oldLine == len(newLines)-newLine && same(oldLine, newLine, len(oldLines)-oldLine)
}

// gitLines splits text after each "\n", as Git counts lines.
func gitLines(text string) []string {
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// sameLine compares two lines of Git. The CR of a CRLF line end does not count, because
// Git compares a file after the line end conversion of its attributes.
func sameLine(a, b string) bool {
	text := func(line string) (string, bool) {
		if body, ended := strings.CutSuffix(line, "\n"); ended {
			return strings.TrimSuffix(body, "\r"), true
		}
		return line, false
	}
	textA, endA := text(a)
	textB, endB := text(b)
	return textA == textB && endA == endB
}

// joinNear joins the blocks with the shortest gaps until maxLineChanges blocks remain.
// Of equal gaps, it joins the first ones. A joined block includes the unchanged lines
// between its parts.
func joinNear(changes []protocol.LineChange) []protocol.LineChange {
	if len(changes) <= maxLineChanges {
		return changes
	}
	gap := func(i int) int { return changes[i+1].OldFrom - changes[i].OldTo }
	order := make([]int, len(changes)-1)
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(x, y int) int { return cmp.Compare(gap(x), gap(y)) })
	join := make([]bool, len(order))
	for _, i := range order[:len(changes)-maxLineChanges] {
		join[i] = true
	}
	joined := []protocol.LineChange{changes[0]}
	for i, change := range changes[1:] {
		if join[i] {
			last := &joined[len(joined)-1]
			last.OldTo, last.NewTo = change.OldTo, change.NewTo
		} else {
			joined = append(joined, change)
		}
	}
	return joined
}

// copyChanges compares copies of two texts with `git diff --no-index`. The copies are
// outside the repository, so the file attributes do not apply.
func copyChanges(ctx context.Context, workspace, oldText, newText string) ([]protocol.LineChange, error) {
	dir, err := os.MkdirTemp("", "bbflow-diff-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	oldFile, newFile := filepath.Join(dir, "old"), filepath.Join(dir, "new")
	if err = os.WriteFile(oldFile, []byte(oldText), 0600); err != nil {
		return nil, err
	}
	if err = os.WriteFile(newFile, []byte(newText), 0600); err != nil {
		return nil, err
	}
	return gitHunks(ctx, workspace, slices.Concat([]string{"diff", "--no-index", "--no-color", "--no-ext-diff", "--no-textconv"}, hunkOptions, []string{"--", oldFile, newFile})...)
}

// gitHunks runs a `git diff` command in dir and reads the hunk headers of its output
// while Git writes it. It keeps no other output, so the size of the patch has no limit.
// Git repeats a line of the file after each hunk header, so the patch can be much larger
// than the file. The exit status 1 of `--no-index` reports that the files differ.
func gitHunks(ctx context.Context, dir string, args ...string) ([]protocol.LineChange, error) {
	ctx, cancel := context.WithTimeout(ctx, gitReadTimeout)
	defer cancel()
	cmd := gitCommand(ctx, dir, args...)
	cmd.Env = append(cmd.Env, "GIT_LITERAL_PATHSPECS=1")
	var stderr bytes.Buffer
	cmd.Stderr = &limitedWriter{buffer: &stderr, limit: 4096}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	changes, readErr := parseHunks(stdout)
	if readErr != nil {
		cancel()
	}
	err = cmd.Wait()
	switch {
	case readErr != nil:
		return nil, readErr
	case ctx.Err() == context.DeadlineExceeded:
		return nil, fmt.Errorf("git diff took more than %s", gitReadTimeout)
	}
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return nil, &gitError{command: "diff", err: err, stderr: strings.TrimSpace(stderr.String())}
	}
	return changes, nil
}

// parseHunks reads the hunk headers of `git diff -U0` output, such as
// "@@ -12,3 +12,0 @@". A header gives the first line and the line count of each side.
// A count of 0 gives the line before the change, and an omitted count is 1. Other
// lines of the output start with another character.
func parseHunks(out io.Reader) ([]protocol.LineChange, error) {
	changes := []protocol.LineChange{}
	side := func(text string) (from, to int, err error) {
		start, count, found := strings.Cut(text, ",")
		first, err := strconv.Atoi(start)
		lines := 1
		if err == nil && found {
			lines, err = strconv.Atoi(count)
		}
		if err != nil || first < 0 || lines < 0 || (lines > 0 && first == 0) {
			return 0, 0, fmt.Errorf("unexpected git diff hunk %q", text)
		}
		if lines > 0 {
			first--
		}
		return first, first + lines, nil
	}
	reader := bufio.NewReaderSize(out, 64<<10)
	lineStart := true
	for {
		// A line longer than the buffer comes in parts. Only the first part can start a
		// header.
		part, err := reader.ReadSlice('\n')
		if header, found := bytes.CutPrefix(part, []byte("@@ -")); lineStart && found {
			oldRange, rest, ok := strings.Cut(string(header), " +")
			newRange, _, closed := strings.Cut(rest, " @@")
			if !ok || !closed {
				return nil, fmt.Errorf("unexpected git diff hunk %q", strings.TrimSpace(string(part)))
			}
			var change protocol.LineChange
			var sideErr error
			if change.OldFrom, change.OldTo, sideErr = side(oldRange); sideErr != nil {
				return nil, sideErr
			}
			if change.NewFrom, change.NewTo, sideErr = side(newRange); sideErr != nil {
				return nil, sideErr
			}
			changes = append(changes, change)
		}
		switch {
		case err == nil:
			lineStart = true
		case errors.Is(err, bufio.ErrBufferFull):
			lineStart = false
		case errors.Is(err, io.EOF):
			return changes, nil
		default:
			return nil, err
		}
	}
}

// workspaceFolders lists the entries of folders in the session workspace. An empty
// path names the workspace folder. The lists work without Git. A path that is not a
// folder now has Missing, so that one removed folder does not fail a refresh.
func (s *Server) workspaceFolders(ctx context.Context, id history.SessionID, request *protocol.DiffRequest) (protocol.WorkspaceFolders, error) {
	result := protocol.WorkspaceFolders{Folders: []protocol.WorkspaceFolder{}}
	if request == nil || len(request.Folders) == 0 {
		return result, errors.New("missing folder paths")
	}
	if len(request.Folders) > maxFolderRequest {
		return result, fmt.Errorf("one request lists at most %d folders", maxFolderRequest)
	}
	for _, path := range request.Folders {
		if path != "" && !workspacePath(path) {
			return result, errors.New("the folder path must name a folder in the session workspace")
		}
	}
	session, err := s.store.Session(id)
	if err != nil {
		return result, err
	}
	workspace, err := agent.Canonical(session.Workspace)
	if err != nil {
		return result, fmt.Errorf("the session workspace is not available: %w", err)
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return result, err
	}
	defer root.Close()
	budget := maxFolderEntries
	for _, path := range request.Folders {
		if err = ctx.Err(); err != nil {
			return result, err
		}
		folder := readFolder(root, path, budget)
		budget -= len(folder.Entries)
		// Git finds the repository from the folder. Thus a submodule and a nested
		// repository use their own ignore rules.
		ignored, err := ignoredNames(ctx, filepath.Join(workspace, path), folder.Entries)
		if err != nil && result.IgnoreError == "" {
			result.IgnoreError = err.Error()
		}
		for i := range folder.Entries {
			folder.Entries[i].Ignored = ignored[folder.Entries[i].Name]
		}
		result.Folders = append(result.Folders, folder)
	}
	return result, nil
}

// readFolder lists one folder through os.Root, which refuses paths that leave the
// workspace. A symlink in the path is not followed. The list omits `.git`. It puts
// folders first and sorts names without case. Truncated reports that the folder has
// more than limit entries. The kept entries are then an arbitrary part of the folder.
func readFolder(root *os.Root, path string, limit int) protocol.WorkspaceFolder {
	folder := protocol.WorkspaceFolder{Path: path, Entries: []protocol.FolderEntry{}}
	name := "."
	if path != "" {
		name = path
		parts := strings.Split(path, string(filepath.Separator))
		for i := range parts {
			info, err := root.Lstat(filepath.Join(parts[:i+1]...))
			if err != nil || !info.IsDir() {
				folder.Missing = true
				return folder
			}
		}
	}
	dir, err := root.Open(name)
	if err != nil {
		folder.Missing = true
		return folder
	}
	defer dir.Close()
	// Read one more entry than the limit to detect a longer folder. `.git` takes one
	// place in the read.
	entries, err := dir.ReadDir(limit + 2)
	if err != nil && !errors.Is(err, io.EOF) {
		folder.Missing = true
		return folder
	}
	for _, entry := range entries {
		if entry.Name() == ".git" {
			continue
		}
		if len(folder.Entries) == limit {
			folder.Truncated = true
			break
		}
		kind := "other"
		switch mode := entry.Type(); {
		case mode.IsDir():
			kind = "folder"
		case mode.IsRegular():
			kind = "file"
		case mode&fs.ModeSymlink != 0:
			kind = "symlink"
		}
		folder.Entries = append(folder.Entries, protocol.FolderEntry{Name: entry.Name(), Kind: kind})
	}
	slices.SortFunc(folder.Entries, func(a, b protocol.FolderEntry) int {
		if a.Kind != b.Kind && (a.Kind == "folder" || b.Kind == "folder") {
			if a.Kind == "folder" {
				return -1
			}
			return 1
		}
		if order := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); order != 0 {
			return order
		}
		return strings.Compare(a.Name, b.Name)
	})
	return folder
}

// ignoredNames returns the entries of dir that Git ignores. It returns no names without
// Git. `./` keeps Git from reading a name that starts with a colon as pathspec magic.
func ignoredNames(ctx context.Context, dir string, entries []protocol.FolderEntry) (map[string]bool, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, gitReadTimeout)
	defer cancel()
	var input strings.Builder
	for _, entry := range entries {
		input.WriteString("./" + entry.Name + "\x00")
	}
	cmd := gitCommand(ctx, dir, "check-ignore", "-z", "--stdin")
	cmd.Stdin = strings.NewReader(input.String())
	var stderr bytes.Buffer
	cmd.Stderr = &limitedWriter{buffer: &stderr, limit: 4096}
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("git check-ignore took more than %s", gitReadTimeout)
		}
		failure := &gitError{command: "check-ignore", err: err, stderr: strings.TrimSpace(stderr.String())}
		// Git exits with status 1 when it ignores none of the names.
		if isQuietMiss(failure) || withoutGit(failure) {
			return nil, nil
		}
		return nil, failure
	}
	ignored := map[string]bool{}
	for _, name := range splitZ(out) {
		ignored[strings.TrimPrefix(name, "./")] = true
	}
	return ignored, nil
}

// treeSide reads one path from the tree of a commit. The path is relative to the
// workspace, which can be a repository subfolder.
func treeSide(ctx context.Context, workspace, commit, path string) (protocol.FileSide, error) {
	missing := protocol.FileSide{State: "missing"}
	out, _, err := gitRead(ctx, workspace, 64<<10, "ls-tree", "-l", "-z", commit, "--", path)
	if err != nil {
		return missing, err
	}
	entry, _, found := strings.Cut(string(out), "\x00")
	if !found {
		return missing, nil
	}
	meta, name, _ := strings.Cut(entry, "\t")
	if name != filepath.ToSlash(path) {
		return missing, nil // Git listed the contents of a folder.
	}
	fields := strings.Fields(meta) // mode, type, object, size
	if len(fields) != 4 {
		return missing, fmt.Errorf("unexpected git ls-tree output for %q", path)
	}
	if fields[1] != "blob" {
		return protocol.FileSide{State: "other"}, nil
	}
	side := protocol.FileSide{Symlink: fields[0] == "120000"}
	side.Size, _ = strconv.ParseInt(fields[3], 10, 64)
	limit := maxFileSide
	if side.Size > maxFileSide && side.Size <= maxImageSide && !side.Symlink {
		// Only an image can be larger than a text side. Its first bytes identify it.
		head, _, err := gitRead(ctx, workspace, sniffLength, "cat-file", "blob", fields[2])
		if err != nil {
			return missing, err
		}
		if imageType(head) != "" {
			limit = maxImageSide
		}
	}
	if side.Size > int64(limit) {
		side.State = "tooLarge"
		return side, nil
	}
	data, _, err := gitRead(ctx, workspace, limit, "cat-file", "blob", fields[2])
	if err != nil {
		return missing, err
	}
	if side.Symlink {
		setText(&side, data)
	} else {
		setContent(&side, data, maxFileSide)
	}
	return side, nil
}

// readSide reads one path of the current workspace. Text and binary data hold at most
// limit bytes, and an image at most imageLimit bytes. os.Root refuses paths and symlinks
// that leave the workspace. A symlink holds its target text and is not followed.
func readSide(root *os.Root, path string, limit, imageLimit int) protocol.FileSide {
	info, err := root.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return protocol.FileSide{State: "missing"}
		}
		return protocol.FileSide{State: "other"}
	}
	side := protocol.FileSide{Size: info.Size()}
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := root.Readlink(path)
		if err != nil {
			return protocol.FileSide{State: "other"}
		}
		side.Symlink = true
		side.Size = int64(len(target))
		setText(&side, []byte(target))
		return side
	}
	if !info.Mode().IsRegular() {
		side.State = "other"
		return side
	}
	most := max(limit, imageLimit)
	if side.Size > int64(most) {
		side.State = "tooLarge"
		return side
	}
	file, err := openRegular(root, path)
	if err != nil {
		return protocol.FileSide{State: "other"}
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err == nil && len(data) > limit && most > limit && imageType(data) != "" {
		// Only an image can be larger than a text side. Its first bytes identify it.
		var rest []byte
		rest, err = io.ReadAll(io.LimitReader(file, int64(most-len(data))+1))
		data = append(data, rest...)
	}
	if err != nil {
		return protocol.FileSide{State: "other"}
	}
	stat := side.Size
	side.Size = int64(len(data))
	if len(data) <= most {
		setContent(&side, data, limit)
	}
	if len(data) > most || side.State == "tooLarge" {
		// The read can stop before the end. Report the larger size.
		side.State, side.Size = "tooLarge", max(stat, side.Size)
	}
	return side
}

// openRegular opens a regular file of the workspace. O_NONBLOCK keeps a special file
// that replaced the regular file from blocking.
func openRegular(root *os.Root, path string) (*os.File, error) {
	file, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, errors.New("not a regular file")
	}
	return file, nil
}

// readHead reads the first bytes of a regular file of the workspace. They identify its
// format.
func readHead(root *os.Root, path string) []byte {
	file, err := openRegular(root, path)
	if err != nil {
		return nil
	}
	defer file.Close()
	head := make([]byte, sniffLength)
	n, _ := io.ReadFull(file, head)
	return head[:n]
}

// isText reports text. Like Git, it treats a NUL byte in the first 8000 bytes as
// binary. Invalid UTF-8 is binary too.
func isText(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), 8000)], 0) < 0 && utf8.Valid(data)
}

// textStart reports that the first bytes of a file can start text. The read can cut the
// last character, so a cut UTF-8 sequence at the end does not make them binary.
func textStart(head []byte) bool {
	for cut := 0; cut < utf8.UTFMax && cut <= len(head); cut++ {
		if isText(head[:len(head)-cut]) {
			return true
		}
	}
	return false
}

// setText stores text, or marks the side as binary.
func setText(side *protocol.FileSide, data []byte) {
	if !isText(data) {
		side.State = "binary"
		return
	}
	side.State, side.Text = "text", string(data)
}

// setContent stores text, an image, or binary data. Text stays text, also when it starts
// like an image. Text and binary data hold at most textLimit bytes. Larger data is too
// large, unless it is an image.
func setContent(side *protocol.FileSide, data []byte, textLimit int) {
	switch text, media := isText(data), imageType(data); {
	case text && len(data) <= textLimit:
		side.State, side.Text = "text", string(data)
	case !text && media != "":
		side.State, side.MediaType, side.Data = "image", media, data
	case len(data) > textLimit:
		side.State = "tooLarge"
	default:
		side.State = "binary"
	}
}

// imageType returns the media type of data in an image format that the file views show.
// It reads only the first bytes, not the file extension. Other data gives an empty
// string. SVG is text, so the client shows it from its text.
func imageType(data []byte) string {
	switch media := http.DetectContentType(data); media {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return media
	}
	return ""
}
