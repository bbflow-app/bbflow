package server

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	pb "bbflow/internal/gen/bbflow/v1"
	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/plugin/builtin"
	"bbflow/internal/protocol"
	agent "bbflow/internal/runtime"
)

// acpLine is one recorded line of an ACP turn: a stdin event for a message of bbflow, or
// a stdout event for a line of the CLI.
type acpLine struct {
	kind history.EventKind
	text string
}

// sent and received make the lines of a recording.
func sent(text string) acpLine     { return acpLine{history.EventStdin, text} }
func received(text string) acpLine { return acpLine{history.EventStdout, text} }

// A synthetic recording of an ACP turn, with the shapes of Antigravity 1.5.28. The
// session/load replay before the prompt is not a part of the turn. The client rejects the
// permission request.
var acpRecording = []acpLine{
	sent(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false},"protocolVersion":1}}`),
	received(`{"jsonrpc":"2.0","result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"sessionCapabilities":{"resume":{}}}},"id":1}`),
	sent(`{"jsonrpc":"2.0","id":2,"method":"session/load","params":{"cwd":"/w","mcpServers":[],"sessionId":"agy-1"}}`),
	received(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"An earlier reply."}}}}`),
	received(`{"jsonrpc":"2.0","result":{"configOptions":[]},"id":2}`),
	sent(`{"jsonrpc":"2.0","id":3,"method":"session/prompt","params":{"prompt":[{"text":"Clean up","type":"text"}],"sessionId":"agy-1"}}`),
	received(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-1","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"Look "}}}}`),
	received(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-1","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"first."}}}}`),
	received(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-1","update":{"sessionUpdate":"tool_call","toolCallId":"c1","name":"run_command","status":"in_progress","kind":"execute","title":"rm x","rawInput":{"CommandLine":"rm x","WaitMsBeforeAsync":5000}}}}`),
	received(`{"jsonrpc":"2.0","method":"session/request_permission","params":{"sessionId":"agy-1","toolCall":{"sessionUpdate":"tool_call","toolCallId":"c1","name":"run_command","status":"pending","kind":"execute","title":"rm x","rawInput":{"CommandLine":"rm x"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]},"id":"1"}`),
	sent(`{"jsonrpc":"2.0","id":"1","result":{"outcome":{"optionId":"deny","outcome":"selected"}}}`),
	received(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"failed","rawOutput":"user denied permission","content":[{"type":"content","content":{"type":"text","text":"user denied permission to run command: rm x"}}]}}}`),
	received(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-1","update":{"sessionUpdate":"tool_call","toolCallId":"c2","name":"write_file","status":"in_progress","kind":"edit","title":"File notes.txt","rawInput":{"Content":"hi","Path":"/w/notes.txt"}}}}`),
	received(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"c2","status":"completed","rawOutput":{},"content":[{"type":"diff","path":"/w/notes.txt","newText":"hi"}]}}}`),
	received(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-1","update":{"sessionUpdate":"usage_update","used":10029,"size":1048576}}}`),
	received(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"I could not "},"messageId":"step-7"}}}`),
	received(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"remove x."},"messageId":"step-7"}}}`),
	received(`{"jsonrpc":"2.0","result":{"stopReason":"end_turn","usage":{"totalTokens":9444}},"id":3}`),
}

// parseLines parses the lines of a turn.
func parseLines(lines []acpLine) protocol.ChatTurn {
	var turn protocol.ChatTurn
	p := newChatParser(&turn, "")
	for _, line := range lines {
		p.line(line.kind, []byte(line.text))
	}
	p.finish()
	return turn
}

// upTo returns the lines of the recording before the first line that contains text.
func upTo(text string) []acpLine {
	end := slices.IndexFunc(acpRecording, func(line acpLine) bool { return strings.Contains(line.text, text) })
	return slices.Clone(acpRecording[:end])
}

