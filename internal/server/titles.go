package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"bbflow/internal/guard"
	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/protocol"
)

const (
	// titleTimeout limits one title command. Agent CLIs can need several seconds to start.
	titleTimeout = 90 * time.Second
	// titleInput limits the message text that the title command receives.
	titleInput = 2000
	// titleOutput limits the output that the server reads from the title command.
	titleOutput = 64 << 10
	// titleRunes is the maximum length of a session name.
	titleRunes = 200
)

// titleTool returns the title tool of a plugin with Title. Its command uses program as
// the CLI path of a plugin with sessions, and the model and the effort. Model and Effort
// of the tool are the defaults of the plugin.
func titleTool(p *plugin.Plugin, program, model, effort string) protocol.TitleTool {
	m := p.Manifest()
	typ := ""
	if m.Models != nil {
		typ = string(m.ID)
	}
	return protocol.TitleTool{
		ID:      string(m.ID),
		Name:    m.TitleDisplayName(),
		Origin:  p.Origin(),
		Command: plugin.TitleCommand(m, program, model, effort),
		Type:    typ,
		Model:   m.Title.DefaultModel,
		Effort:  m.Title.DefaultEffort,
	}
}

// titleToolsFor returns the title tools of the plugins of reg, with their default model
// and effort. programs holds the CLI path of each plugin.
func titleToolsFor(reg *plugin.Registry, programs map[string]string) []protocol.TitleTool {
	tools := []protocol.TitleTool{}
	for _, p := range reg.TitlePlugins() {
		m := p.Manifest()
		tools = append(tools, titleTool(p, programs[string(m.ID)], m.Title.DefaultModel, m.Title.DefaultEffort))
	}
	return tools
}

// pathMask replaces the characters that start or separate a local path in the message.
// The look-alike characters keep the text readable for the model. No path, home
// reference, or link in the masked text names a file. cleanTitle changes them back.
var pathMask = strings.NewReplacer("/", "\u2215", "~", "\u223c")
var pathUnmask = strings.NewReplacer("\u2215", "/", "\u223c", "~")

// findTitleToolFor returns the title tool of a choice among the plugins of reg, with the
// command of the chosen model and effort. programs holds the CLI path of each plugin.
func findTitleToolFor(reg *plugin.Registry, choice history.TitleChoice, programs map[string]string) (protocol.TitleTool, error) {
	id := choice.Tool
	plug := history.TitlePlugin(reg, id)
	if plug != nil && plug.Manifest().Models != nil {
		if err := plugin.ValidateChoices(plug.Manifest(), plugin.ModeTitle, choice.Model, choice.Effort, ""); err != nil {
			return protocol.TitleTool{}, fmt.Errorf("invalid title tool options: %w", err)
		}
	} else if choice.Model != "" || choice.Effort != "" {
		return protocol.TitleTool{}, errors.New("only title tools with model support take a model and an effort")
	}
	if plug != nil {
		tool := titleTool(plug, programs[id], choice.Model, choice.Effort)
		// The model, the effort, and the CLI path can make the command too long.
		if err := plugin.ValidateCommand(tool.Command); err != nil {
			return protocol.TitleTool{}, fmt.Errorf("title command: %w", err)
		}
		return tool, nil
	}
	if id == "" || id == "none" {
		return protocol.TitleTool{}, errors.New("choose a title tool")
	}
	return protocol.TitleTool{}, fmt.Errorf("title tool must be one of %s", strings.Join(history.TitleToolsFor(reg), ", "))
}

// titleToolName returns the name of a title tool ID for a message, also for none.
func titleToolName(reg *plugin.Registry, id string) string {
	switch id {
	case "", "none":
		return "None"
	}
	if p := history.TitlePlugin(reg, id); p != nil {
		return p.Manifest().TitleDisplayName()
	}
	return id
}

// titleSample is the message of a title test. It is like a first message of a session.
const titleSample = "The login page redirects to a blank page after sign-in. Find the cause and fix it."

