package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"bbflow/internal/acp"
	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/plugin/builtin"
	"bbflow/internal/protocol"
	agent "bbflow/internal/runtime"
)

// A chat session runs the CLI without a PTY. Each turn is a run
// of the session. The stdin, stdout, and stderr events of the run are the original
// evidence, and the steps and the reply of a turn are derived from them. See
// agent.RunChat. The turns of bbflow 0.0.39 and 0.0.40 ran in a PTY, and the server reads
// them from their recorded output.

// Claude Code reads the message and approval decisions from one pipe.
// The other print commands use the message argument of the manifest.
func chatCommand(m plugin.Manifest, command string) string {
	if m.ID == builtin.ClaudeID {
		return command + " --input-format stream-json --permission-prompt-tool stdio"
	}
	return command
}

// chatLaunch returns the command of a chat turn and the chat part of its launch. command
// is the command of the chat mode of the plugin with the options of choices. native is
// the native session ID of the earlier turns of the same tool, or empty for a new native
// session. folder is the handoff folder of a new native session, or empty.
//
// Codex and ACP take the choices and message over the protocol. Print mode
// adds any resume or handoff options of the plugin to the command.
func (s *Server) chatLaunch(m plugin.Manifest, command string, choices history.Choices, native protocol.NativeSessionID, folder string, message int64) (string, *agent.Chat, error) {
	if m.Chat == nil {
		return "", nil, errors.New("this tool has no chat mode; choose another tool")
	}
	if message == 0 {
		return "", nil, errors.New("write a message before starting a chat turn")
	}
	chat := &agent.Chat{Version: s.version}
	if m.Chat.Protocol == plugin.ChatCodex {
		chat.Codex = &agent.CodexTurn{Resume: history.NativeSessionID(nativeID(string(native), ""))}
		return command, chat, nil
	}
	if m.Chat.ACP() {
		chat.ACP = &acp.Turn{Resume: string(native), Model: choices.Model, Effort: choices.Effort, Mode: m.Chat.Permissions[choices.Permission].Mode}
		if native == "" {
			chat.ACP.Folder = folder
		}
		return command, chat, nil
	}
	if folder != "" {
		folder = shellQuote(folder)
	}
	return plugin.WithChat(m, chatCommand(m, command), string(native), folder), chat, nil
}

// isChat tells that a session is a chat.
func isChat(session history.Session) bool {
	return session.Preparation != nil && session.Preparation.Chat
}

// startupCommand reads the command that the start event of a run typed into its shell.
func startupCommand(start []byte) string {
	var event struct {
		Command string `json:"startupCommand"`
	}
	json.Unmarshal(start, &event)
	return event.Command
}

// Limits of the text of a step that a chat-turns reply carries. The recording keeps the
// whole output.
const (
	chatStepText   = 8000
	chatStepOutput = 4000
	chatInputText  = 300
	chatProblem    = 2000
)

// Limits of a chat-turns page, in bytes of JSON. A page holds at least one turn, so the
// limit of a turn keeps a page below the limit of a Connect message.
const (
	chatPageSize = 256 << 10
	chatTurnSize = 1 << 20
	chatReply    = 100000
	chatDenials  = 100
)

// A page always includes the newest turn in range, even if it alone exceeds
// chatPageSize. Earlier turns remain available by run ID.
func (s *Server) chatTurnPage(ctx context.Context, sid history.SessionID, before history.RunID, since int64) (protocol.ChatTurns, error) {
	if since < 0 {
		return protocol.ChatTurns{}, errors.New("invalid chat sequence")
	}
	if before != "" && since != 0 {
		return protocol.ChatTurns{}, errors.New("cannot use both run and since")
	}
	session, err := s.store.Session(sid)
	if err != nil {
		return protocol.ChatTurns{}, err
	}
	page := protocol.ChatTurns{Turns: []protocol.ChatTurn{}}
	if !isChat(session) {
		if before != "" {
			return page, errors.New("this turn is not in the chat")
		}
		return page, nil
	}
	upper, number, err := s.store.ChatCursor(sid, before)
	if err != nil {
		return page, err
	}
	var size int
pages:
	for number > 0 {
		if err := ctx.Err(); err != nil {
			return protocol.ChatTurns{}, err
		}
		batch, next, err := s.store.ChatBatch(sid, upper)
		if err != nil {
			return protocol.ChatTurns{}, err
		}
		if len(batch) == 0 {
			break
		}
		if before == "" && len(page.Turns) == 0 {
			page.Through = batch[0].Last
		}
		// Runs in a session do not overlap. Stop at the first unchanged run
		// before loading results. A new run can still have no events.
		unchanged := slices.IndexFunc(batch, func(r history.ChatRecord) bool {
			return r.Last != 0 && r.Last <= since
		})
		if unchanged == 0 {
			break
		}
		if unchanged > 0 {
			batch = batch[:unchanged]
		}
		cached, err := s.store.ChatResults(batch)
		if err != nil {
			return protocol.ChatTurns{}, err
		}
		for _, r := range batch {
			if err := ctx.Err(); err != nil {
				return protocol.ChatTurns{}, err
			}
			turn, err := s.readChatTurn(ctx, session, r, number, cached[r.ID])
			if err != nil {
				return protocol.ChatTurns{}, err
			}
			if before == "" && len(page.Turns) == 0 && turn.ToolType == string(builtin.ClaudeID) && turn.Ended != "" {
				init, err := s.store.ChatInit(sid, r.ID, r.Last)
				if err != nil {
					return protocol.ChatTurns{}, err
				}
				turn.Commands = claudeCommands(init)
			}
			if !addTurn(&page, &size, turn) {
				break pages
			}
			number--
			if size >= chatPageSize {
				break pages
			}
		}
		if unchanged > 0 {
			break
		}
		upper = next
	}
	if before == "" {
		page.Agent = s.connection(sid).Snapshot()
	}
	slices.Reverse(page.Turns)
	page.More = number > 0
	if err := s.pageUsage(ctx, sid, page.Turns); err != nil {
		return protocol.ChatTurns{}, err
	}
	return page, nil
}