func TestParseACPTurn(t *testing.T) {
	turn := parseLines(acpRecording)
	if turn.Native != "agy-1" || !turn.Result || turn.ReplyError || turn.Reply != "I could not remove x." || turn.Problem != "" {
		t.Fatalf("turn = %+v", turn)
	}
	// The reply repeats the last text, so the steps end with the tools.
	if len(turn.Steps) != 4 {
		t.Fatalf("steps = %+v", turn.Steps)
	}
	if s := turn.Steps[0]; s.Kind != protocol.ChatThinking || s.Text != "Look first." {
		t.Fatalf("thinking = %+v", s)
	}
	if s := turn.Steps[1]; s.Name != "run_command" || s.Input != "rm x" || !s.Done || !s.Error || !strings.Contains(s.Output, "denied permission") {
		t.Fatalf("rm = %+v", s)
	}
	if s := turn.Steps[2]; s.Name != "write_file" || s.Input != "/w/notes.txt" || !s.Done || s.Error || s.Output != "[diff /w/notes.txt] line 1\n+ hi" {
		t.Fatalf("write = %+v", s)
	}
	if step := turn.Steps[3]; step.Name != "Usage" || step.Text != "9444 tokens · 10029 of 1048576 context tokens" {
		t.Fatalf("usage: %+v", step)
	}
	if len(turn.Denials) != 1 || turn.Denials[0] != "run_command: rm x" {
		t.Fatalf("denials = %v", turn.Denials)
	}
	// A live turn shows the steps so far.
	running := parseLines(upTo(`"text":"remove x."`))
	if running.Result || len(running.Steps) != 5 || running.Steps[3].Text != "I could not" || running.Steps[1].Done != true {
		t.Fatalf("live turn = %+v", running)
	}
	// A line of the standard error is a problem line, also when it is a JSON-RPC message.
	failed := parseLines([]acpLine{{history.EventStderr, `{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":3}`}})
	if failed.Result || failed.Problem == "" {
		t.Fatalf("a turn with a JSON line on the standard error: %+v", failed)
	}
}

// A failed prompt and a stop for another reason than the end of the turn are failed
// replies. An agent that cannot resume gives no native session ID.
func TestParseACPTurnEnds(t *testing.T) {
	prefix := upTo(`"sessionUpdate":"agent_thought_chunk"`)
	for end, want := range map[string]string{
		`{"jsonrpc":"2.0","error":{"code":-32603,"message":"quota exceeded"},"id":3}`: "quota exceeded",
		`{"jsonrpc":"2.0","result":{"stopReason":"refusal"},"id":3}`:                  "The agent declined the request.",
	} {
		turn := parseLines(append(slices.Clone(prefix), received(end)))
		if !turn.Result || !turn.ReplyError || turn.Reply != want {
			t.Fatalf("%s: %+v", end, turn)
		}
	}
	noResume := slices.Clone(acpRecording)
	noResume[1].text = strings.Replace(noResume[1].text, `"loadSession":true,"sessionCapabilities":{"resume":{}}`, `"loadSession":false`, 1)
	if turn := parseLines(noResume); turn.Native != "" || !turn.Result {
		t.Fatalf("a turn of an agent that cannot resume: %+v", turn)
	}
}

// acpAgent is a stand-in ACP agent in sh. It appends each request to the file requests.
// It offers resume, additional directories, and a model option, and it answers each
// prompt with the text "Agy reply".
func acpAgent(requests string) string {
	return `options='"configOptions":[{"id":"model","category":"model","type":"select","currentValue":"gemini-4-carbon","options":[{"value":"gemini-4-carbon"},{"value":"gemini-4-neon"}]}]'
while IFS= read -r line; do
printf '%s\n' "$line" >> ` + requests + `
id=$(printf '%s\n' "$line" | sed -n 's/^{"jsonrpc":"2.0","id":\([0-9]*\),.*/\1/p')
case $line in
*'"method":"initialize"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"resume":{},"additionalDirectories":{}}}}}';;
*'"method":"session/new"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{"sessionId":"a-1",'"$options"'}}';;
*'"method":"session/resume"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{'"$options"'}}';;
*'"method":"session/set_config_option"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{'"$options"'}}';;
*'"method":"session/prompt"'*) echo '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"a-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Agy reply"}}}}'
echo '{"jsonrpc":"2.0","id":'$id',"result":{"stopReason":"end_turn"}}';;
esac
done
`
}