// listTitleTools returns all built-in and installed external title tools for title-tools.
func (s *Server) listTitleTools() (protocol.TitleTools, error) {
	reg, settings, err := s.registry()
	if err != nil {
		return protocol.TitleTools{}, err
	}
	return protocol.TitleTools{Tools: titleToolsFor(reg, toolPrograms(settings)), Sample: titleSample}, nil
}

// testTitleTool runs a title tool once with the sample message and returns the title. It
// saves nothing.
func (s *Server) testTitleTool(ctx context.Context, choice history.TitleChoice) (protocol.TitleTest, error) {
	reg, settings, err := s.registry()
	if err != nil {
		return protocol.TitleTest{}, err
	}
	tool, err := findTitleToolFor(reg, choice, toolPrograms(settings))
	if err != nil {
		return protocol.TitleTest{}, err
	}
	title, err := runTitleCommand(ctx, tool.Command, titleSample)
	return protocol.TitleTest{Title: title}, err
}

// setTitleTool saves the title tool of the settings. Each tool except none must first
// pass a title test. A failed test saves nothing, and its error tells that the tool is
// not configured. The test holds no lock, so other settings can save while it runs. The
// save applies only when no other title tool change, CLI path change, or plugin update
// saved during the test. A client that disconnects during the test cancels it, and the
// tool does not save.
func (s *Server) setTitleTool(ctx context.Context, choice history.TitleChoice) (protocol.TitleToolSet, error) {
	id := choice.Tool
	var result protocol.TitleToolSet
	reg, before, err := s.registry()
	if err != nil {
		return result, err
	}
	name := "None"
	if id != "none" {
		tool, err := findTitleToolFor(reg, choice, toolPrograms(before))
		if err != nil {
			return result, err
		}
		name = tool.Name
		if result.Title, err = runTitleCommand(ctx, tool.Command, titleSample); err != nil {
			return result, s.notConfigured(tool, err)
		}
		if err = ctx.Err(); err != nil {
			return result, err
		}
		if plug := history.TitlePlugin(reg, id); plug != nil {
			if plug.Manifest().HasSession() {
				choice.Path = before.PluginPath(plug.Manifest().ID)
			}
			choice.TestedCommand = tool.Command
		}
	}
	result.Settings, err = s.store.SetTitleTool(choice, before.Choice())
	if errors.Is(err, history.ErrTitleChanged) {
		latestReg, latest, readErr := s.registry()
		if readErr == nil && latest.Choice() == before.Choice() {
			if latest.PluginPath(plugin.ID(id)) != before.PluginPath(plugin.ID(id)) {
				return result, fmt.Errorf("%s did not save, because the CLI path of its tool changed during the test; test it again", name)
			}
			return result, fmt.Errorf("%s did not save, because its plugin manifest changed during the test; test it again", name)
		}
		current := "another tool"
		if readErr == nil {
			current = titleToolName(latestReg, latest.TitleTool)
		}
		return result, fmt.Errorf("%s did not save, because another change selected %s during the test", name, current)
	}
	return result, err
}

// notConfigured returns the error of a failed title test. It names the title tool that
// is saved now, because another change can save during the test.
func (s *Server) notConfigured(tool protocol.TitleTool, err error) error {
	reg, current, readErr := s.registry()
	if readErr != nil {
		return fmt.Errorf("%s is not configured. The test failed: %w", tool.Name, err)
	}
	// The command of the saved model and effort of the tool.
	saved := tool.Command
	if plug := history.TitlePlugin(reg, tool.ID); plug != nil {
		saved = plugin.TitleCommand(plug.Manifest(), toolPrograms(current)[tool.ID], current.TitleModel, current.TitleEffort)
	}
	switch {
	case current.TitleTool == tool.ID && saved != tool.Command:
		return fmt.Errorf("%s is still the title tool, with its saved model. The test of the new model failed: %w", tool.Name, err)
	case current.TitleTool == tool.ID:
		return fmt.Errorf("%s is still the title tool, but its test failed: %w", tool.Name, err)
	default:
		return fmt.Errorf("%s is not configured. The title tool is still %s. The test failed: %w", tool.Name, titleToolName(reg, current.TitleTool), err)
	}
}