// addTurn keeps the newest turn even when it fills the page by itself.
func addTurn(page *protocol.ChatTurns, size *int, turn protocol.ChatTurn) bool {
	turn = fitTurn(turn)
	n := turnSize(turn)
	if len(page.Turns) > 0 && *size+n > chatPageSize {
		return false
	}
	page.Turns = append(page.Turns, turn)
	*size += n
	return true
}

// Opening messages and follow-ups use the same draft and receipt format.
func (s *Server) readChatMessage(r history.ChatRecord) (*protocol.SentMessage, error) {
	sent, err := s.store.ChatMessage(r)
	if err != nil || sent == nil {
		return nil, err
	}
	m, err := s.sentMessage(r.SessionID, *sent, false)
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *Server) readChatTurn(ctx context.Context, session history.Session, r history.ChatRecord, number int, cached *history.ChatResult) (protocol.ChatTurn, error) {
	turn := protocol.ChatTurn{
		Number: number, Run: r.ID, Status: r.Status, Started: r.Started, Ended: r.Ended,
		Choices: r.Choices, Tool: r.Tool, ToolID: r.ToolID, ToolType: r.ToolType,
		Steps: []protocol.ChatStep{},
	}
	if r.Legacy {
		turn.Choices = history.RunChoices(r.Start, number == 1, session.Preparation)
		turn.Tool = history.RunTool(r.Start, number == 1, session.Preparation)
		if id := history.RunToolID(r.Start, number == 1, session.Preparation); id != nil {
			turn.ToolID = *id
		}
	}
	if turn.ToolType == "" && number == 1 && session.Preparation != nil {
		turn.ToolType = session.Preparation.ToolType
	}
	var err error
	turn.Message, err = s.readChatMessage(r)
	if err != nil {
		return turn, err
	}
	if err = s.readResult(ctx, r.RunRecord, cached, &turn); err != nil {
		return turn, err
	}
	// User steps cache only the revision. Reuse the original draft and
	// attachment metadata, even when the native input contained inline images.
	for i := range turn.Steps {
		step := &turn.Steps[i]
		if step.Kind != protocol.ChatText || step.Name != "User" {
			continue
		}
		revision, err := strconv.ParseInt(step.Input, 10, 64)
		if err != nil {
			return turn, err
		}
		step.Message, err = s.readChatMessage(history.ChatRecord{RunRecord: r.RunRecord, MessageSeq: revision})
		if err != nil {
			return turn, err
		}
		step.Input = ""
	}
	if !r.Status.Ended() {
		turn.Problem = ""
	}
	if turn.DurationMS == 0 && turn.Result {
		started, err1 := time.Parse(time.RFC3339Nano, r.Started)
		ended, err2 := time.Parse(time.RFC3339Nano, r.Ended)
		if err1 == nil && err2 == nil {
			turn.DurationMS = ended.Sub(started).Milliseconds()
		}
	}
	return turn, nil
}

// fitTurn cuts the reply and the denials of a turn, and leaves out its earliest steps
// until the turn fits in chatTurnSize. A turn keeps its first chatDenials denials, and a
// last entry counts the others. The other fields have their own limits, so the steps
// are the only part that can be too large then.
func fitTurn(turn protocol.ChatTurn) protocol.ChatTurn {
	turn.Reply = cut(turn.Reply, chatReply)
	// Intermediate Claude results keep the same text budget as the final reply.
	for i := range turn.Steps {
		if step := &turn.Steps[i]; step.Kind == protocol.ChatText && step.Name == "" {
			step.Text = cut(step.Text, chatReply)
		}
	}
	if len(turn.Denials) > 0 {
		denials := make([]string, 0, min(len(turn.Denials), chatDenials)+1)
		for _, denial := range turn.Denials[:min(len(turn.Denials), chatDenials)] {
			denials = append(denials, cut(denial, chatInputText))
		}
		if more := len(turn.Denials) - chatDenials; more > 0 {
			denials = append(denials, fmt.Sprintf("%d more", more))
		}
		turn.Denials = denials
	}
	// Drop the steps by their own size first, then check the whole turn.
	for size := turnSize(turn); size > chatTurnSize && len(turn.Steps) > 0; {
		size -= jsonSize(turn.Steps[0]) + 1
		turn.Steps = turn.Steps[1:]
		turn.Omitted++
	}
	for turnSize(turn) > chatTurnSize && len(turn.Steps) > 0 {
		turn.Steps = turn.Steps[1:]
		turn.Omitted++
	}
	return turn
}

func jsonSize(value any) int {
	data, err := json.Marshal(value)
	if err != nil {
		return 0
	}
	return len(data)
}

// chatResume returns the tool of the latest chat turns and the native session ID that
// the next turn with that tool resumes. Only the turns of that tool since the last turn
// of another tool count. Both are empty when the latest run is not a chat turn, when
// that tool is off or has no chat now, or when there is no way to continue.
// A live ACP connection needs no native ID.
func (s *Server) chatResume(session history.Session) (string, protocol.NativeSessionID, error) {
	if session.Run == nil || !isChat(session) {
		return "", "", nil
	}
	// A reused turn has no second initialize exchange. Use the open
	// connection before looking for the earlier handshake in history.
	if c := s.connection(session.ID); c != nil {
		if a := c.Snapshot(); a != nil && a.Run == session.Run.ID && s.chatReady(a.Tool) {
			id := c.ResumeID()
			if !plugin.ValidNativeID(string(id)) {
				id = ""
			}
			return a.Tool, id, nil
		}
	}
	var tool string
	for upper := int64(math.MaxInt64); ; {
		next, id, candidate, native, fresh, err := s.store.ChatResume(session.ID, upper)
		if err != nil || id == "" {
			return "", "", err
		}
		if tool == "" {
			if id != session.Run.ID || !s.chatReady(candidate) {
				return "", "", nil
			}
			tool = candidate
		} else if candidate != tool {
			return "", "", nil
		}
		if !fresh {
			run, err := s.store.RunRecord(session.ID, id)
			if err != nil {
				return "", "", err
			}
			var turn protocol.ChatTurn
			if err = s.readResult(context.Background(), run, nil, &turn); err != nil {
				return "", "", err
			}
			native = turn.Native
		}
		if plugin.ValidNativeID(string(native)) {
			return tool, native, nil
		}
		upper = next
	}
}