// An ACP chat runs through the server with a stand-in agent. The first turn of agy after
// another tool starts a new ACP session with the handoff folder, and the next turn
// resumes it.
func TestACPChatTurnsThroughTheServer(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	s, _ := composerServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	s.ctx = ctx
	t.Cleanup(func() { cancel(); s.jobs.Wait() })
	project, err := s.addProject("ACP project", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	claude, _ := standInChatTool(t, s, builtin.ClaudeID,
		"echo '{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":\"c-'$id'\"}'\n"+
			"echo '{\"type\":\"result\",\"is_error\":false,\"duration_ms\":5,\"result\":\"Claude reply\",\"session_id\":\"c-'$id'\"}'\n")
	requests := filepath.Join(t.TempDir(), "requests")
	agy, agyArgs := standInChatTool(t, s, builtin.AgyID, acpAgent(requests))
	draft, err := s.prepareProject(ctx, project.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if draft, err = s.savePreparation(&protocol.Configure{Session: draft.ID, Preparation: &protocol.PreparationConfig{Revision: draft.Preparation.Revision, ToolID: claude, Chat: true}}); err != nil {
		t.Fatal(err)
	}
	size := protocol.Size{Rows: 24, Cols: 200}
	message := func(text string) int64 {
		latest, err := s.composer(draft.ID, nil)
		if err != nil {
			t.Fatal(err)
		}
		state, err := s.composer(draft.ID, &protocol.Draft{Revision: latest.Draft.Revision, Text: text, Attachments: []int64{}})
		if err != nil {
			t.Fatal(err)
		}
		return state.Draft.Revision
	}
	session, run, err := s.launchPrepared(ctx, draft.ID, draft.Preparation.Revision, message("first"), size, true)
	if err != nil {
		t.Fatal(err)
	}
	runTurn(t, s, session, run)
	next := func(text string) *agent.Launch {
		t.Helper()
		current, err := s.store.Session(draft.ID)
		if err != nil {
			t.Fatal(err)
		}
		session, run, err := s.prepareContinue(&protocol.Continue{Session: draft.ID, LatestRun: current.Run.ID, Tool: agy, Model: "gemini-4-neon", Message: message(text), Size: size}, true)
		if err != nil {
			t.Fatal(err)
		}
		runTurn(t, s, session, run)
		return run
	}
	// The agent gets no model option, and no trust option of a worktree. The turn sets the
	// model over ACP.
	if run := next("second"); !strings.HasSuffix(run.Command, " acp") || strings.Contains(run.Command, "--settings") || run.Chat.ACP.Folder != s.handoff(session).Folder || run.Chat.ACP.Model != "gemini-4-neon" {
		t.Fatalf("the second turn: %q, %+v", run.Command, run.Chat.ACP)
	}
	if run := next("third"); run.Chat.ACP.Resume != "a-1" || run.Chat.ACP.Folder != "" || run.Handoff != "" {
		t.Fatalf("the third turn: %+v, handoff %q", run.Chat.ACP, run.Handoff)
	}
	if args, err := os.ReadFile(agyArgs); err != nil || string(args) != "acp|\nacp|\n" {
		t.Fatalf("the arguments of agy: %q, %v", args, err)
	}
	got, err := os.ReadFile(requests)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"method":"session/new","params":{"additionalDirectories":["` + s.handoff(session).Folder + `"]`, `"method":"session/resume","params":{"cwd":`, `"method":"session/set_config_option","params":{"configId":"model","sessionId":"a-1","value":"gemini-4-neon"}`, `"text":"third"`} {
		if !strings.Contains(string(got), want) {
			t.Fatalf("the requests have no %q:\n%s", want, got)
		}
	}
	turns, err := s.chatTurns(ctx, draft.ID)
	if err != nil || len(turns) != 3 {
		t.Fatalf("turns: %+v, %v", turns, err)
	}
	for i, turn := range turns[1:] {
		if turn.Reply != "Agy reply" || turn.Native != "a-1" || turn.ToolID != agy || turn.Message == nil || !strings.Contains(turn.Message.Text, []string{"second", "third"}[i]) || turn.Problem != "" {
			t.Fatalf("turn %d: %+v", i+2, turn)
		}
	}
}

// An external plugin with the ACP protocol needs no first message. Its launch input goes
// on the command once. The second turn shares the session without resume.
func TestExternalACPChat(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	s, _ := composerServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	s.ctx = ctx
	s.sessions = map[history.SessionID]*runningSession{}
	t.Cleanup(func() {
		cancel()
		s.wg.Wait()
		s.jobs.Wait()
		for _, c := range s.connections {
			c.Close()
		}
	})
	project, err := s.addProject("ACP project", fixtureRepository(t))
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	program, requests := filepath.Join(bin, "ticket-agent"), filepath.Join(bin, "requests")
	if err := os.WriteFile(program, []byte("#!/bin/sh\necho \"$@\" >> "+filepath.Join(bin, "arguments")+"\n"+strings.Replace(acpAgent(requests), `"resume":{},`, "", 1)), 0755); err != nil {
		t.Fatal(err)
	}
	// The terminal of this plugin types the issue at a prompt, and it takes no first
	// message. The chat passes the issue as an option, and a permission mode as an ACP
	// session mode.
	manifest := `{"apiVersion":2,"id":"acme/ticket","name":"Ticket Agent","program":"` + program + `",` +
		`"permissions":[{"id":"careful","label":"Careful"}],"inputs":[{"id":"issue","label":"Issue"}],` +
		`"terminal":{"permissions":{"careful":{"args":["--careful"]}},"startup":[{"expect":"Issue:","send":"{input.issue}","confirm":"Tracking {input.issue}"}]},` +
		`"chat":{"protocol":"acp","permissions":{"careful":{"mode":"ask"}},"inputs":{"issue":{"args":["--issue","{value}"]}},"argsSuffix":["acp"]}}`
	if _, err := s.addPlugin(&pb.PluginAddRequest{Plugin: []byte(manifest), Enable: true}); err != nil {
		t.Fatal(err)
	}
	const tool = "plugin-acme/ticket"
	inputs := map[plugin.InputID]string{"issue": "XYZ-1"}
	draft, err := s.prepareProject(ctx, project.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if draft, err = s.savePreparation(&protocol.Configure{Session: draft.ID, Preparation: &protocol.PreparationConfig{Revision: draft.Preparation.Revision, ToolID: tool, Chat: true, Inputs: inputs, Worktree: true, Base: "HEAD"}}); err != nil {
		t.Fatal(err)
	}
	size := protocol.Size{Rows: 24, Cols: 200}
	message := func(text string) int64 {
		latest, err := s.composer(draft.ID, nil)
		if err != nil {
			t.Fatal(err)
		}
		state, err := s.composer(draft.ID, &protocol.Draft{Revision: latest.Draft.Revision, Text: text, Attachments: []int64{}})
		if err != nil {
			t.Fatal(err)
		}
		return state.Draft.Revision
	}
	session, run, err := s.launchPrepared(ctx, draft.ID, draft.Preparation.Revision, message("first"), size, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.startChat(session, run, 0); err != nil {
		t.Fatal(err)
	}
	s.wg.Wait()
	current, err := s.store.Session(draft.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stopped, err := s.stopRun(draft.ID, nil, current.Run.ID); err != nil || stopped {
		t.Fatalf("late stop of an ended turn: %v, %v", stopped, err)
	}
	if err := os.WriteFile(filepath.Join(current.Workspace, "pending"), []byte("unsaved"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.removeWorktree(ctx, draft.ID); err == nil || !strings.Contains(err.Error(), "untracked") {
		t.Fatalf("remove dirty worktree: %v", err)
	}
	// Neither the late stop nor the refused removal should interrupt the session.
	session, run, err = s.prepareContinue(&protocol.Continue{Session: draft.ID, LatestRun: current.Run.ID, Tool: tool, Inputs: inputs, Message: message("second"), Size: size}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !run.Chat.RequireConnection || run.Chat.ACP.Resume != "" || run.Handoff != "" || run.Chat.ACP.Message != "second" {
		t.Fatalf("the second turn: %+v", run.Chat.ACP)
	}
	if err = s.startChat(session, run, 0); err != nil {
		t.Fatal(err)
	}
	s.wg.Wait()
	if args, err := os.ReadFile(filepath.Join(bin, "arguments")); err != nil || string(args) != "--issue XYZ-1 acp\n" {
		t.Fatalf("the arguments of the agent: %q, %v", args, err)
	}
	turns, err := s.chatTurns(ctx, draft.ID)
	if err != nil || len(turns) != 2 || turns[1].Reply != "Agy reply" || turns[1].Message == nil || turns[1].Message.Text != "second" {
		t.Fatalf("turns: %+v, %v", turns, err)
	}

	if h, err := s.handoffInfo(draft.ID); err != nil || h.Resume != tool {
		t.Fatalf("live handoff: %+v %v", h, err)
	}
	if err = s.archiveSession(draft.ID, true, nil); err != nil || s.connection(draft.ID) != nil {
		t.Fatalf("archive left an agent: %v", err)
	}
}

func TestStopEmptyACPConnection(t *testing.T) {
	s, id := composerServer(t)
	s.connections = map[history.SessionID]*agent.Connection{id: {}}
	if stopped, err := s.stopSession(id, nil); err != nil || stopped || s.connection(id) != nil {
		t.Fatalf("stop empty connection: %v, %v", stopped, err)
	}
}

// An ACP turn that fails before its prompt leaves the message in the editor. The turn
// has no sent message, and the message can go in the next turn.
func TestACPChatKeepsTheMessageOfAFailedSetup(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	s, _ := composerServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	s.ctx = ctx
	t.Cleanup(func() { cancel(); s.jobs.Wait() })
	project, err := s.addProject("ACP project", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(t.TempDir(), "old-agent")
	script := "#!/bin/sh\nread -r line\necho '{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"protocolVersion\":2}}'\ncat >/dev/null\n"
	if err := os.WriteFile(program, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"apiVersion":2,"id":"acme/old","name":"Old Agent","program":"` + program + `","terminal":{},"chat":{"protocol":"acp","args":["acp"]}}`
	if _, err := s.addPlugin(&pb.PluginAddRequest{Plugin: []byte(manifest), Enable: true}); err != nil {
		t.Fatal(err)
	}
	draft, err := s.prepareProject(ctx, project.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if draft, err = s.savePreparation(&protocol.Configure{Session: draft.ID, Preparation: &protocol.PreparationConfig{Revision: draft.Preparation.Revision, ToolID: "plugin-acme/old", Chat: true}}); err != nil {
		t.Fatal(err)
	}
	state, err := s.composer(draft.ID, &protocol.Draft{Text: "Keep me", Attachments: []int64{}})
	if err != nil {
		t.Fatal(err)
	}
	session, run, err := s.launchPrepared(ctx, draft.ID, draft.Preparation.Revision, state.Draft.Revision, protocol.Size{}, true)
	if err != nil {
		t.Fatal(err)
	}
	runTurn(t, s, session, run)
	if latest := mustDraft(t, s, draft.ID); latest.Pending || latest.Text != "Keep me" {
		t.Fatalf("draft after the failed setup: %+v", latest)
	}
	turns, err := s.chatTurns(ctx, draft.ID)
	if err != nil || len(turns) != 1 || turns[0].Message != nil || !strings.Contains(turns[0].Problem, "ACP version 2") {
		t.Fatalf("turns: %+v, %v", turns, err)
	}
}

func TestACPMessageBoundariesAndPlan(t *testing.T) {
	lines := upTo(`"sessionUpdate":"agent_thought_chunk"`)
	lines = append(lines,
		received(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-1","update":{"sessionUpdate":"plan","entries":[{"status":"pending","content":"Read"}]}}}`),
		received(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-1","update":{"sessionUpdate":"agent_message_chunk","messageId":"first","content":{"type":"text","text":"One"}}}}`),
		received(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"other","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Ignore"}}}}`),
		received(`{"jsonrpc":"2.0","id":1234,"result":{"stopReason":"refusal"}}`),
		received(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-1","update":{"sessionUpdate":"agent_message_chunk","messageId":"second","content":{"type":"text","text":"Two"}}}}`),
		received(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-1","update":{"sessionUpdate":"plan","entries":[{"status":"completed","content":"Read"}]}}}`),
		received(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`))
	turn := parseLines(lines)
	if turn.Reply != "Two" || len(turn.Steps) != 2 || turn.Steps[0].Text != "✓ Read" || turn.Steps[1].Text != "One" {
		t.Fatal(turn)
	}
	approved := slices.Clone(acpRecording)
	for i, line := range approved {
		if line.kind == history.EventStdin {
			approved[i].text = strings.ReplaceAll(line.text, `"optionId":"deny"`, `"optionId":"allow"`)
		}
	}
	if got := parseLines(approved).Denials; len(got) > 0 {
		t.Fatalf("approval became a denial: %v", got)
	}
}