// titleMarker starts the answer line. Agent CLIs can print status lines, the request,
// and errors on standard output, also with exit status 0. The marker separates the
// answer from that output. The instruction describes the marker but does not contain
// it, so that a CLI that prints the request back does not print a marker.
const titleMarker = "bbflow-title:"

// Keep plain text at the start of the request. Some CLIs treat a prompt that starts
// with "!" or "/" as a command.
const titleInstruction = `Write a short title for a work session. The session starts with the user message below.
Use at most 8 words. Use the language of the message. Do not use quotes, Markdown, or a period at the end.
Reply with one line only. Start the line with the word bbflow-title and a colon, then write the title.

<message>
%s
</message>
`

// titleRequest returns the standard input for the title command. It removes terminal
// escape sequences, as parseTitle does, cuts the message at a rune boundary, and masks
// local paths. It breaks each marker in the message, so that the message cannot supply
// the answer line.
func titleRequest(message string) string {
	message = terminalEscapes.ReplaceAllString(message, "")
	message = pathMask.Replace(strings.TrimSpace(message))
	if len(message) > titleInput {
		cut := titleInput
		for cut > 0 && !utf8.RuneStart(message[cut]) {
			cut--
		}
		message = message[:cut] + "…"
	}
	for i := markerIndex(message); i >= 0; i = markerIndex(message) {
		message = message[:i+len(titleMarker)-1] + " :" + message[i+len(titleMarker):]
	}
	return fmt.Sprintf(titleInstruction, message)
}

// markerIndex returns the byte index of the first title marker in text, in any letter
// case, or -1.
func markerIndex(text string) int {
	for i := 0; i+len(titleMarker) <= len(text); i++ {
		if strings.EqualFold(text[i:i+len(titleMarker)], titleMarker) {
			return i
		}
	}
	return -1
}

// terminalEscapes matches the escape sequences for colors, cursor control, and links. A
// CLI can print them also when its output is not a terminal. For example, fm prints
// its license error in color.
var terminalEscapes = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)|[ -/]*[0-~])`)

// parseTitle reads the title from the command output. It uses the last line that
// starts with the marker, after Markdown marks and spaces. Other output is rejected,
// because it can be an error message or a status line.
func parseTitle(output string) (string, error) {
	output = terminalEscapes.ReplaceAllString(output, "")
	lines := 0
	for _, line := range slices.Backward(strings.Split(output, "\n")) {
		line = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, line)
		if line = strings.Join(strings.Fields(line), " "); line == "" {
			continue
		}
		lines++
		answer := strings.TrimLeft(line, "#>*-•`_ ")
		if len(answer) < len(titleMarker) || !strings.EqualFold(answer[:len(titleMarker)], titleMarker) {
			continue
		}
		if answer = cleanTitle(answer[len(titleMarker):]); answer == "" {
			return "", errors.New("the command printed an empty title")
		}
		return answer, nil
	}
	if lines == 0 {
		return "", errors.New("the command printed no title")
	}
	first := ""
	for _, line := range strings.Split(output, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			first = cleanTitle(line)
			break
		}
	}
	count := "lines"
	if lines == 1 {
		count = "line"
	}
	return "", fmt.Errorf("the command printed %d %s, but no line starts with %q. First line: %s", lines, count, titleMarker, first)
}

// cleanTitle removes common labels, quotes, and Markdown marks from one line. It changes
// masked path characters back. It keeps at most titleRunes characters.
func cleanTitle(line string) string {
	line = pathUnmask.Replace(line)
	for {
		before := line
		line = strings.TrimLeft(line, "#>*-• ")
		if len(line) >= 6 && strings.EqualFold(line[:6], "title:") {
			line = line[6:]
		}
		line = strings.TrimSpace(line)
		line = strings.Trim(line, "\"'`*_“”‘’「」")
		line = strings.TrimRight(line, ".。 ")
		if line == before {
			break
		}
	}
	if runes := []rune(line); len(runes) > titleRunes {
		line = strings.TrimSpace(string(runes[:titleRunes]))
	}
	return line
}