// chatReady tells if the tool with the ID id is on and has chat.
func (s *Server) chatReady(id string) bool {
	settings, err := s.store.ToolSettings()
	if err != nil {
		return false
	}
	reg, err := settings.Registry()
	if err != nil {
		return false
	}
	for _, tool := range settings.Tools {
		if tool.ID == id {
			return hasChat(reg, tool)
		}
	}
	return false
}

// readResult uses a complete parse or replays the recording. A failed cache
// write leaves the result readable and a later read can retry it.
func (s *Server) readResult(ctx context.Context, run history.RunRecord, cached *history.ChatResult, turn *protocol.ChatTurn) error {
	if cached != nil {
		turn.Native, turn.Steps, turn.Denials = cached.Native, cached.Steps, cached.Denials
		turn.Reply, turn.Result, turn.ReplyError = cached.Reply, cached.Result, cached.ReplyError
		turn.Problem, turn.DurationMS = cached.Problem, cached.DurationMS
		return nil
	}
	if !run.Status.Ended() && run.PipeChat() {
		if r := s.running(run.SessionID); r != nil && r.chat {
			return r.liveChat(ctx, s.store, run, turn)
		}
	}
	links := map[int]int{}
	if err := s.parseTurn(ctx, run.SessionID, run, run.Last, turn, links); err != nil {
		return err
	}
	if run.Status.Ended() {
		if err := s.saveResult(run, turn, links); err != nil {
			log.Printf("chat turn %s: cannot save the parsed result: %v", run.ID, err)
		}
	}
	return nil
}

func (s *Server) saveResult(run history.RunRecord, t *protocol.ChatTurn, links map[int]int) error {
	result := history.ChatResult{
		Native: t.Native, Steps: t.Steps, Denials: t.Denials, DenialSteps: links,
		Reply: t.Reply, Result: t.Result, ReplyError: t.ReplyError,
		Problem: t.Problem, DurationMS: t.DurationMS,
	}
	return s.store.SaveChatResult(run, result, chatRows(t, run.Last))
}

func (s *Server) rebuildChat(ctx context.Context, run history.RunRecord) error {
	var turn protocol.ChatTurn
	links := map[int]int{}
	if err := s.parseTurn(ctx, run.SessionID, run, run.Last, &turn, links); err != nil {
		return err
	}
	return s.saveResult(run, &turn, links)
}

// parseTurn derives the steps and the reply of a turn from the events of its run through
// the event sequence through. A turn that ended without a result also shows the detail
// of its run, such as the error of an ACP turn. A stop has no detail to show. A turn of
// bbflow 0.0.39 or 0.0.40 ran in a PTY, and its recorded output has the stream of the
// CLI.
func (s *Server) parseTurn(ctx context.Context, sid history.SessionID, run history.RunRecord, through int64, turn *protocol.ChatTurn, links map[int]int) error {
	if !run.PipeChat() {
		output, times, err := s.runOutput(ctx, sid, run.ID, through)
		if err == nil {
			maps.Copy(links, parseTerminalTurn(output, times, startupCommand(run.Start), turn))
		}
		return err
	}
	p := newChatParser(turn, "")
	reader := chatReplay{run: run.ID, parser: p}
	if err := reader.read(ctx, s.store, sid, through); err != nil {
		return err
	}
	for i, kind := range chatStreams {
		if len(reader.lines[i]) > 0 {
			p.line(kind, reader.lines[i])
		}
	}
	p.finish()
	maps.Copy(links, p.links)
	if !turn.Result && run.Detail != "" && run.Status != history.RunStopped {
		turn.Problem = cut(strings.TrimSpace(turn.Problem+"\n"+run.Detail), chatProblem)
	}
	return nil
}

// chatReplay keeps incomplete lines separate for each pipe. A live read leaves
// them open. The final replay consumes any line without a trailing newline.
type chatReplay struct {
	run      history.RunID
	parser   *chatParser
	after    int64
	lines    [3][]byte
	followUp int // One-based position of the attempt awaiting a receipt.
}

func (r *chatReplay) read(ctx context.Context, store *history.Store, sid history.SessionID, through int64) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		events, err := store.ChatPage(sid, r.run, r.after, through)
		if err != nil {
			return err
		}
		if len(events) == 0 {
			break
		}
		for _, event := range events {
			r.after = event.Seq
			if event.Kind == history.EventDraft {
				var draft protocol.Draft
				if err := json.Unmarshal(event.Data, &draft); err != nil {
					return err
				}
				if draft.Pending {
					t := r.parser.turn
					t.Steps = append(t.Steps, protocol.ChatStep{Kind: protocol.ChatText, Name: "User", Input: strconv.FormatInt(event.Seq, 10)})
					r.followUp = len(t.Steps)
				} else if r.followUp != 0 {
					// Only a definite rejection restores content in a run-linked
					// receipt. No receipt means delivery is still uncertain.
					if draft.Text != "" || len(draft.Attachments) != 0 {
						r.parser.rejected = append(r.parser.rejected, r.followUp-1)
					}
					r.followUp = 0
				}
				continue
			}
			stream := chatStream(event.Kind)
			if stream < 0 {
				continue
			}
			r.lines[stream] = append(r.lines[stream], event.Data...)
			if bytes.HasSuffix(event.Data, []byte("\n")) {
				r.parser.at = event.Created
				r.parser.line(event.Kind, bytes.TrimRight(r.lines[stream], "\r\n"))
				r.lines[stream] = nil
			}
		}
	}
	return nil
}