// limitedBuffer keeps the first limit bytes and discards the rest. Its buffer is not
// embedded, so io.Copy cannot pass the limit through the ReadFrom of bytes.Buffer.
type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string { return b.buf.String() }

// runTitleCommand runs the title command once through runCLI, in the shell of the user,
// as a session command runs. The request goes to standard input. The server never puts
// message text in the command line.
func runTitleCommand(ctx context.Context, command, message string) (string, error) {
	if strings.TrimSpace(command) == "" {
		return "", errors.New("the title command is empty")
	}
	shell, _, err := serverShell()
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(message) == "" {
		return "", errors.New("message is empty")
	}
	output, err := runCLI(ctx, shell, command, titleRequest(message), nil, titleTimeout, titleOutput)
	if err != nil {
		return "", err
	}
	return parseTitle(output)
}

// runCLI runs a command once with shell -c and returns its standard output. The command
// is not an interactive shell, and it is not a session terminal. It runs in an empty
// temporary folder, so that agent CLIs do not read project files. extraEnv adds to
// terminalEnv. Standard output keeps the first limit bytes.
func runCLI(ctx context.Context, shell, command, input string, extraEnv []string, timeout time.Duration, limit int) (string, error) {
	return runProgram(ctx, shell, []string{"-c", command}, input, extraEnv, timeout, limit)
}