// liveChat shares one parser across views. Finish a copy so the next event can
// still update a tool step or extend the open ACP chunk.
func (r *runningSession) liveChat(ctx context.Context, store *history.Store, run history.RunRecord, t *protocol.ChatTurn) error {
	r.chatMu.Lock()
	defer r.chatMu.Unlock()
	if r.replay == nil || r.replay.run != run.ID {
		r.replay = &chatReplay{run: run.ID, parser: newChatParser(&protocol.ChatTurn{Steps: []protocol.ChatStep{}}, "")}
	}
	// A concurrent view may have advanced the shared parser past this read.
	// Replay the older prefix separately so its reply agrees with Through.
	reader := r.replay
	if reader.after > run.Last {
		reader = &chatReplay{run: run.ID, parser: newChatParser(&protocol.ChatTurn{Steps: []protocol.ChatStep{}}, "")}
	}
	if err := reader.read(ctx, store, run.SessionID, run.Last); err != nil {
		return err
	}
	p := reader.parser
	t.Native, t.Steps, t.Denials = p.turn.Native, slices.Clone(p.turn.Steps), slices.Clone(p.turn.Denials)
	t.Reply, t.Result, t.ReplyError, t.DurationMS = p.turn.Reply, p.turn.Result, p.turn.ReplyError, p.turn.DurationMS
	if p.codex != nil && !t.Result {
		p.codex.activity(t)
	}
	if a := &p.acp; a.open && a.chunk >= 0 {
		t.Steps[a.chunk].Text = cut(strings.TrimSpace(a.text.String()), chatStepText)
	}
	snapshot := chatParser{print: p.print, codex: p.codex, acp: acpState{context: p.acp.context, usage: p.acp.usage}, turn: t, denied: p.denied, rejected: p.rejected, unknown: p.unknown, links: map[int]int{}}
	snapshot.finish()
	return nil
}

// chatStreams are the kinds of the events of a turn without a PTY.
var chatStreams = [...]history.EventKind{history.EventStdin, history.EventStdout, history.EventStderr}

// chatStream numbers the stdin, stdout, and stderr events. It is negative for another
// kind.
func chatStream(kind history.EventKind) int {
	return slices.Index(chatStreams[:], kind)
}

// outputTime is the time when the server recorded the output bytes of a run before end.
type outputTime struct {
	end     int
	created string
}

// runOutput returns the recorded output bytes of a run in a PTY through the event
// sequence through, and the time of each output event.
func (s *Server) runOutput(ctx context.Context, sid history.SessionID, run history.RunID, through int64) ([]byte, []outputTime, error) {
	var output bytes.Buffer
	var times []outputTime
	var after int64
	for {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		events, err := s.store.TerminalPage(sid, run, after, through)
		if err != nil {
			return nil, nil, err
		}
		if len(events) == 0 {
			return output.Bytes(), times, nil
		}
		for _, event := range events {
			after = event.Seq
			if event.Kind == history.EventOutput {
				output.Write(event.Data)
				times = append(times, outputTime{end: output.Len(), created: event.Created})
			}
		}
	}
}

// terminalEscape matches the escape sequences that a shell prints around the output of a
// command. The JSON of the stream escapes each control character, so a JSON line has no
// such sequence of its own.
var terminalEscape = regexp.MustCompile(`\x1b(\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[()][0-9A-Za-z]|[@-_])|\r`)

// streamEvent is one line of the output of a chat turn. Claude prints the events of
// claude -p --output-format stream-json --verbose, earlier Codex turns the events of codex exec --json,
// and pi the events of pi -p --mode json. The turns of Antigravity before its ACP chat
// recorded the events of agy --output-format stream-json, which have an event field in
// place of type. The type of the event tells the format. An ACP turn records JSON-RPC
// messages. See acpReceived.
type streamEvent struct {
	Type           string          `json:"type"`
	Inputs         []string        `json:"user_message_uuids"`
	Subtype        string          `json:"subtype"`
	Event          json.RawMessage `json:"event"`
	ID             string          `json:"id"`
	SessionID      string          `json:"session_id"`
	ThreadID       string          `json:"thread_id"`
	ConversationID string          `json:"conversation_id"`
	Message        json.RawMessage `json:"message"`
	Item           json.RawMessage `json:"item"`
	StepUpdate     *agyStep        `json:"step_update"`
	Error          *struct {
		Message string `json:"message"`
	} `json:"error"`
	Result            json.RawMessage `json:"result"`
	IsError           bool            `json:"is_error"`
	DurationMS        int64           `json:"duration_ms"`
	PermissionDenials []struct {
		ToolUseID string          `json:"tool_use_id"`
		ToolName  string          `json:"tool_name"`
		ToolInput json.RawMessage `json:"tool_input"`
	} `json:"permission_denials"`
	Usage                 json.RawMessage `json:"usage"`
	TotalCost             float64         `json:"total_cost_usd"`
	ToolResult            json.RawMessage `json:"tool_use_result"`
	PartialResult         json.RawMessage `json:"partialResult"`
	AssistantMessageEvent struct {
		Type  string
		Delta json.RawMessage
	} `json:"assistantMessageEvent"`
	ToolCallID  string `json:"toolCallId"`
	ToolIsError bool   `json:"isError"`
	Aborted     bool   `json:"aborted"`
	ToolUseID   string `json:"tool_use_id"`
}

// streamBlock is a content block of a message of Claude or of pi.
type streamBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	Arguments json.RawMessage `json:"arguments"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

// codexItem is the item of an item.started or an item.completed event of Codex.
type codexItem struct {
	ID                string `json:"id"`
	Type              string `json:"type"`
	Text              string `json:"text"`
	Command           string `json:"command"`
	Changes           []struct{ Path, Kind string }
	Items             []planEntry
	Plan              []planEntry
	Server, Tool      string
	Arguments, Result json.RawMessage
	Output            string `json:"aggregated_output"`
	ExitCode          *int   `json:"exit_code"`
	Status            string `json:"status"`
	Error             *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// agyStep is the step of a step_update event of Antigravity. An agent response sends
// its text in parts.
type agyStep struct {
	Index    int    `json:"step_index"`
	State    string `json:"state"`
	Type     string `json:"step_type"`
	ToolName string `json:"tool_name"`
	Text     string `json:"text_delta"`
	ToolInfo struct {
		Parameters json.RawMessage `json:"parameters"`
		Output     string          `json:"output"`
		Error      *struct {
			Message string `json:"message"`
		} `json:"error"`
	} `json:"tool_info"`
}

// agyResult is the result of the result event of Antigravity. Its duration counts the
// whole conversation, so a turn takes the duration of its run.
type agyResult struct {
	Status        string `json:"status"`
	Response      string `json:"response"`
	DeniedActions []struct {
		DisplayName string `json:"display_name"`
	} `json:"denied_actions"`
}

// codexRejected marks the error line that Codex prints when codex exec rejects an
// approval request.
const codexRejected = `Rejected(\"approval request failed\")`

// chatParser holds the state of the parse of a turn. tools maps the ID of a tool call, an item,
// or a step to its step in turn. reply is the latest text of the agent, the reply of a
// format whose result does not repeat it. at is the time when the server recorded the
// end of the current line. unknown counts the denials without an open tool step.
// Increase history.ChatParserVersion when parsing or limits change the saved result.
type chatParser struct {
	turn      *protocol.ChatTurn
	tools     map[string]int
	texts     map[string]string
	reply     string
	denied    []int
	rejected  []int
	links     map[int]int
	unknown   int
	other     []string
	echo      string
	at        string
	codex     *codexState
	acp       acpState
	print     printState
	planIndex int
	claude    agent.ClaudeTurn
}

// unknownDenial is a denial whose command the parser cannot tell. Codex prints its
// rejection on the standard error, and the order of that line and the events of the
// standard output is not fixed.
const unknownDenial = "Codex did not identify the blocked action"

// echoMark returns the end of a startup command without its spaces. The shell echoes the
// command when it reads it. Where the echo wraps at the end of a row, the line editor of
// the shell adds a space, and zsh also repeats a character. Thus hasEcho compares the
// mark as a subsequence.
func echoMark(command string) string {
	const size = 32
	mark := strings.Join(strings.Fields(command), "")
	if len(mark) > size {
		mark = mark[len(mark)-size:]
	}
	return mark
}

// hasEcho tells if line has the bytes of mark in their order, with any bytes between
// them.
func hasEcho(line, mark string) bool {
	i := 0
	for j := 0; j < len(line) && i < len(mark); j++ {
		if line[j] == mark[i] {
			i++
		}
	}
	return mark != "" && i == len(mark)
}

// newChatParser returns a parser of the lines of a turn. command is the startup command
// of a turn of bbflow 0.0.39 or 0.0.40, which ran in a PTY, or empty.
func newChatParser(turn *protocol.ChatTurn, command string) *chatParser {
	return &chatParser{turn: turn, links: map[int]int{}, tools: map[string]int{}, texts: map[string]string{}, echo: echoMark(command), acp: acpState{chunk: -1}}
}

// parseTerminalTurn derives the steps and the reply of a turn of bbflow 0.0.39 or 0.0.40
// from its recorded output in a PTY, after the echo of command, the startup command of
// the turn. times are the times of the output events, and give the times of the tool
// steps.
func parseTerminalTurn(output []byte, times []outputTime, command string, turn *protocol.ChatTurn) map[int]int {
	p := newChatParser(turn, command)
	start, k := 0, 0
	for _, raw := range bytes.Split(output, []byte("\n")) {
		// A line ends with its line feed, in the event that holds that byte.
		end := start + len(raw)
		start = end + 1
		for k < len(times)-1 && times[k].end <= end {
			k++
		}
		if k < len(times) {
			p.at = times[k].created
		}
		p.output(terminalEscape.ReplaceAll(raw, nil))
	}
	p.finish()
	return p.links
}

// line handles a line of a stdin, a stdout, or a stderr event. The line of a stderr
// event is never an event of the CLI.
func (p *chatParser) line(kind history.EventKind, line []byte) {
	if kind != history.EventStderr && p.codexRPC(kind, line) {
		return
	}
	switch kind {
	case history.EventStdin:
		if id := agent.ClaudeInput(line); id != "" {
			p.claude.LastInput = id
			return
		}
		p.acpSent(line)
	case history.EventStdout:
		p.output(line)
	default:
		p.text(strings.TrimSpace(string(line)))
	}
}

// output handles a line that the CLI wrote. A line that is not an event counts as a
// problem line.
func (p *chatParser) output(line []byte) {
	start := bytes.IndexByte(line, '{')
	if start >= 0 && p.acpReceived(line[start:]) {
		return
	}
	var event streamEvent
	if start < 0 || json.Unmarshal(line[start:], &event) != nil || (event.Type == "" && len(event.Event) == 0) {
		p.text(strings.TrimSpace(string(line)))
		return
	}
	turn := p.turn
	turn.Native = nativeID(event.SessionID, turn.Native)
	// Older recordings have no idle events. A new init can start a task
	// reply without another user message. A late write alone proves nothing.
	if turn.Result && (event.Type == "system" && event.Subtype == "init" ||
		p.claude.LastInput != "" && (event.Type == "stream_event" || event.Type == "assistant" || event.Type == "result")) {
		p.claudeProgress(turn.Reply)
		turn.Result, turn.Reply, turn.ReplyError = false, "", false
	}
	if event.Type == "stream_event" {
		var chunk struct {
			Type  string
			Delta struct{ Type, Text string }
		}
		if json.Unmarshal(event.Event, &chunk) == nil && chunk.Type == "content_block_delta" && chunk.Delta.Type == "text_delta" {
			p.print.delta(chunk.Delta.Text)
		}
		return
	}
	if len(event.Event) > 0 && event.Event[0] == '"' {
		var name string
		json.Unmarshal(event.Event, &name)
		p.agy(name, event)
		return
	}
	switch event.Type {
	case "assistant", "user":
		if event.Type == "assistant" {
			p.print.partial = nil
		}
		p.claudeMessage(event)
	case "system", "command_lifecycle":
		if p.claude.Status(event.Type, event.Subtype, line[start:]) {
			turn.Result, turn.Reply = true, p.reply
		}
		// Claude Code reports the duration of a Bash call. A call can wait for an earlier
		// call of the same message, so the time between its lines can be longer.
		if i, ok := p.tools[event.ToolUseID]; ok && event.Subtype == "task_notification" && event.DurationMS > 0 {
			turn.Steps[i].DurationMS = event.DurationMS
		}
	case "result":
		p.print.usage.result(event.Usage, true, event.TotalCost)
		var text string
		json.Unmarshal(event.Result, &text)
		turn.DurationMS += event.DurationMS
		if p.claude.ResultPending(event.Inputs, event.IsError) {
			p.claudeProgress(text)
		} else {
			turn.Result, turn.Reply, turn.ReplyError = true, text, event.IsError
		}
		for _, denial := range event.PermissionDenials {
			if i, ok := p.tools[denial.ToolUseID]; ok && denial.ToolUseID != "" {
				p.links[len(turn.Denials)] = i
			}
			turn.Denials = append(turn.Denials, denial.ToolName+": "+toolInput(denial.ToolInput))
		}
	case "thread.started":
		turn.Native = nativeID(event.ThreadID, turn.Native)
	case "item.started", "item.updated", "item.completed":
		p.codexStep(event)
	case "turn.completed":
		p.print.usage.result(event.Usage, false, 0)
		turn.Result, turn.Reply = true, p.reply
	case "turn.failed":
		turn.Result, turn.ReplyError = true, true
		if event.Error != nil {
			turn.Reply = event.Error.Message
		}
	case "error":
		var message string
		if json.Unmarshal(event.Message, &message) == nil && message != "" {
			p.other = append(p.other, message)
		}
	case "session":
		turn.Native = nativeID(event.ID, turn.Native)
	case "message_update":
		if event.AssistantMessageEvent.Type == "text_delta" {
			var delta string
			if json.Unmarshal(event.AssistantMessageEvent.Delta, &delta) == nil {
				p.print.delta(delta)
			}
		}
	case "tool_execution_update":
		if i, ok := p.tools[event.ToolCallID]; ok && !turn.Steps[i].Done {
			var update struct{ Content json.RawMessage }
			if json.Unmarshal(event.PartialResult, &update) == nil {
				turn.Steps[i].Output = cut(resultText(update.Content), chatStepOutput)
			}
		}
	case "message_end":
		p.piMessage(event)
	case "tool_execution_start":
		if i, ok := p.tools[event.ToolCallID]; ok && !turn.Steps[i].Done {
			turn.Steps[i].Started = p.at
		}
	case "tool_execution_end":
		if i, ok := p.tools[event.ToolCallID]; ok {
			var result struct {
				Content json.RawMessage `json:"content"`
			}
			json.Unmarshal(event.Result, &result)
			turn.Steps[i].Done, turn.Steps[i].Error = true, event.ToolIsError
			turn.Steps[i].Output = printResult(&turn.Steps[i], resultText(result.Content), event.Result)
			p.end(i)
		}
	case "agent_end":
		if !turn.ReplyError {
			turn.Reply = p.reply
		}
		turn.Result = true
	}
}

// finish completes the turn after its last line.
func (p *chatParser) finish() {
	turn := p.turn
	p.endChunk()
	for _, i := range p.denied {
		p.links[len(turn.Denials)] = i
		turn.Denials = append(turn.Denials, turn.Steps[i].Name+": "+turn.Steps[i].Input)
	}
	for range p.unknown {
		turn.Denials = append(turn.Denials, unknownDenial)
	}
	// A rejected follow-up belongs in the editor, not below the reply.
	// Keep step indices stable while parsing, then adjust the surviving links.
	for _, i := range slices.Backward(p.rejected) {
		turn.Steps = slices.Delete(turn.Steps, i, i+1)
		if p.print.partialAt > i+1 {
			p.print.partialAt--
		}
		for denial, step := range p.links {
			if step > i {
				p.links[denial]--
			}
		}
	}
	// Codex reports completion without a reply body. Its last message
	// cannot answer a follow-up that came after it.
	if p.codex != nil && turn.Result && !turn.ReplyError {
		for _, step := range slices.Backward(turn.Steps) {
			if step.Kind != protocol.ChatText {
				continue
			}
			if step.Name == "User" {
				turn.Reply = ""
				break
			}
			if step.Name == "" {
				break
			}
		}
	}
	// The result repeats the last text of the turn.
	if n := len(turn.Steps); turn.Result && n > 0 {
		last := turn.Steps[n-1]
		text := strings.TrimSpace(turn.Reply)
		if last.Kind == protocol.ChatText && last.Name == "" && (last.Text == turn.Reply || last.Text == cut(text, chatStepText)) {
			turn.Steps = turn.Steps[:n-1]
		}
	}
	p.print.finish(turn)
	if summary := strings.Trim(strings.Join([]string{p.acp.usage, p.acp.context}, " · "), " ·"); summary != "" {
		turn.Steps = append(turn.Steps, protocol.ChatStep{Kind: protocol.ChatText, Name: "Usage", Text: summary})
	}
	if !turn.Result && len(p.other) > 0 {
		turn.Problem = cut(strings.Join(p.other, "\n"), chatProblem)
	}
}

// text handles a line that is not an event.
func (p *chatParser) text(text string) {
	switch {
	case strings.Contains(text, codexRejected), strings.Contains(text, "codex_core::tools::router: error=approval request failed"):
		open := -1
		for i, step := range slices.Backward(p.turn.Steps) {
			if step.Kind == protocol.ChatTool && !step.Done {
				if open >= 0 {
					open = -1
					break
				}
				open = i
			}
		}
		if open >= 0 {
			p.denied = append(p.denied, open)
		} else {
			p.unknown++
		}
	case hasEcho(text, p.echo):
		p.other = nil
	case text == "exit" || text == "logout":
	case text != "":
		p.other = append(p.other, text)
	}
}

// step adds the step of id, or replaces it when it exists. A tool step that starts before
// it is done gets the times of both lines. A tool step that is done in its first line has
// no times.
func (p *chatParser) step(id string, step protocol.ChatStep) {
	if i, ok := p.tools[id]; ok {
		step.Started, step.Ended = p.turn.Steps[i].Started, p.turn.Steps[i].Ended
		p.turn.Steps[i] = step
		if step.Done {
			p.end(i)
		}
		return
	}
	if step.Kind == protocol.ChatTool && !step.Done {
		step.Started = p.at
	}
	p.tools[id] = len(p.turn.Steps)
	p.turn.Steps = append(p.turn.Steps, step)
}

// end gives the step at i the time of the current line as its end.
func (p *chatParser) end(i int) {
	if step := &p.turn.Steps[i]; step.Started != "" && step.Ended == "" {
		step.Ended = p.at
	}
}

// A result may be the last answer before Stop. Keep its full text for
// history and handoff, including when an assistant step already shows it.
func (p *chatParser) claudeProgress(result string) {
	text := strings.TrimSpace(result)
	previous := p.reply
	p.reply = result
	if text == "" {
		return
	}
	if text == previous {
		for i, step := range slices.Backward(p.turn.Steps) {
			if step.Kind == protocol.ChatText && step.Name == "" {
				p.turn.Steps[i].Text = result
				return
			}
		}
	}
	p.turn.Steps = append(p.turn.Steps, protocol.ChatStep{Kind: protocol.ChatText, Text: result})
}

// claudeMessage adds the steps of an assistant or a user message of Claude.
func (p *chatParser) claudeMessage(event streamEvent) {
	var message struct {
		Content []streamBlock `json:"content"`
	}
	if json.Unmarshal(event.Message, &message) != nil {
		return
	}
	for _, block := range message.Content {
		switch block.Type {
		case "thinking":
			p.thinking(block.Thinking)
		case "text":
			if event.Type == "assistant" {
				p.agentText(block.Text)
			}
		case "tool_use":
			p.printTool(block.ID, block.Name, block.Input)
		case "tool_result":
			if i, ok := p.tools[block.ToolUseID]; ok {
				p.turn.Steps[i].Done, p.turn.Steps[i].Error = true, block.IsError
				p.turn.Steps[i].Output = printResult(&p.turn.Steps[i], resultText(block.Content), event.ToolResult)
				p.end(i)
			}
		}
	}
}

// piMessage adds the steps of an assistant message of pi. A message that stopped with
// an error makes the error the reply.
func (p *chatParser) piMessage(event streamEvent) {
	var message struct {
		Role         string `json:"role"`
		Usage        json.RawMessage
		Content      []streamBlock `json:"content"`
		StopReason   string        `json:"stopReason"`
		ErrorMessage string        `json:"errorMessage"`
	}
	if json.Unmarshal(event.Message, &message) != nil || message.Role != "assistant" {
		return
	}
	p.print.partial = nil
	p.print.usage.pi(message.Usage)
	for _, block := range message.Content {
		switch block.Type {
		case "thinking":
			p.thinking(block.Thinking)
		case "text":
			p.agentText(block.Text)
		case "toolCall":
			// Pi can run the calls of a message one after the other, so a call starts at
			// its tool_execution_start line.
			_, known := p.tools[block.ID]
			p.printTool(block.ID, block.Name, block.Arguments)
			if !known {
				p.turn.Steps[p.tools[block.ID]].Started = ""
			}
		}
	}
	if message.StopReason == "error" || message.StopReason == "aborted" {
		p.turn.ReplyError, p.turn.Reply = true, message.ErrorMessage
		if p.turn.Reply == "" {
			p.turn.Reply = "The model stopped: " + message.StopReason + "."
		}
	}
}

// codexStep adds or updates the step of a Codex item.
func (p *chatParser) codexStep(event streamEvent) {
	var item codexItem
	if json.Unmarshal(event.Item, &item) != nil || item.Type == "" {
		return
	}
	done := event.Type == "item.completed"
	step := protocol.ChatStep{Kind: protocol.ChatTool, Name: item.Type, Done: done}
	switch item.Type {
	case "agent_message":
		if done {
			p.agentText(item.Text)
		}
		return
	case "reasoning":
		if done {
			p.thinking(item.Text)
		}
		return
	case "todo_list", "plan":
		p.plan(append(item.Items, item.Plan...))
		return
	case "file_change":
		var files []string
		for _, file := range item.Changes {
			action := map[string]string{"add": "Add", "update": "Update", "delete": "Delete"}[file.Kind]
			if action == "" {
				action = file.Kind
			}
			files = append(files, action+" "+file.Path)
		}
		step.Name = "File changes"
		step.Input = cut(strings.Join(files, ", "), chatInputText)
		step.Output = cut(strings.Join(files, "\n"), chatStepOutput)
		step.Error = item.Status == "failed"
	case "mcp_tool_call":
		step.Name = "MCP"
		step.Input = cut(item.Server+" · "+item.Tool, chatInputText)
		step.Text = prettyJSON(item.Arguments)
		step.Output = prettyJSON(item.Result)
		step.Error = item.Status == "failed"
	case "command_execution":
		step.Name, step.Input = "Shell", cut(strings.Join(strings.Fields(unwrapShell(item.Command)), " "), chatInputText)
		step.Output = cut(item.Output, chatStepOutput)
		step.Error = item.Status == "failed" || (item.ExitCode != nil && *item.ExitCode != 0)
	default:
		var fields map[string]json.RawMessage
		json.Unmarshal(event.Item, &fields)
		delete(fields, "id")
		delete(fields, "type")
		delete(fields, "status")
		rest, _ := json.Marshal(fields)
		step.Input = toolInput(rest)
		step.Error = item.Status == "failed"
	}
	if item.Error != nil {
		step.Error = true
		step.Output = cut(item.Error.Message, chatStepOutput)
	}
	p.step(item.ID, step)
}

// agy handles an event of Antigravity. A tool that failed for lack of permission is a
// denial.
func (p *chatParser) agy(name string, event streamEvent) {
	switch name {
	case "init":
		p.turn.Native = nativeID(event.ConversationID, p.turn.Native)
	case "step_update":
		step := event.StepUpdate
		if step == nil {
			return
		}
		id := fmt.Sprint(step.Index)
		switch step.Type {
		case "agent_response":
			if step.Text == "" && p.texts[id] == "" {
				return
			}
			p.texts[id] += step.Text
			p.reply = strings.TrimSpace(p.texts[id])
			p.step(id, protocol.ChatStep{Kind: protocol.ChatText, Text: cut(p.reply, chatStepText)})
		case "tool":
			tool := protocol.ChatStep{Kind: protocol.ChatTool, Name: step.ToolName, Input: toolInput(step.ToolInfo.Parameters), Done: step.State == "DONE" || step.State == "ERROR", Error: step.State == "ERROR"}
			tool.Output = cut(step.ToolInfo.Output, chatStepOutput)
			if step.ToolInfo.Error != nil {
				tool.Output = cut(step.ToolInfo.Error.Message, chatStepOutput)
			}
			p.step(id, tool)
			if step.ToolInfo.Error != nil && strings.Contains(step.ToolInfo.Error.Message, "denied permission") {
				p.denied = append(p.denied, p.tools[id])
			}
		}
	case "result":
		var result agyResult
		if json.Unmarshal(event.Result, &result) != nil {
			return
		}
		p.turn.Result, p.turn.Reply = true, strings.TrimSpace(result.Response)
		p.turn.ReplyError = result.Status != "SUCCESS"
		if len(p.denied) == 0 {
			for _, action := range result.DeniedActions {
				p.turn.Denials = append(p.turn.Denials, action.DisplayName)
			}
		}
	}
}

func (p *chatParser) thinking(text string) {
	if text = strings.TrimSpace(text); text != "" {
		p.turn.Steps = append(p.turn.Steps, protocol.ChatStep{Kind: protocol.ChatThinking, Text: cut(text, chatStepText)})
	}
}

// agentText adds a text of the agent as a step. The latest one is the reply of a format
// whose result does not repeat it.
func (p *chatParser) agentText(text string) {
	if text = strings.TrimSpace(text); text != "" {
		p.reply = text
		p.turn.Steps = append(p.turn.Steps, protocol.ChatStep{Kind: protocol.ChatText, Text: cut(text, chatStepText)})
	}
}

// unwrapShell gives the script of a command of the form SHELL -lc 'SCRIPT'.
func unwrapShell(command string) string {
	_, script, ok := strings.Cut(command, " -lc ")
	if !ok || len(script) < 2 {
		return command
	}
	if quote := script[0]; (quote == '\'' || quote == '"') && script[len(script)-1] == quote {
		return script[1 : len(script)-1]
	}
	return script
}

// nativeID returns id when it can be a native session ID, or else the earlier ID. The
// output of a turn is untrusted, and the next turn passes the ID to the shell.
func nativeID(id string, earlier protocol.NativeSessionID) protocol.NativeSessionID {
	if plugin.ValidNativeID(id) {
		return protocol.NativeSessionID(id)
	}
	return earlier
}

// toolInput gives the main argument of a tool call, such as a command or a path, or the
// compact JSON of its input.
func toolInput(input json.RawMessage) string {
	var fields map[string]any
	if json.Unmarshal(input, &fields) == nil {
		lower := make(map[string]any, len(fields))
		for key, value := range fields {
			lower[strings.ToLower(key)] = value
		}
		for _, key := range []string{"command", "commandline", "file_path", "path", "absolutepath", "targetfile", "pattern", "url", "query", "description", "prompt"} {
			if text, ok := lower[key].(string); ok && text != "" {
				return cut(strings.Join(strings.Fields(text), " "), chatInputText)
			}
		}
	}
	var compact bytes.Buffer
	if json.Compact(&compact, input) != nil {
		return ""
	}
	return cut(compact.String(), chatInputText)
}

// resultText gives the text of a tool result: a string, or a list of text blocks.
func resultText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		return ""
	}
	parts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if block.Type == "text" {
			parts = append(parts, block.Text)
		} else {
			parts = append(parts, fmt.Sprintf("[%s]", block.Type))
		}
	}
	return strings.Join(parts, "\n")
}