func runProgram(ctx context.Context, program string, args []string, input string, extraEnv []string, timeout time.Duration, limit int) (string, error) {
	dir, err := os.MkdirTemp("", "bbflow-cli-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	cmd.Env = append(terminalEnv(), extraEnv...)
	cmd.Stdin = strings.NewReader(input)
	stdout := &limitedBuffer{limit: limit}
	stderr := &limitedBuffer{limit: 4 << 10}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	// Stop the whole process group. An agent CLI can start child processes.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	err = cmd.Run()
	if ctx.Err() != nil {
		return "", fmt.Errorf("the command did not finish in %s", timeout)
	}
	if err != nil {
		return "", commandError(err, stderr)
	}
	return stdout.String(), nil
}

// commandError explains the failure of a CLI command with its standard error.
func commandError(err error, stderr *limitedBuffer) error {
	detail := strings.TrimSpace(terminalEscapes.ReplaceAllString(stderr.String(), ""))
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 127 {
		return fmt.Errorf("the CLI is not installed or not on the PATH of the server: %s", detail)
	}
	if detail == "" {
		return fmt.Errorf("the command ended with %w", err)
	}
	return fmt.Errorf("the command ended with %w: %s", err, detail)
}

// receiptPrefix starts the input ID of a send from the message editor. The rest is the
// pending draft revision of the send.
const receiptPrefix = "draft-"

// titleAfterReceipt runs on the PTY goroutine after the PTY accepts an input with an
// ID. For a send from the message editor, the ID names its pending draft revision, and
// data holds the accepted bytes. The first such send with text claims the title of the
// session, in the order that the PTY accepts input. Only the command runs later in a job.
func (s *Server) titleAfterReceipt(sid history.SessionID, inputID string, data []byte) {
	revision, err := strconv.ParseInt(strings.TrimPrefix(inputID, receiptPrefix), 10, 64)
	if !strings.HasPrefix(inputID, receiptPrefix) || err != nil || revision <= 0 {
		return
	}
	text, command, ok := s.claimTitle(sid, revision, data)
	if !ok {
		return
	}
	s.jobs.Add(1)
	guard.Go(fmt.Sprintf("session %s: title", sid), func() {
		defer s.jobs.Done()
		s.generateTitle(sid, command, text)
	})
}

// editorBytes returns the two inputs that the message editor can write for a send:
// with bracketed paste, and without it. It follows composeInput in web/src/composer.tsx.
// Attachment paths follow the text in single quotes, one on each line. Line breaks
// become carriage returns, and a carriage return ends the input.
func editorBytes(text string, paths []string) (bracketed, plain string) {
	paste := strings.ReplaceAll(editorMessage(text, paths), "\n", "\r")
	return "\x1b[200~" + paste + "\x1b[201~\r", paste + "\r"
}

// editorMessage returns the message that the message editor sends: the text, then each
// attachment path in single quotes on its own line. Each line break is a line feed.
func editorMessage(text string, paths []string) string {
	quoted := make([]string, len(paths))
	for i, path := range paths {
		quoted[i] = "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
	}
	message := text
	if text != "" && len(quoted) > 0 {
		message += "\n\n"
	}
	message += strings.Join(quoted, "\n")
	return strings.ReplaceAll(strings.ReplaceAll(message, "\r\n", "\n"), "\r", "\n")
}

// claimTitle checks a receipt and records the first verified send with text. The input
// ID comes from the browser, so the accepted bytes must be exactly the input that the
// editor writes for the named revision. The title event records the send also when it
// starts no request. Thus a later send never becomes the first message, also after the
// user selects a title tool or removes a user title. ok reports a request to start.
func (s *Server) claimTitle(sid history.SessionID, revision int64, data []byte) (text, command string, ok bool) {
	send, pending, err := s.store.PendingSend(sid, revision)
	if err != nil || !pending || strings.TrimSpace(send.Text) == "" {
		return "", "", false
	}
	paths := make([]string, 0, len(send.Attachments))
	for _, id := range send.Attachments {
		attachment, err := s.attachment(sid, id, false)
		if err != nil {
			return "", "", false
		}
		paths = append(paths, attachment.Path)
	}
	if bracketed, plain := editorBytes(send.Text, paths); string(data) != bracketed && string(data) != plain {
		return "", "", false
	}
	return s.claimFirstSend(sid, revision, send.Text)
}

// titleAfterStart claims the title of a session for the first message that its startup
// command passed to the agent. The server made this send from the pending draft
// revision, so there are no input bytes to check. It runs on the PTY goroutine.
func (s *Server) titleAfterStart(sid history.SessionID, revision int64, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	text, command, ok := s.claimFirstSend(sid, revision, text)
	if !ok {
		return
	}
	s.jobs.Add(1)
	guard.Go(fmt.Sprintf("session %s: title", sid), func() {
		defer s.jobs.Done()
		s.generateTitle(sid, command, text)
	})
}

// claimFirstSend records the title event for a verified send with text. See claimTitle.
func (s *Server) claimFirstSend(sid history.SessionID, revision int64, sent string) (text, command string, ok bool) {
	reg, settings, err := s.registry()
	if err != nil {
		return "", "", false
	}
	session, err := s.store.Session(sid)
	// A session from before the upgrade has no derived title. The archive cannot show
	// that this send is its first, so it gets no automatic title.
	if err != nil || session.AutoTitle == "" {
		return "", "", false
	}
	tool, err := findTitleToolFor(reg, settings.Choice(), toolPrograms(settings))
	requested := err == nil && session.Title == ""
	if claimed, err := s.store.ClaimTitle(sid, revision, settings.TitleTool, requested); err != nil || !claimed || !requested {
		return "", "", false
	}
	return sent, tool.Command, true
}

// generateTitle replaces the derived title of a session with a summary of its first
// send. The title event already claims the request, so it runs at most once for each
// session, also after a restart or a lost receipt in the browser. A failure keeps the
// current title and does not run again.
func (s *Server) generateTitle(sid history.SessionID, command, text string) {
	title, err := runTitleCommand(s.ctx, command, text)
	if err == nil {
		err = s.store.SetAutoTitle(sid, title)
	}
	if err != nil {
		if s.ctx.Err() == nil {
			log.Printf("session %s: title command: %v", sid, err)
		}
		return
	}
	s.titles.Add(1)
}