// cut shortens text to at most limit bytes, at a character boundary, and marks the cut.
func cut(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	end := limit
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + "…"
}

// chatRows returns the row log of an ended chat turn, so that search finds its text: the
// lines of its steps, its reply, its problem, and its denials, without empty lines. Each
// row has the last event of the turn.
func chatRows(turn *protocol.ChatTurn, seq int64) []history.LoggedRow {
	var parts []string
	for _, step := range turn.Steps {
		if step.Kind == protocol.ChatText && (step.Name == "Usage" || step.Name == "User") {
			continue
		}
		if step.Kind == protocol.ChatTool {
			parts = append(parts, step.Name+" "+step.Input, step.Output)
		} else {
			parts = append(parts, step.Text)
		}
	}
	parts = append(append(parts, turn.Reply, turn.Problem), turn.Denials...)
	var rows []history.LoggedRow
	for _, part := range parts {
		for line := range strings.Lines(part) {
			if line = strings.TrimRight(line, " \t\r\n"); line != "" {
				rows = append(rows, history.LoggedRow{TerminalRow: history.TerminalRow{Text: line}, Row: int64(len(rows)), Seq: seq})
			}
		}
	}
	return rows
}

// chatTranscript gives the steps and the reply of a chat turn as Markdown, for the handoff
// folder. The message of the turn is in messages.md. cut tells that the turn was live at
// the fork of the folder, so that its transcript ends at the fork.
func chatTranscript(turn protocol.ChatTurn, cut bool) string {
	var b strings.Builder
	b.WriteString("bbflow derived this text from its recorded output, and it cut long text.\n\n## Steps\n\n")
	hasSteps := false
	for _, step := range turn.Steps {
		if step.Kind == protocol.ChatText && (step.Name == "Usage" || step.Name == "User") {
			continue
		}
		hasSteps = true
		switch step.Kind {
		case protocol.ChatThinking:
			b.WriteString("- Thinking:\n\n" + indent(step.Text) + "\n")
		case protocol.ChatText:
			b.WriteString("- Text:\n\n" + indent(step.Text) + "\n")
		case protocol.ChatTool:
			fmt.Fprintf(&b, "- Tool %s: %s", step.Name, code(step.Input))
			if step.Error {
				b.WriteString(" (failed)")
			}
			b.WriteString("\n")
			if step.Output != "" {
				b.WriteString("\n" + indent(fenced(step.Output)) + "\n")
			}
		}
	}
	if !hasSteps {
		b.WriteString("None.\n")
	}
	b.WriteString("\n## Reply\n\n")
	switch {
	case turn.Result && turn.ReplyError:
		b.WriteString("The turn failed: " + turn.Reply + "\n")
	case turn.Result:
		b.WriteString(turn.Reply + "\n")
	case cut:
		b.WriteString("This transcript ends at the fork. The turn was live then, and it had no reply yet.\n")
	case turn.Problem != "":
		b.WriteString("The turn ended without a result. The CLI printed:\n\n" + fenced(turn.Problem) + "\n")
	default:
		b.WriteString("The turn ended without a result.\n")
	}
	if len(turn.Denials) > 0 {
		b.WriteString("\n## Denied actions\n\n")
		for _, denial := range turn.Denials {
			b.WriteString("- " + code(denial) + "\n")
		}
	}
	return b.String()
}

// indent indents each line of text for a list item.
func indent(text string) string {
	return "  " + strings.ReplaceAll(strings.TrimRight(text, "\n"), "\n", "\n  ")
}
