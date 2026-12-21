package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"bbflow/internal/acp"
	pb "bbflow/internal/gen/bbflow/v1"
	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/plugin/builtin"
	"bbflow/internal/protocol"
	agent "bbflow/internal/runtime"
)

// The startup commands of the recordings, as a turn of bbflow 0.0.39 typed them into its
// shell. Such a turn ran in a PTY.
const (
	claudeCommand = `claude -p --output-format stream-json --verbose -- "$(cat 'FILE')"; exit`
	codexCommand  = `codex --no-alt-screen exec --json -- "$(cat 'FILE')"; exit`
	piCommand     = `pi --tui-mode regular -p --mode json -- "$(cat 'FILE')"; exit`
	agyCommand    = `agy --mode accept-edits --output-format stream-json --print="$(cat 'FILE')"; exit`
)

// A synthetic recording of one chat turn in a PTY: the echo of the command with shell
// escapes, then stream-json lines with CR LF line ends. A line of the output can claim
// another session ID, but only a valid ID counts.
const chatRecording = "\x1b[?2004hdemo% " + claudeCommand + "\r\n\x1b[?2004l\r" +
	`{"type":"system","subtype":"init","session_id":"s-1","tools":["Bash"]}` + "\r\n" +
	`{"type":"note","session_id":"'$(touch MARK)'"}` + "\r\n" +
	`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"Look first."}]}}` + "\r\n" +
	`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"go   test ./...","description":"Run tests"}}]}}` + "\r\n" +
	`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","is_error":true,"content":"This command requires approval"}]}}` + "\r\n" +
	`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t2","name":"Read","input":{"file_path":"a.go"}}]}}` + "\r\n" +
	`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t2","content":[{"type":"text","text":"package a"}]}]}}` + "\r\n" +
	`{"type":"assistant","message":{"content":[{"type":"text","text":"The tests need approval."}]}}` + "\r\n" +
	`{"type":"result","subtype":"success","is_error":false,"duration_ms":2100,"result":"The tests need approval.","session_id":"s-1","permission_denials":[{"tool_name":"Bash","tool_input":{"command":"go test ./..."}}]}` + "\r\n"

func TestParseChatTurn(t *testing.T) {
	var turn protocol.ChatTurn
	parseTerminalTurn([]byte(chatRecording), nil, claudeCommand, &turn)
	if turn.Native != "s-1" || !turn.Result || turn.Reply != "The tests need approval." || turn.DurationMS != 2100 || turn.Problem != "" {
		t.Fatalf("turn = %+v", turn)
	}
	// The result repeats the last text, so the steps end with the tools.
	if len(turn.Steps) != 3 {
		t.Fatalf("steps = %+v", turn.Steps)
	}
	if s := turn.Steps[0]; s.Kind != protocol.ChatThinking || s.Text != "Look first." {
		t.Fatalf("thinking = %+v", s)
	}
	if s := turn.Steps[1]; s.Kind != protocol.ChatTool || s.Name != "Bash" || s.Input != "go test ./..." || !s.Done || !s.Error || s.Output != "This command requires approval" {
		t.Fatalf("bash = %+v", s)
	}
	if s := turn.Steps[2]; s.Input != "a.go" || s.Output != "package a" || s.Error {
		t.Fatalf("read = %+v", s)
	}
	if len(turn.Denials) != 1 || turn.Denials[0] != "Bash: go test ./..." {
		t.Fatalf("denials = %v", turn.Denials)
	}
}

// A live turn has no result yet. A turn that failed before its stream keeps the output
// of the CLI as its problem, without the echo of the command.
func TestParseChatTurnWithoutResult(t *testing.T) {
	live := chatRecording[:strings.Index(chatRecording, `{"type":"user"`)]
	var turn protocol.ChatTurn
	parseTerminalTurn([]byte(live), nil, claudeCommand, &turn)
	if turn.Result || len(turn.Steps) != 2 || turn.Steps[1].Done || turn.Problem != "" {
		t.Fatalf("live turn = %+v", turn)
	}
	var failed protocol.ChatTurn
	parseTerminalTurn([]byte("demo% "+claudeCommand+"\r\nError: Invalid API key\r\nexit\r\n"), nil, claudeCommand, &failed)
	if failed.Result || failed.Problem != "Error: Invalid API key" {
		t.Fatalf("failed turn = %+v", failed)
	}
	// The shell can wrap the echo. bash and sh add a space and a carriage return at the
	// end of a row. zsh also erases the row and repeats a character.
	split := len(claudeCommand) - 12
	for name, echo := range map[string]string{
		"bash": "bash-3.2$ " + claudeCommand[:split] + " \r" + claudeCommand[split:],
		"zsh":  "demo% " + claudeCommand[:split] + " \r\x1b[K" + claudeCommand[split:split+1] + "\r" + claudeCommand[split:],
	} {
		var wrapped protocol.ChatTurn
		parseTerminalTurn([]byte("The default interactive shell is now zsh.\r\n"+echo+"\r\nError: Invalid API key\r\n"), nil, claudeCommand, &wrapped)
		if wrapped.Problem != "Error: Invalid API key" {
			t.Fatalf("%s: problem = %q", name, wrapped.Problem)
		}
	}
	// An error of the CLI that names its exec command keeps each line.
	var usage protocol.ChatTurn
	parseTerminalTurn([]byte("demo% "+codexCommand+"\r\nerror: unexpected argument '--bogus-option' found\r\n\r\nUsage: codex exec [OPTIONS] [PROMPT]\r\n\r\nFor more information, try '--help'.\r\n"), nil, codexCommand, &usage)
	if want := "error: unexpected argument '--bogus-option' found\nUsage: codex exec [OPTIONS] [PROMPT]\nFor more information, try '--help'."; usage.Problem != want {
		t.Fatalf("problem = %q, want %q", usage.Problem, want)
	}
}

// A synthetic recording of one Codex turn in a PTY, in the form of codex exec --json
// 0.174.0. Codex rejects the approval request of the second command, and its log line
// comes before the end of that command.
const codexRecording = "demo% " + codexCommand + "\r\n" +
	"WARNING: This thread is configured to ask a human for approval.\r\n" +
	`{"type":"thread.started","thread_id":"th-1"}` + "\r\n" +
	`{"type":"turn.started"}` + "\r\n" +
	`{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"I will look first."}}` + "\r\n" +
	`{"type":"item.started","item":{"id":"item_1","type":"command_execution","command":"/bin/zsh -lc 'ls -a'","aggregated_output":"","exit_code":null,"status":"in_progress"}}` + "\r\n" +
	`{"type":"item.completed","item":{"id":"item_1","type":"command_execution","command":"/bin/zsh -lc 'ls -a'","aggregated_output":"a.go\n","exit_code":0,"status":"completed"}}` + "\r\n" +
	`{"type":"item.started","item":{"id":"item_2","type":"command_execution","command":"/bin/zsh -lc 'touch x.txt'","aggregated_output":"","exit_code":null,"status":"in_progress"}}` + "\r\n" +
	"\x1b[2m2026-12-10T07:16:21Z\x1b[0m \x1b[31mERROR\x1b[0m codex_core::tools::router: error=exec_command failed: CreateProcess { message: \"Rejected(\\\"approval request failed\\\")\" }\r\n" +
	`{"type":"item.completed","item":{"id":"item_2","type":"command_execution","command":"/bin/zsh -lc 'touch x.txt'","aggregated_output":"","exit_code":null,"status":"failed"}}` + "\r\n" +
	`{"type":"item.completed","item":{"id":"item_3","type":"file_change","changes":[{"path":"b.go","kind":"add"}],"status":"completed"}}` + "\r\n" +
	`{"type":"item.completed","item":{"id":"item_4","type":"agent_message","text":"I could not create x.txt."}}` + "\r\n" +
	`{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":5}}` + "\r\n"

// timedOutput records each line of a recording as one output event, one second after
// the line before it. The line at split comes in two events, half a second apart.
func timedOutput(recording string, split int) ([]byte, []outputTime) {
	var times []outputTime
	end := 0
	for i, line := range strings.SplitAfter(recording, "\n") {
		at := time.Duration(i) * time.Second
		if i == split {
			end += len(line) / 2
			times = append(times, outputTime{end, chatTime(at)})
			line, at = line[len(line)/2:], at+500*time.Millisecond
		}
		end += len(line)
		times = append(times, outputTime{end, chatTime(at)})
	}
	return []byte(recording), times
}

// chatTime is the time of an event of timedOutput, d after the start of the recording.
func chatTime(d time.Duration) string {
	return time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC).Add(d).Format(time.RFC3339Nano)
}

// A tool step takes the time of the line that starts the call and of the line that ends
// it. A line ends in the event that holds its line feed. A call that is done in its first
// line has no times, and a running call has no end. A text step has no times.
func TestChatStepTimes(t *testing.T) {
	second := func(s float64) string { return chatTime(time.Duration(s * float64(time.Second))) }
	var claude protocol.ChatTurn
	output, times := timedOutput(chatRecording, 7)
	parseTerminalTurn(output, times, claudeCommand, &claude)
	if s := claude.Steps[0]; s.Started != "" || s.Ended != "" {
		t.Fatalf("thinking = %+v", s)
	}
	if s := claude.Steps[1]; s.Started != second(4) || s.Ended != second(5) {
		t.Fatalf("bash = %+v", s)
	}
	if s := claude.Steps[2]; s.Started != second(6) || s.Ended != second(7.5) {
		t.Fatalf("read = %+v", s)
	}
	var codex protocol.ChatTurn
	output, times = timedOutput(codexRecording, -1)
	parseTerminalTurn(output, times, codexCommand, &codex)
	if s := codex.Steps[1]; s.Started != second(5) || s.Ended != second(6) {
		t.Fatalf("ls = %+v", s)
	}
	if s := codex.Steps[2]; s.Started != second(7) || s.Ended != second(9) {
		t.Fatalf("touch = %+v", s)
	}
	if s := codex.Steps[3]; s.Started != "" || s.Ended != "" {
		t.Fatalf("file change = %+v", s)
	}
	live := codexRecording[:strings.Index(codexRecording, `{"type":"item.completed","item":{"id":"item_1"`)]
	var running protocol.ChatTurn
	output, times = timedOutput(live, -1)
	parseTerminalTurn(output, times, codexCommand, &running)
	if s := running.Steps[1]; s.Done || s.Started != second(5) || s.Ended != "" {
		t.Fatalf("running = %+v", s)
	}
	// Claude Code runs the second call of a message after the first, and it reports the
	// duration of each Bash call.
	twoCalls := "demo% " + claudeCommand + "\r\n" +
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"a","name":"Bash","input":{"command":"sleep 3"}},{"type":"tool_use","id":"b","name":"Bash","input":{"command":"sleep 3"}}]}}` + "\r\n" +
		`{"type":"system","subtype":"task_notification","tool_use_id":"a","status":"completed","duration_ms":3017}` + "\r\n" +
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"a","content":""}]}}` + "\r\n" +
		`{"type":"system","subtype":"task_notification","tool_use_id":"b","status":"completed","duration_ms":3022}` + "\r\n" +
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"b","content":""}]}}` + "\r\n"
	var queued protocol.ChatTurn
	output, times = timedOutput(twoCalls, -1)
	parseTerminalTurn(output, times, claudeCommand, &queued)
	if s := queued.Steps[1]; s.Started != second(1) || s.Ended != second(5) || s.DurationMS != 3022 {
		t.Fatalf("second call = %+v", s)
	}
	// A call of pi starts at its execution, not at the message that asks for it. Before
	// its execution, a call has no start.
	var pi protocol.ChatTurn
	output, times = timedOutput(piRecording, -1)
	parseTerminalTurn(output, times, piCommand, &pi)
	if s := pi.Steps[1]; s.Kind != protocol.ChatTool || s.Started != second(5) || s.Ended != second(6) {
		t.Fatalf("pi call = %+v", s)
	}
	var queuedPi protocol.ChatTurn
	output, times = timedOutput(piRecording[:strings.Index(piRecording, `{"type":"tool_execution_start"`)], -1)
	parseTerminalTurn(output, times, piCommand, &queuedPi)
	if s := queuedPi.Steps[1]; s.Kind != protocol.ChatTool || s.Done || s.Started != "" {
		t.Fatalf("queued pi call = %+v", s)
	}
	var agy protocol.ChatTurn
	output, times = timedOutput(agyRecording[:strings.Index(agyRecording, `{"event":"step_update","step_update":{"step_index":4,"state":"DONE"`)], -1)
	parseTerminalTurn(output, times, agyCommand, &agy)
	if s := agy.Steps[0]; s.Started != second(4) || s.Ended != second(5) {
		t.Fatalf("agy denied call = %+v", s)
	}
	if s := agy.Steps[2]; s.Kind != protocol.ChatText || s.Started != "" || s.Ended != "" {
		t.Fatalf("agy text = %+v", s)
	}
}

// A reply longer than a step keeps no cut copy of itself as the last step.
func TestLongReplyIsNotAStep(t *testing.T) {
	long := strings.Repeat("word ", 2000)
	recordings := map[string]string{
		claudeCommand: "demo% " + claudeCommand + "\r\n" +
			`{"type":"assistant","message":{"content":[{"type":"text","text":"` + long + `"}]}}` + "\r\n" +
			`{"type":"result","subtype":"success","is_error":false,"result":"` + long + `","session_id":"s-1"}` + "\r\n",
		codexCommand: "demo% " + codexCommand + "\r\n" +
			`{"type":"thread.started","thread_id":"th-1"}` + "\r\n" +
			`{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"` + long + `"}}` + "\r\n" +
			`{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":5}}` + "\r\n",
	}
	for command, recording := range recordings {
		var turn protocol.ChatTurn
		parseTerminalTurn([]byte(recording), nil, command, &turn)
		if !turn.Result || strings.TrimSpace(turn.Reply) != strings.TrimSpace(long) || (len(turn.Steps) != 0 && !(len(turn.Steps) == 1 && turn.Steps[0].Name == "Usage")) {
			t.Fatalf("%s: reply %d bytes, steps = %d", command, len(turn.Reply), len(turn.Steps))
		}
	}
}

// A turn without a PTY reads the standard error and the standard output with two readers,
// so the rejection of Codex can come before the start of its command or after its end.
// The denial then stays, without its command.
func TestCodexDenialInEachOrder(t *testing.T) {
	started := `{"type":"item.started","item":{"id":"i1","type":"command_execution","command":"touch x","status":"in_progress"}}`
	completed := `{"type":"item.completed","item":{"id":"i1","type":"command_execution","command":"touch x","status":"failed","exit_code":1}}`
	rejected := `ERROR codex_core::tools::router: error=exec_command failed: CreateProcess { message: "Rejected(\"approval request failed\")" }`
	end := `{"type":"turn.completed"}`
	for name, c := range map[string]struct {
		lines []acpLine
		want  string
	}{
		"during the command": {[]acpLine{received(started), {history.EventStderr, rejected}, received(completed), received(end)}, "Shell: touch x"},
		"before the command": {[]acpLine{{history.EventStderr, rejected}, received(started), received(completed), received(end)}, unknownDenial},
		"after the command":  {[]acpLine{received(started), received(completed), {history.EventStderr, rejected}, received(end)}, unknownDenial},
	} {
		turn := parseLines(c.lines)
		if !slices.Equal(turn.Denials, []string{c.want}) || turn.Problem != "" {
			t.Errorf("%s: denials %q, problem %q", name, turn.Denials, turn.Problem)
		}
	}
}

func TestParseCodexTurn(t *testing.T) {
	var turn protocol.ChatTurn
	parseTerminalTurn([]byte(codexRecording), nil, codexCommand, &turn)
	if turn.Native != "th-1" || !turn.Result || turn.ReplyError || turn.Reply != "I could not create x.txt." || turn.Problem != "" {
		t.Fatalf("turn = %+v", turn)
	}
	// The last agent message is the reply, so it is not a step.
	if len(turn.Steps) != 5 || turn.Steps[4].Text != "15 thread tokens" {
		t.Fatalf("steps = %+v", turn.Steps)
	}
	if s := turn.Steps[0]; s.Kind != protocol.ChatText || s.Text != "I will look first." {
		t.Fatalf("text = %+v", s)
	}
	if s := turn.Steps[1]; s.Name != "Shell" || s.Input != "ls -a" || !s.Done || s.Error || s.Output != "a.go\n" {
		t.Fatalf("ls = %+v", s)
	}
	if s := turn.Steps[2]; s.Input != "touch x.txt" || !s.Done || !s.Error {
		t.Fatalf("touch = %+v", s)
	}
	if s := turn.Steps[3]; s.Name != "File changes" || !strings.Contains(s.Input, "b.go") || !s.Done {
		t.Fatalf("file change = %+v", s)
	}
	if len(turn.Denials) != 1 || turn.Denials[0] != "Shell: touch x.txt" {
		t.Fatalf("denials = %v", turn.Denials)
	}
	live := codexRecording[:strings.Index(codexRecording, `{"type":"item.completed","item":{"id":"item_1"`)]
	var running protocol.ChatTurn
	parseTerminalTurn([]byte(live), nil, codexCommand, &running)
	if running.Result || len(running.Steps) != 2 || running.Steps[1].Done {
		t.Fatalf("live turn = %+v", running)
	}
	var failed protocol.ChatTurn
	parseTerminalTurn([]byte(`{"type":"thread.started","thread_id":"th-2"}`+"\n"+`{"type":"turn.failed","error":{"message":"usage limit"}}`+"\n"), nil, codexCommand, &failed)
	if !failed.Result || !failed.ReplyError || failed.Reply != "usage limit" {
		t.Fatalf("failed turn = %+v", failed)
	}
}

// A synthetic recording of one pi turn in a PTY, in the form of pi -p --mode json 1.8.0,
// without the message_update events.
const piRecording = "demo% " + piCommand + "\r\n" +
	`{"type":"session","version":3,"id":"pi-1","cwd":"/work"}` + "\r\n" +
	`{"type":"agent_start"}` + "\r\n" +
	`{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"Run ls"}]}}` + "\r\n" +
	`{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"List first."},{"type":"toolCall","id":"call_1|fc_1","name":"bash","arguments":{"command":"ls","timeout":null}}],"stopReason":"toolUse"}}` + "\r\n" +
	`{"type":"tool_execution_start","toolCallId":"call_1|fc_1","toolName":"bash","args":{"command":"ls"}}` + "\r\n" +
	`{"type":"tool_execution_end","toolCallId":"call_1|fc_1","toolName":"bash","result":{"content":[{"type":"text","text":"a.txt\n"}]},"isError":false}` + "\r\n" +
	`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"` + "`ls`" + ` listed a.txt."}],"stopReason":"stop"}}` + "\r\n" +
	`{"type":"agent_end","messages":[]}` + "\r\n" +
	`{"type":"agent_settled","aborted":false}` + "\r\n"

func TestParsePiTurn(t *testing.T) {
	var turn protocol.ChatTurn
	parseTerminalTurn([]byte(piRecording), nil, piCommand, &turn)
	if turn.Native != "pi-1" || !turn.Result || turn.ReplyError || turn.Reply != "`ls` listed a.txt." || turn.Problem != "" {
		t.Fatalf("turn = %+v", turn)
	}
	if len(turn.Steps) != 2 || turn.Steps[0].Kind != protocol.ChatThinking {
		t.Fatalf("steps = %+v", turn.Steps)
	}
	if s := turn.Steps[1]; s.Name != "bash" || s.Input != "ls" || !s.Done || s.Error || s.Output != "a.txt\n" {
		t.Fatalf("bash = %+v", s)
	}
	var failed protocol.ChatTurn
	parseTerminalTurn([]byte(`{"type":"session","id":"pi-2"}`+"\n"+`{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"No API key"}}`+"\n"+`{"type":"agent_end","messages":[]}`+"\n"), nil, piCommand, &failed)
	if !failed.Result || !failed.ReplyError || failed.Reply != "No API key" {
		t.Fatalf("failed turn = %+v", failed)
	}
}

// A synthetic recording of one Antigravity turn in a PTY, in the form of agy
// --output-format stream-json 1.5.28. The first command is denied, and the text of the
// reply comes in parts.
const agyRecording = "demo% " + agyCommand + "\r\n" +
	`{"event":"init","conversation_id":"agy-1","init":{"cwd":"/work","tools":["run_command"]}}` + "\r\n" +
	`{"event":"step_update","step_update":{"conversation_id":"agy-1","step_index":0,"state":"DONE","step_type":"user_input"}}` + "\r\n" +
	`{"event":"step_update","step_update":{"conversation_id":"agy-1","step_index":1,"state":"DONE","step_type":"agent_response"}}` + "\r\n" +
	`{"event":"step_update","step_update":{"step_index":2,"state":"ACTIVE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"rm x"}}}}` + "\r\n" +
	`{"event":"step_update","step_update":{"step_index":2,"state":"ERROR","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"rm x"},"error":{"type":"TOOL_ERROR","message":"permission check failed: user denied permission to run command"}}}}` + "\r\n" +
	`{"event":"step_update","step_update":{"step_index":3,"state":"DONE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"ls"},"output":"Command exited with code 0.\n\nCommand output:\na.txt\r\n"}}}` + "\r\n" +
	`{"event":"step_update","step_update":{"step_index":4,"state":"ACTIVE","step_type":"agent_response","text_delta":"I could not "}}` + "\r\n" +
	`{"event":"step_update","step_update":{"step_index":4,"state":"DONE","step_type":"agent_response","text_delta":"remove x.\n"}}` + "\r\n" +
	"jetski: a tool required the \"command\" permission that headless mode cannot prompt for\r\n" +
	`{"event":"result","result":{"conversation_id":"agy-1","status":"SUCCESS","response":"I could not remove x.\n","duration_seconds":2.5,"denied_actions":[{"action":"command","display_name":"Bash"}]}}` + "\r\n"

func TestParseAgyTurn(t *testing.T) {
	var turn protocol.ChatTurn
	parseTerminalTurn([]byte(agyRecording), nil, agyCommand, &turn)
	if turn.Native != "agy-1" || !turn.Result || turn.ReplyError || turn.Reply != "I could not remove x." || turn.DurationMS != 0 || turn.Problem != "" {
		t.Fatalf("turn = %+v", turn)
	}
	// The result repeats the text of the last response, so the steps end with the tools.
	if len(turn.Steps) != 2 {
		t.Fatalf("steps = %+v", turn.Steps)
	}
	if s := turn.Steps[0]; s.Name != "run_command" || s.Input != "rm x" || !s.Done || !s.Error {
		t.Fatalf("rm = %+v", s)
	}
	if s := turn.Steps[1]; s.Input != "ls" || !s.Done || s.Error || !strings.Contains(s.Output, "a.txt") {
		t.Fatalf("ls = %+v", s)
	}
	if len(turn.Denials) != 1 || turn.Denials[0] != "run_command: rm x" {
		t.Fatalf("denials = %v", turn.Denials)
	}
	live := agyRecording[:strings.Index(agyRecording, `{"event":"step_update","step_update":{"step_index":4,"state":"DONE"`)]
	var running protocol.ChatTurn
	parseTerminalTurn([]byte(live), nil, agyCommand, &running)
	if running.Result || len(running.Steps) != 3 || running.Steps[2].Text != "I could not" {
		t.Fatalf("live turn = %+v", running)
	}
}

func TestChatTranscript(t *testing.T) {
	var turn protocol.ChatTurn
	parseTerminalTurn([]byte(codexRecording), nil, codexCommand, &turn)
	text := chatTranscript(turn, false)
	for _, want := range []string{"- Tool Shell: `ls -a`\n", "- Tool Shell: `touch x.txt` (failed)\n", "## Reply\n\nI could not create x.txt.\n", "- `Shell: touch x.txt`\n"} {
		if !strings.Contains(text, want) {
			t.Fatalf("transcript has no %q:\n%s", want, text)
		}
	}
}

func TestChatUsageIsNotAgentText(t *testing.T) {
	turn := parseLines([]acpLine{
		received(`{"type":"item.completed","item":{"type":"agent_message","text":"Done."}}`),
		received(`{"type":"turn.completed","usage":{"input_tokens":15,"output_tokens":4}}`),
	})
	if len(turn.Steps) != 1 || turn.Steps[0].Name != "Usage" {
		t.Fatalf("missing usage: %+v", turn.Steps)
	}
	if rows := chatRows(&turn, 2); len(rows) != 1 || rows[0].Text != "Done." {
		t.Fatalf("search rows: %+v", rows)
	}
	if text := chatTranscript(turn, false); !strings.Contains(text, "## Steps\n\nNone.") || strings.Contains(text, "tokens") {
		t.Fatal(text)
	}
}

func builtinManifest(id plugin.ID) plugin.Manifest {
	for _, manifest := range builtin.Manifests() {
		if manifest.ID == id {
			return manifest
		}
	}
	return plugin.Manifest{}
}

func TestChatLaunch(t *testing.T) {
	s := &Server{version: "1.2.3"}
	m := builtinManifest("claude")
	none := history.Choices{}
	// turn returns the command of a chat turn before the options of its native session.
	turn := func(m plugin.Manifest, choices history.Choices) string {
		return plugin.WithChoices(m, plugin.ModeChat, plugin.BaseCommand(m, plugin.ModeChat, ""), choices.Model, choices.Effort, choices.Permission, nil)
	}
	if _, _, err := s.chatLaunch(m, turn(m, none), none, "", "", 0); err == nil {
		t.Fatal("a chat turn without a message started")
	}
	sonnet := history.Choices{Model: "sonnet"}
	first, chat, err := s.chatLaunch(m, turn(m, sonnet), sonnet, "", "", 7)
	if err != nil || first != "claude --model sonnet -p --output-format stream-json --verbose --include-partial-messages --input-format stream-json --permission-prompt-tool stdio" || chat == nil || chat.UsesACP() {
		t.Fatalf("first turn = %q, %+v, %v", first, chat, err)
	}
	next, _, _ := s.chatLaunch(m, turn(m, none), none, "s-1", "/data/handoff/x", 7)
	if next != "claude -p --output-format stream-json --verbose --include-partial-messages --input-format stream-json --permission-prompt-tool stdio --resume s-1" {
		t.Fatalf("next turn = %q", next)
	}
	if _, _, err := s.chatLaunch(plugin.Manifest{Terminal: &plugin.TerminalSpec{}}, "pi", none, "", "", 7); err == nil {
		t.Fatal("a tool without chat started a chat turn")
	}
	// A new native session after another tool can read the handoff folder. The path is a
	// quoted shell word, also with a quote in it.
	switched, _, _ := s.chatLaunch(m, turn(m, none), none, "", "/data/it's/handoff", 7)
	if switched != `claude -p --output-format stream-json --verbose --include-partial-messages --input-format stream-json --permission-prompt-tool stdio --add-dir '/data/it'\''s/handoff'` {
		t.Fatalf("switched turn = %q", switched)
	}
	// An ID that the shell could read as code starts a new native session.
	unsafe, _, _ := s.chatLaunch(m, turn(m, none), none, "'$(touch MARK)'", "", 7)
	if unsafe != "claude -p --output-format stream-json --verbose --include-partial-messages --input-format stream-json --permission-prompt-tool stdio" {
		t.Fatalf("turn with an unsafe ID = %q", unsafe)
	}
	codex := builtinManifest("codex")
	for _, permission := range []string{"ask", "read-only", "approve-for-me", "full-access"} {
		choices := history.Choices{Permission: permission}
		got, chat, err := s.chatLaunch(codex, turn(codex, choices), choices, "th-1", "", 7)
		if err != nil || got != "codex app-server --stdio" || chat.Codex.Resume != "th-1" {
			t.Fatalf("Codex %s: %q %v", permission, got, err)
		}
	}
	// A turn of agy runs its ACP server, and it passes the choices and the folder over
	// ACP. The command of agy has no options of the model, the effort, or a session mode.
	agy := builtinManifest("agy")
	plan := history.Choices{Model: "gemini-4-neon", Effort: "high", Permission: "plan"}
	agyTurn, chat, err := s.chatLaunch(agy, turn(agy, plan), plan, "", "/data/handoff/x", 7)
	if err != nil || agyTurn != "agy acp" || !reflect.DeepEqual(*chat.ACP, acp.Turn{Folder: "/data/handoff/x", Model: "gemini-4-neon", Effort: "high", Mode: "plan"}) || chat.Version != "1.2.3" {
		t.Fatalf("agy turn = %q, %+v, %v", agyTurn, chat, err)
	}
	// Skip permissions is an option of the ACP command of agy, not a session mode.
	skip := history.Choices{Permission: "skip-permissions"}
	if got, chat, _ := s.chatLaunch(agy, turn(agy, skip), skip, "", "", 7); got != "agy acp --dangerously-skip-permissions" || !reflect.DeepEqual(*chat.ACP, acp.Turn{}) {
		t.Fatalf("agy turn with Skip permissions = %q, %+v", got, chat.ACP)
	}
	// A turn that resumes gets no folder.
	if _, chat, _ = s.chatLaunch(agy, turn(agy, none), none, "agy-1", "/data/handoff/x", 7); !reflect.DeepEqual(*chat.ACP, acp.Turn{Resume: "agy-1"}) {
		t.Fatalf("resumed agy turn = %+v", chat.ACP)
	}
	// The launch inputs go on the command of the CLI, at the place that the mode gives.
	ticket := plugin.Manifest{
		Program:  "ticket",
		Inputs:   []plugin.Input{{ID: "issue", Label: "Issue"}},
		Terminal: &plugin.TerminalSpec{},
		Chat: &plugin.ChatSpec{Protocol: plugin.ChatACP, ModeSpec: plugin.ModeSpec{
			ArgsSuffix: []string{"acp"},
			Inputs:     map[plugin.InputID]plugin.Binding{"issue": {Args: []string{"--issue", "{value}"}}},
		}},
	}
	command := plugin.WithChoices(ticket, plugin.ModeChat, plugin.BaseCommand(ticket, plugin.ModeChat, ""), "", "", "", map[plugin.InputID]string{"issue": "XYZ-1"})
	if got, _, _ := s.chatLaunch(ticket, command, none, "", "", 7); got != "ticket --issue XYZ-1 acp" {
		t.Fatalf("turn with an input = %q", got)
	}
}

func TestNewDraftsUseTheModeFromSettings(t *testing.T) {
	s, _ := composerServer(t)
	project, err := s.addProject("Chat project", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	settings, err := s.store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	for i := range settings.Tools {
		settings.Tools[i].Enabled = settings.Tools[i].Type == string(builtin.CodexID) || settings.Tools[i].Type == string(builtin.PiID)
	}
	settings.DefaultTool = ""
	if settings, err = s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	first, err := s.prepareProject(context.Background(), project.ID, "")
	if err != nil || first.Preparation.Chat || first.Preparation.ToolID != "" {
		t.Fatalf("the first draft is not a Shell terminal session: %+v %v", first.Preparation, err)
	}
	edited, err := s.savePreparation(&protocol.Configure{Session: first.ID,
		Preparation: &protocol.PreparationConfig{Revision: first.Preparation.Revision, ToolID: "builtin-pi", Chat: true}})
	if err != nil || !edited.Preparation.Chat {
		t.Fatalf("edited draft: %+v %v", edited.Preparation, err)
	}
	terminal, err := s.prepareProject(context.Background(), project.ID, "")
	if err != nil || terminal.Preparation.Chat {
		t.Fatalf("switching to chat changed the default: %+v %v", terminal.Preparation, err)
	}

	settings.Chat = true
	if settings, err = s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	existing, err := s.store.Session(terminal.ID)
	if err != nil || existing.Preparation.Chat {
		t.Fatalf("settings changed an existing draft: %+v %v", existing.Preparation, err)
	}
	// Shell has no chat mode. Pick the first enabled chat tool by name.
	next, err := s.prepareProject(context.Background(), project.ID, "")
	if err != nil || !next.Preparation.Chat || next.Preparation.ToolID != "builtin-codex" {
		t.Fatalf("the next draft is not a Codex chat: %+v %v", next.Preparation, err)
	}
	if _, err = s.savePreparation(&protocol.Configure{Session: next.ID, Preparation: &protocol.PreparationConfig{
		Revision: next.Preparation.Revision, ToolID: "builtin-codex"}}); err != nil {
		t.Fatal(err)
	}
	last, err := s.prepareProject(context.Background(), project.ID, "")
	if err != nil || !last.Preparation.Chat || last.Preparation.ToolID != "builtin-codex" {
		t.Fatalf("switching to terminal changed the default: %+v %v", last.Preparation, err)
	}
	for i := range settings.Tools {
		settings.Tools[i].Enabled = false
	}
	if _, err = s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	fallback, err := s.prepareProject(context.Background(), project.ID, "")
	if err != nil || fallback.Preparation.Chat || fallback.Preparation.ToolID != "" {
		t.Fatalf("expected a Shell terminal without a chat tool: %+v %v", fallback.Preparation, err)
	}
}

// standInChatTool makes a script the CLI of a built-in tool and turns the tool on. The
// script appends its arguments to a file, one line for each turn, and prints events.
// The result is the ID of the tool and that file.
func standInChatTool(t *testing.T, s *Server, kind plugin.ID, events string) (string, string) {
	t.Helper()
	if kind == builtin.ClaudeID {
		events = "IFS= read -r message || exit 1\n" + events
	}
	bin := t.TempDir()
	program, arguments := filepath.Join(bin, string(kind)), filepath.Join(bin, "arguments")
	script := "#!/bin/sh\nfor argument in \"$@\"; do printf '%s|' \"$argument\"; done >> " + arguments + "\necho >> " + arguments + "\n" +
		"id=new previous=\nfor argument in \"$@\"; do case $previous in --resume|resume) id=$argument;; esac; previous=$argument; done\n" + events
	if err := os.WriteFile(program, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	settings, err := s.store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	id := ""
	for i := range settings.Tools {
		if tool := &settings.Tools[i]; tool.Type == string(kind) {
			tool.Enabled, tool.Path, id = true, program, tool.ID
		}
	}
	if _, err = s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	return id, arguments
}

// runTurn runs a chat turn until its CLI ends.
func runTurn(t *testing.T, s *Server, session history.Session, run *agent.Launch) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := agent.RunChat(ctx, s.store, session, *run); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != nil {
		t.Fatal("the turn did not end")
	}
}

// A chat runs through the server with stand-in CLIs: a turn resumes the native session
// of the same tool, and a turn with another tool starts a new native session with the
// handoff folder.
func TestChatTurnsThroughTheServer(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	s, _ := composerServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	s.ctx = ctx
	t.Cleanup(func() { cancel(); s.jobs.Wait() })
	project, err := s.addProject("Chat project", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	claude, claudeArgs := standInChatTool(t, s, builtin.ClaudeID,
		"echo '{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":\"c-'$id'\"}'\n"+
			"echo '{\"type\":\"result\",\"is_error\":false,\"duration_ms\":5,\"result\":\"Claude reply\",\"session_id\":\"c-'$id'\"}'\n")
	codex, codexArgs := standInChatTool(t, s, builtin.CodexID,
		`read init
echo '{"id":1,"result":{}}'
read initialized
read thread
case "$thread" in *thread/resume*x-new*) ;; *thread/start*) ;; *) exit 1;; esac
echo '{"id":2,"result":{"thread":{"id":"x-new"}}}'
read turn
echo '{"id":3,"result":{"turn":{"id":"t"}}}'
echo '{"method":"item/started","params":{"threadId":"x-new","turnId":"t","item":{"id":"c","type":"commandExecution","command":"make","status":"inProgress"}}}'
sleep 0.3
echo '{"method":"item/completed","params":{"threadId":"x-new","turnId":"t","item":{"id":"c","type":"commandExecution","command":"make","exitCode":0,"status":"completed"}}}'
echo '{"method":"item/completed","params":{"threadId":"x-new","turnId":"t","item":{"id":"i","type":"agentMessage","text":"Codex reply"}}}'
echo '{"method":"turn/completed","params":{"threadId":"x-new","turn":{"id":"t","status":"completed"}}}'
cat >/dev/null
`)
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
	next := func(tool, text string) *agent.Launch {
		t.Helper()
		current, err := s.store.Session(draft.ID)
		if err != nil {
			t.Fatal(err)
		}
		session, run, err := s.prepareContinue(&protocol.Continue{Session: draft.ID, LatestRun: current.Run.ID, Tool: tool, Message: message(text), Size: size}, true)
		if err != nil {
			t.Fatal(err)
		}
		runTurn(t, s, session, run)
		return run
	}
	// The same tool resumes its session and writes no handoff folder.
	if run := next(claude, "second"); !strings.Contains(run.Command, "--resume c-new") || strings.Contains(run.Command, "--add-dir") || run.Handoff != "" {
		t.Fatalf("the second turn: %q, handoff %q", run.Command, run.Handoff)
	}
	if info, err := s.handoffInfo(draft.ID); err != nil || info.Resume != claude || info.Offer {
		t.Fatalf("the handoff after two Claude turns: %+v, %v", info, err)
	}
	// Another tool starts its own session from the handoff folder.
	run = next(codex, "third")
	if strings.Contains(run.Command, " resume ") || run.Handoff == "" {
		t.Fatalf("the third turn: %q, handoff %q", run.Command, run.Handoff)
	}
	transcripts, err := filepath.Glob(filepath.Join(run.Handoff, "terminals", "*.md"))
	if err != nil || len(transcripts) != 2 {
		t.Fatalf("the transcripts of the handoff folder: %v, %v", transcripts, err)
	}
	if text, err := os.ReadFile(transcripts[0]); err != nil || !strings.Contains(string(text), "Claude reply") {
		t.Fatalf("the transcript of the first turn: %q, %v", text, err)
	}
	if run := next(codex, "fourth"); run.Chat.Codex.Resume != "x-new" || run.Handoff != "" {
		t.Fatalf("the fourth turn: %q, handoff %q", run.Command, run.Handoff)
	}
	turns, err := s.chatTurns(ctx, draft.ID)
	if err != nil || len(turns) != 4 {
		t.Fatalf("turns: %+v, %v", turns, err)
	}
	for i, want := range []struct{ message, reply, native, tool string }{
		{"first", "Claude reply", "c-new", claude}, {"second", "Claude reply", "c-c-new", claude},
		{"third", "Codex reply", "x-new", codex}, {"fourth", "Codex reply", "x-new", codex},
	} {
		turn := turns[i]
		if turn.Message == nil || turn.Message.Text != want.message || turn.Reply != want.reply || string(turn.Native) != want.native || turn.ToolID != want.tool || turn.ToolType != strings.TrimPrefix(want.tool, "builtin-") || !turn.Result {
			t.Fatalf("turn %d: %+v", i+1, turn)
		}
	}
	// The times of a tool step come from the recorded output events of the turn.
	step := turns[2].Steps[0]
	started, err1 := time.Parse(time.RFC3339Nano, step.Started)
	ended, err2 := time.Parse(time.RFC3339Nano, step.Ended)
	if err1 != nil || err2 != nil || ended.Sub(started) < 250*time.Millisecond {
		t.Fatalf("the times of the command: %+v", step)
	}
	// A page before a turn has the turns before it.
	if page, err := s.chatTurnPage(ctx, draft.ID, "", 0); err != nil || len(page.Turns) != 4 || page.More {
		t.Fatalf("the latest page: %+v, %v", page, err)
	}
	if page, err := s.chatTurnPage(ctx, draft.ID, turns[2].Run, 0); err != nil || len(page.Turns) != 2 || page.Turns[1].Number != 2 || page.More {
		t.Fatalf("the page before turn 3: %+v, %v", page, err)
	}
	if _, err := s.chatTurnPage(ctx, draft.ID, "unknown", 0); err == nil {
		t.Fatal("a page before an unknown run")
	}
	// When the tool of the latest turns is off, no turn can resume, and the server offers
	// the handoff prompt.
	settings, err := s.store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	for i := range settings.Tools {
		if settings.Tools[i].ID == codex {
			settings.Tools[i].Enabled = false
		}
	}
	if _, err = s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	if info, err := s.handoffInfo(draft.ID); err != nil || info.Resume != "" || !info.Offer {
		t.Fatalf("the handoff after Codex is off: %+v, %v", info, err)
	}
	// A message that the user wrote keeps the offer, and the prompt goes above it. A
	// removal of the prompt ends the offer.
	message("my next request")
	info, err := s.handoffInfo(draft.ID)
	if err != nil || !info.Offer || !strings.Contains(info.Prompt, "previous chat turn") || strings.Contains(info.Prompt, "terminal") {
		t.Fatalf("the handoff after a written message: %+v, %v", info, err)
	}
	if state, err := s.addHandoff(draft.ID, mustDraft(t, s, draft.ID).Revision); err != nil || state.Draft.Text != info.Prompt+"\n\nmy next request" {
		t.Fatalf("the draft with the prompt: %q, %v", state.Draft.Text, err)
	}
	message("my next request")
	if info, err := s.handoffInfo(draft.ID); err != nil || info.Offer {
		t.Fatalf("the handoff after a removal: %+v, %v", info, err)
	}
	// Existing drafts keep the original prompt and can still remove it.
	legacy := handoffPrompt(draft.ID, info.Folder, false)
	if info.AlternatePrompt != legacy {
		t.Fatalf("missing earlier prompt for sent messages: %+v", info)
	}
	message(legacy + "\n\nolder request")
	if h, err := s.handoffInfo(draft.ID); err != nil || h.Prompt != legacy || h.AlternatePrompt != info.Prompt || h.Offer {
		t.Fatalf("the handoff of an older chat draft: %+v, %v", h, err)
	}
	message("")
	if h, err := s.handoffInfo(draft.ID); err != nil || h.Prompt != info.Prompt || h.AlternatePrompt != legacy || h.Offer {
		t.Fatalf("the handoff after clearing the older draft: %+v, %v", h, err)
	}
	// Both agents receive the message on standard input.
	for file, want := range map[string]string{claudeArgs: "--resume|c-new|\n", codexArgs: "app-server|--stdio|\n"} {
		if got, err := os.ReadFile(file); err != nil || !strings.HasSuffix(string(got), want) {
			t.Fatalf("the arguments in %s: %q, %v", file, got, err)
		}
	}
}

// A chat starts with chat-start and continues with chat-send. Each turn runs without a
// terminal: the status shows that it runs, a stop ends it, and the terminal requests
// reject the chat. The row log of an ended turn has its text, so that search finds it.
func TestChatStartAndSend(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	s, _ := composerServer(t)
	s.sessions = map[history.SessionID]*runningSession{}
	ctx, cancel := context.WithCancel(context.Background())
	s.ctx = ctx
	t.Cleanup(func() { cancel(); s.wg.Wait(); s.jobs.Wait() })
	project, err := s.addProject("Chat project", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hold := filepath.Join(t.TempDir(), "hold")
	claude, _ := standInChatTool(t, s, builtin.ClaudeID,
		"echo '{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":\"c-1\"}'\n"+
			"while [ -e "+hold+" ]; do sleep 0.05; done\n"+
			"echo '{\"type\":\"result\",\"is_error\":false,\"result\":\"The zebra reply\",\"session_id\":\"c-1\"}'\n")
	draft, err := s.prepareProject(ctx, project.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if draft, err = s.savePreparation(&protocol.Configure{Session: draft.ID, Preparation: &protocol.PreparationConfig{Revision: draft.Preparation.Revision, ToolID: claude, Chat: true}}); err != nil {
		t.Fatal(err)
	}
	message := func(text string) int64 {
		latest := mustDraft(t, s, draft.ID)
		state, err := s.composer(draft.ID, &protocol.Draft{Revision: latest.Revision, Text: text, Attachments: []int64{}})
		if err != nil {
			t.Fatal(err)
		}
		return state.Draft.Revision
	}
	// The end of a turn is complete after its row log.
	ended := func() {
		t.Helper()
		for deadline := time.Now().Add(15 * time.Second); s.running(draft.ID) != nil; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("the turn did not end")
			}
		}
		s.wg.Wait()
	}
	first := message("first")
	if _, _, err = s.launchPrepared(ctx, draft.ID, draft.Preparation.Revision, first, protocol.Size{Rows: 24, Cols: 80}, false); err == nil || !strings.Contains(err.Error(), "mode of this draft") {
		t.Fatalf("a terminal start of a chat draft: %v", err)
	}
	if err = os.WriteFile(hold, nil, 0600); err != nil {
		t.Fatal(err)
	}
	detail, err := s.startChatDraft(ctx, &protocol.Start{Session: draft.ID, Revision: draft.Preparation.Revision, Message: first})
	statuses, _ := s.liveStatuses(time.Now())
	if err != nil || detail.Status != protocol.StatusRunning || detail.Run == nil || statuses[draft.ID] != protocol.StatusRunning {
		t.Fatalf("chat-start: %+v, %v", detail, err)
	}
	firstRun := detail.Run.ID
	api := workspaceAPI{s}
	read := func(since int64) *pb.ChatTurns {
		t.Helper()
		page, err := api.ChatTurns(ctx, &pb.ChatTurnsRequest{Session: string(draft.ID), Since: since})
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	live := read(0)
	if len(live.Turns) != 1 || live.Through == 0 || live.Turns[0].Ended != "" {
		t.Fatalf("live page: %v", live)
	}
	os.Remove(hold)
	ended()
	turns, err := s.chatTurns(ctx, draft.ID)
	if err != nil || len(turns) != 1 || turns[0].Run != firstRun || turns[0].Reply != "The zebra reply" || turns[0].Message == nil || turns[0].Message.Text != "first" {
		t.Fatalf("turns: %+v, %v", turns, err)
	}
	final := read(live.Through)
	if final.Through <= live.Through || len(final.Turns) != 1 || final.Turns[0].Ended == "" || final.Turns[0].Reply != "The zebra reply" {
		t.Fatalf("final page: %v", final)
	}
	if unchanged := read(final.Through); len(unchanged.Turns) != 0 || unchanged.Through != final.Through {
		t.Fatalf("unchanged page: %v", unchanged)
	}
	if _, err := s.chatTurnPage(ctx, draft.ID, firstRun, final.Through); err == nil {
		t.Fatal("accepted both a run and a sequence")
	}
	if mustDraft(t, s, draft.ID).Pending {
		t.Fatal("the draft is still pending after the start")
	}
	page, err := s.store.Search(ctx, history.SearchFilter{Query: "zebra", Session: draft.ID}, s.liveRows)
	if err != nil || len(page.Matches) != 1 || !page.Matches[0].Chat || page.Matches[0].Anchor.Run != turns[0].Run {
		t.Fatalf("search: %+v, %v", page, err)
	}
	// A server start builds the row log of a chat turn from its events.
	if err := s.rebuildRows(ctx, history.Run{ID: turns[0].Run, SessionID: draft.ID}); err != nil {
		t.Fatal(err)
	}
	if page, err = s.store.Search(ctx, history.SearchFilter{Query: "zebra", Session: draft.ID}, s.liveRows); err != nil || len(page.Matches) != 1 || page.Matches[0].Anchor.Run != firstRun {
		t.Fatal(page, err)
	}
	current, err := s.store.Session(draft.ID)
	if err != nil {
		t.Fatal(err)
	}
	next := &protocol.Continue{Session: draft.ID, LatestRun: current.Run.ID, Tool: claude, Message: message("second"), Size: protocol.Size{Rows: 24, Cols: 80}}
	if _, _, err = s.prepareContinue(next, false); err == nil || !strings.Contains(err.Error(), "is a chat") {
		t.Fatalf("a new terminal in a chat: %v", err)
	}
	if err = os.WriteFile(hold, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if detail, err = s.sendChat(next); err != nil || detail.Status != protocol.StatusRunning || detail.Run == nil || detail.Run.ID == firstRun {
		t.Fatalf("chat-send: %+v, %v", detail, err)
	}
	if _, err = s.sendChat(next); err == nil {
		t.Fatal("a second chat-send while the turn runs")
	}
	if result, err := s.stopSession(draft.ID, nil); err != nil || !result {
		t.Fatalf("stop: %v, %v", result, err)
	}
	ended()
	if nextPage := read(final.Through); len(nextPage.Turns) != 1 || nextPage.Turns[0].Number != 2 ||
		nextPage.Turns[0].Message.GetText() != "second" || !nextPage.More || nextPage.Through <= final.Through {
		t.Fatalf("only the new turn should follow the first page: %v", nextPage)
	}
	if turns, err = s.chatTurns(ctx, draft.ID); err != nil || len(turns) != 2 || turns[1].Status != history.RunStopped || turns[1].Result {
		t.Fatalf("the stopped turn: %+v, %v", turns, err)
	}
}

// A turn ends when its CLI cannot start. The turn shows the error of the shell and the
// exit status.
func TestChatTurnEndsWhenTheCLICannotStart(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, shell := range []string{"/bin/sh", "/bin/bash", "/bin/zsh"} {
		if _, err := os.Stat(shell); err != nil {
			continue
		}
		t.Run(filepath.Base(shell), func(t *testing.T) {
			t.Setenv("SHELL", shell)
			turn := failedChatTurn(t)
			if turn.Ended == "" || turn.Result || !strings.Contains(turn.Problem, "missing-claude") || !strings.Contains(turn.Problem, "exit status 127") || strings.Contains(turn.Problem, "--output-format") {
				t.Fatalf("turn: %+v", turn)
			}
		})
	}
}

// chat-start and chat-send reply with the error when the process of the turn cannot
// start. Each turn is then a failed run.
func TestChatStartReportsAFailedProcessStart(t *testing.T) {
	shell := filepath.Join(t.TempDir(), "shell")
	if err := os.WriteFile(shell, []byte("#!/missing/interpreter\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", shell)
	s, _ := composerServer(t)
	s.sessions = map[history.SessionID]*runningSession{}
	ctx, cancel := context.WithCancel(context.Background())
	s.ctx = ctx
	t.Cleanup(func() { cancel(); s.wg.Wait(); s.jobs.Wait() })
	project, err := s.addProject("Start project", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	claude, _ := standInChatTool(t, s, builtin.ClaudeID, "")
	draft, err := s.prepareProject(ctx, project.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if draft, err = s.savePreparation(&protocol.Configure{Session: draft.ID, Preparation: &protocol.PreparationConfig{Revision: draft.Preparation.Revision, ToolID: claude, Chat: true}}); err != nil {
		t.Fatal(err)
	}
	state, err := s.composer(draft.ID, &protocol.Draft{Text: "Hello", Attachments: []int64{}})
	if err != nil {
		t.Fatal(err)
	}
	failed := func(request string, err error, runs int) history.RunID {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), shell) {
			t.Fatalf("%s: %v", request, err)
		}
		all, err := s.store.Runs(draft.ID)
		if err != nil || len(all) != runs || all[runs-1].Status != history.RunFailed {
			t.Fatalf("%s: runs %+v, %v", request, all, err)
		}
		for deadline := time.Now().Add(10 * time.Second); s.running(draft.ID) != nil; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s: the failed turn did not end", request)
			}
		}
		return all[runs-1].ID
	}
	_, err = s.startChatDraft(ctx, &protocol.Start{Session: draft.ID, Revision: draft.Preparation.Revision, Message: state.Draft.Revision})
	latest := failed("chat-start", err, 1)
	// The message of the failed start stays pending. The user unlocks it to send it.
	pending := mustDraft(t, s, draft.ID)
	if !pending.Pending {
		t.Fatalf("draft after the failed start: %+v", pending)
	}
	unlocked, err := s.composer(draft.ID, &protocol.Draft{Revision: pending.Revision, Text: pending.Text, Attachments: []int64{}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.sendChat(&protocol.Continue{Session: draft.ID, LatestRun: latest, Tool: claude, Message: unlocked.Draft.Revision})
	failed("chat-send", err, 2)
}

// failedChatTurn runs a chat turn whose CLI does not exist, and returns the turn.
func failedChatTurn(t *testing.T) protocol.ChatTurn {
	t.Helper()
	s, _ := composerServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	s.ctx = ctx
	t.Cleanup(func() { cancel(); s.jobs.Wait() })
	project, err := s.addProject("Missing CLI project", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	claude, _ := standInChatTool(t, s, builtin.ClaudeID, "")
	settings, err := s.store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	for i := range settings.Tools {
		if settings.Tools[i].ID == claude {
			settings.Tools[i].Path = filepath.Join(t.TempDir(), "missing-claude")
		}
	}
	if _, err = s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	draft, err := s.prepareProject(ctx, project.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if draft, err = s.savePreparation(&protocol.Configure{Session: draft.ID, Preparation: &protocol.PreparationConfig{Revision: draft.Preparation.Revision, ToolID: claude, Chat: true}}); err != nil {
		t.Fatal(err)
	}
	state, err := s.composer(draft.ID, &protocol.Draft{Text: "Hello", Attachments: []int64{}})
	if err != nil {
		t.Fatal(err)
	}
	session, run, err := s.launchPrepared(ctx, draft.ID, draft.Preparation.Revision, state.Draft.Revision, protocol.Size{}, true)
	if err != nil {
		t.Fatal(err)
	}
	runTurn(t, s, session, run)
	turns, err := s.chatTurns(ctx, draft.ID)
	if err != nil || len(turns) != 1 {
		t.Fatalf("turns: %+v, %v", turns, err)
	}
	// No turn can resume, so the server offers the handoff prompt.
	if info, err := s.handoffInfo(draft.ID); err != nil || info.Resume != "" || !info.Offer {
		t.Fatalf("the handoff after a turn without an ID: %+v, %v", info, err)
	}
	return turns[0]
}

// A terminal and a chat turn of one plugin build their commands from the arguments and
// the bindings of their own modes. A chat turn starts from the CLI path of the tool, not
// from the terminal command that the draft saved.
func TestChatAndTerminalHaveTheirOwnCommands(t *testing.T) {
	s, _ := composerServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	s.ctx = ctx
	t.Cleanup(func() { cancel(); s.jobs.Wait() })
	project, err := s.addProject("Modes project", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.addPlugin(&pb.PluginAddRequest{Enable: true, Plugin: json.RawMessage(`{
		"apiVersion": 2, "id": "acme/modes", "name": "Acme Modes", "program": "modes",
		"models": {"source": "static", "items": [{"id": "m1", "name": "M1"}]},
		"permissions": [{"id": "auto", "label": "Auto"}],
		"inputs": [{"id": "issue", "label": "Issue"}],
		"terminal": {
			"args": ["--tui"],
			"model": {"args": ["--model", "{model}"]},
			"permissions": {"auto": {"args": ["--approval", "auto"]}},
			"inputs": {"issue": {"args": ["--issue", "{value}"]}},
			"message": {"style": "positional-after-dash"}
		},
		"chat": {
			"args": ["run"],
			"model": {"args": ["-m", "{model}"]},
			"permissions": {"auto": {"args": ["--yes"]}},
			"inputs": {"issue": {"args": ["--ticket={value}"]}},
			"argsSuffix": ["--json"],
			"message": {"style": "flag-equals", "flag": "--print"},
			"resume": ["--resume", "{id}"]
		}
	}`)}); err != nil {
		t.Fatal(err)
	}
	const tool = "plugin-acme/modes"
	settings, err := s.store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	for i := range settings.Tools {
		if settings.Tools[i].ID == tool {
			settings.Tools[i].Path = "/opt/modes"
		}
	}
	if _, err = s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	start := func(chat bool) string {
		t.Helper()
		draft, err := s.prepareProject(ctx, project.ID, "")
		if err != nil {
			t.Fatal(err)
		}
		if draft, err = s.savePreparation(&protocol.Configure{Session: draft.ID, Preparation: &protocol.PreparationConfig{
			Revision: draft.Preparation.Revision, ToolID: tool, Model: "m1", Permission: "auto",
			Inputs: map[plugin.InputID]string{"issue": "QA-1"}, Chat: chat,
		}}); err != nil {
			t.Fatal(err)
		}
		if draft.Preparation.Command != "/opt/modes --tui" {
			t.Fatalf("the draft saved the command %q", draft.Preparation.Command)
		}
		state, err := s.composer(draft.ID, &protocol.Draft{Text: "Hello", Attachments: []int64{}})
		if err != nil {
			t.Fatal(err)
		}
		_, run, err := s.launchPrepared(ctx, draft.ID, draft.Preparation.Revision, state.Draft.Revision, protocol.Size{Rows: 24, Cols: 80}, chat)
		if err != nil {
			t.Fatal(err)
		}
		if (run.Chat != nil) != chat {
			t.Fatalf("the launch of chat=%v has the chat part %+v", chat, run.Chat)
		}
		return run.Command
	}
	if got, want := start(false), `/opt/modes --tui --model m1 --approval auto --issue QA-1 -- "$(cat '`; !strings.HasPrefix(got, want) {
		t.Fatalf("terminal command = %q, want the start %q", got, want)
	}
	if got, want := start(true), `/opt/modes run -m m1 --yes --ticket=QA-1 --json --print="$(cat '`; !strings.HasPrefix(got, want) || !strings.HasSuffix(got, `')"`) {
		t.Fatalf("chat command = %q, want the start %q", got, want)
	}
	// The command preview of a chat draft shows the command of a chat turn.
	request := protocol.Preview{ToolType: "acme/modes", Base: "/opt/modes --tui", Model: "m1", Permission: "auto", Inputs: map[plugin.InputID]string{"issue": "QA-1"}}
	if preview, err := s.previewTool(&request); err != nil || preview.Error != "" || preview.Command != "/opt/modes --tui --model m1 --approval auto --issue QA-1" {
		t.Fatalf("terminal preview = %+v, %v", preview, err)
	}
	request.Chat = true
	if preview, err := s.previewTool(&request); err != nil || preview.Error != "" || preview.Command != "/opt/modes run -m m1 --yes --ticket=QA-1 --json" {
		t.Fatalf("chat preview = %+v, %v", preview, err)
	}
}

// The command preview and the save of a chat draft accept the same choices. The effort of
// Antigravity needs a model in a chat too, as in a terminal.
func TestChatDraftChoicesAgreeWithThePreview(t *testing.T) {
	s, _ := composerServer(t)
	project, err := s.addProject("Effort project", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	agy, _ := standInChatTool(t, s, builtin.AgyID, "")
	draft, err := s.prepareProject(context.Background(), project.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		model string
		ok    bool
	}{{"", false}, {"gemini-4-neon", true}} {
		preview, err := s.previewTool(&protocol.Preview{ToolType: string(builtin.AgyID), Chat: true, Model: c.model, Effort: "high"})
		if err != nil || (preview.Error == "") != c.ok {
			t.Fatalf("model %q: preview %+v, %v", c.model, preview, err)
		}
		saved, err := s.savePreparation(&protocol.Configure{Session: draft.ID, Preparation: &protocol.PreparationConfig{Revision: draft.Preparation.Revision, ToolID: agy, Chat: true, Model: c.model, Effort: "high"}})
		if (err == nil) != c.ok || err != nil && err.Error() != preview.Error {
			t.Fatalf("model %q: save %v, preview %q", c.model, err, preview.Error)
		}
		if err == nil {
			draft = saved
		}
	}
}

// A chat larger than the limit of a Connect message comes in pages. Each page fits, and
// the pages before each other give each turn once.
func TestChatTurnPages(t *testing.T) {
	var turns []protocol.ChatTurn
	for i := range 300 {
		turns = append(turns, protocol.ChatTurn{Number: i + 1, Run: history.RunID(fmt.Sprint("run-", i+1)), Steps: []protocol.ChatStep{}, Reply: strings.Repeat("r", 64<<10), Result: true})
	}
	if size := jsonSize(turns); size <= 16<<20 {
		t.Fatalf("the fixture has only %d bytes", size)
	}
	next, pages := 301, 0
	for rest := turns; ; pages++ {
		page := pageTurns(rest)
		if size := jsonSize(page); size > chatPageSize {
			t.Fatalf("page %d has %d bytes", pages+1, size)
		}
		for i := len(page.Turns) - 1; i >= 0; i-- {
			if next--; page.Turns[i].Number != next || len(page.Turns[i].Reply) != 64<<10 {
				t.Fatalf("page %d: turn %d, not %d", pages+1, page.Turns[i].Number, next)
			}
		}
		rest = rest[:len(rest)-len(page.Turns)]
		if page.More != (len(rest) > 0) {
			t.Fatalf("page %d: more is %v with %d turns left", pages+1, page.More, len(rest))
		}
		if !page.More {
			break
		}
	}
	if next != 1 || pages < 4 {
		t.Fatalf("the pages end at turn %d after %d pages", next, pages+1)
	}

	// A turn larger than its limit keeps its latest steps, and its reply is cut.
	large := protocol.ChatTurn{Number: 1, Run: "run-1", Reply: strings.Repeat("r", 200000)}
	for i := range 3000 {
		large.Steps = append(large.Steps, protocol.ChatStep{Kind: protocol.ChatTool, Name: "Shell", Input: fmt.Sprint("step ", i), Output: strings.Repeat("o", 4000), Done: true})
	}
	page := pageTurns([]protocol.ChatTurn{large})
	turn := page.Turns[0]
	if size := jsonSize(turn); size > chatTurnSize || turn.Omitted == 0 || turn.Omitted+len(turn.Steps) != 3000 || turn.Steps[len(turn.Steps)-1].Input != "step 2999" || len(turn.Reply) > chatReply+10 {
		t.Fatalf("the large turn: %d bytes, %d steps, %d left out, a reply of %d bytes", size, len(turn.Steps), turn.Omitted, len(turn.Reply))
	}

	// The limit holds also for a turn with many long denials and the largest message.
	// The turn keeps its first denials and counts the others.
	denied := protocol.ChatTurn{Number: 1, Run: "run-1", Message: &protocol.SentMessage{Text: strings.Repeat("m", 64<<10)}, Reply: strings.Repeat("r", 200000), Problem: strings.Repeat("p", chatProblem), Steps: large.Steps}
	for i := range 4000 {
		denied.Denials = append(denied.Denials, fmt.Sprint(i, " ", strings.Repeat("d", 303)))
	}
	turn = fitTurn(denied)
	if size := jsonSize(turn); size > chatTurnSize || len(turn.Denials) != chatDenials+1 || turn.Denials[chatDenials] != "3900 more" || !strings.HasPrefix(turn.Denials[0], "0 ") || len(turn.Denials[0]) > chatInputText+10 {
		t.Fatalf("the turn with denials: %d bytes, %d denials, the last %q", size, len(turn.Denials), turn.Denials[len(turn.Denials)-1])
	}
	if len(denied.Denials) != 4000 || len(denied.Denials[0]) != 305 {
		t.Fatal("fitTurn changed the turn that it got")
	}
}

func mustDraft(t *testing.T, s *Server, id history.SessionID) protocol.Draft {
	t.Helper()
	state, err := s.composer(id, nil)
	if err != nil {
		t.Fatal(err)
	}
	return state.Draft
}

func (s *Server) chatTurns(ctx context.Context, sid history.SessionID) ([]protocol.ChatTurn, error) {
	page, err := s.chatTurnPage(ctx, sid, "", 0)
	return page.Turns, err
}

func pageTurns(turns []protocol.ChatTurn) protocol.ChatTurns {
	var p protocol.ChatTurns
	var size int
	for _, t := range slices.Backward(turns) {
		if !addTurn(&p, &size, t) {
			break
		}
	}
	slices.Reverse(p.Turns)
	p.More = len(turns) > len(p.Turns)
	return p
}

// A live view can stop between parts of a line. A fork there must never use
// the cached reply, the result of the call, or the later send confirmation.
func TestChatReplayAndFork(t *testing.T) {
	s, _ := composerServer(t)
	ctx := context.Background()
	dir := t.TempDir()
	project, err := s.addProject("Project", dir)
	if err != nil {
		t.Fatal(err)
	}
	se, err := s.store.CreatePreparation("Chat", dir, project.ID, history.Preparation{Chat: true, ToolID: "builtin-claude", ToolName: "Claude Code", ToolType: "claude", Command: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := s.store.NewChatRun(se.ID, history.ChatPrint, "builtin-claude", "Claude Code", history.Choices{Model: "opus"})
	if err != nil {
		t.Fatal(err)
	}
	r := &runningSession{id: se.ID, chat: true}
	s.sessions = map[history.SessionID]*runningSession{se.ID: r}
	add := func(k history.EventKind, line string) int64 {
		t.Helper()
		e, err := s.store.Append(se.ID, run.ID, k, []byte(line), "")
		if err != nil {
			t.Fatal(err)
		}
		return e.Seq
	}
	add(history.EventStart, `{"chat":"print","toolId":"builtin-claude"}`)
	pending, err := s.store.SaveChatDraft(se.ID, run.ID, 0, []byte(`{"text":"Try","pending":true,"attachments":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	add(history.EventStdout, `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"a","name":"Read","input":{"file_path":"a.go"}}]}}`+"\n")
	cutoff := add(history.EventStdout, `{"type":"user","message":`)
	get := func() protocol.ChatTurn {
		t.Helper()
		page, err := s.chatTurnPage(ctx, se.ID, "", 0)
		if err != nil || len(page.Turns) != 1 {
			t.Fatal(page, err)
		}
		return page.Turns[0]
	}
	live := get()
	if len(live.Steps) != 1 || live.Steps[0].Done || live.Message == nil || live.Message.Confirmed || r.replay == nil || r.replay.after != cutoff {
		t.Fatal(live)
	}
	first := r.replay
	earlier, err := s.store.RunRecord(se.ID, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	add(history.EventStderr, "diagnostic\n")
	add(history.EventStdout, `{"content":[{"type":"tool_result","tool_use_id":"a","is_error":true,"content":"denied"}]}}`+"\n")
	refresh, err := s.chatTurnPage(ctx, se.ID, "", cutoff)
	if err != nil || refresh.Through <= cutoff || len(refresh.Turns) != 1 || refresh.More {
		t.Fatal(refresh, err)
	}
	if next := refresh.Turns[0]; r.replay != first || len(next.Steps) != 1 || !next.Steps[0].Done || live.Steps[0].Done {
		t.Fatal(live, next)
	}
	// Another view started a read at cutoff and reaches the shared parser later.
	var older protocol.ChatTurn
	if err = s.readResult(ctx, earlier, nil, &older); err != nil || len(older.Steps) != 1 || older.Steps[0].Done || r.replay != first || first.after != refresh.Through {
		t.Fatal("overlapping reads crossed the sequence boundary", older, err)
	}
	if _, err = s.store.SaveLatestDraft(se.ID, pending, []byte(`{"text":"","pending":false,"attachments":[]}`)); err != nil {
		t.Fatal(err)
	}
	add(history.EventStdout, `{"type":"result","session_id":"session-one","result":"later reply","permission_denials":[{"tool_use_id":"a","tool_name":"Read"},{"tool_use_id":"missing","tool_name":"Read"}]}`+"\n")
	run.Status, run.Ended = history.RunExited, history.Now()
	if err = s.store.SaveRun(run); err != nil {
		t.Fatal(err)
	}
	delete(s.sessions, se.ID)
	for range 2 {
		turn := get()
		if turn.Reply != "later reply" || turn.Native != "session-one" || turn.Message == nil || !turn.Message.Confirmed || turn.Choices.Model != "opus" || len(turn.Denials) != 2 {
			t.Fatal(turn)
		}
	}
	result, err := s.store.Query(ctx, "SELECT position,step_position FROM chat_denials ORDER BY position")
	if err != nil || len(result.Rows) != 2 || result.Rows[0][1] != int64(0) || result.Rows[1][1] != nil {
		t.Fatal(result, err)
	}
	inherited, err := s.sessionHistory(se, "source/", cutoff)
	if err != nil || len(inherited.Terminals) != 1 || len(inherited.Messages) != 1 || inherited.Messages[0].Confirmed {
		t.Fatal(inherited, err)
	}
	terminal := inherited.Terminals[0]
	if !terminal.Cut || !strings.Contains(terminal.Text, "a.go") || strings.Contains(terminal.Text, "later reply") || strings.Contains(terminal.Text, "denied") {
		t.Fatal(terminal)
	}
}

// Cursor validation and the byte limit apply before earlier recordings are parsed.
func TestChatPageStopsBeforeOldRecordings(t *testing.T) {
	s, _ := composerServer(t)
	ctx := context.Background()
	dir := t.TempDir()
	project, err := s.addProject("Project", dir)
	if err != nil {
		t.Fatal(err)
	}
	se, err := s.store.CreatePreparation("Chat", dir, project.ID, history.Preparation{Chat: true, Command: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []history.RunID
	for i := range 20 {
		run, err := s.store.NewChatRun(se.ID, history.ChatPrint, "test", "Test", history.Choices{})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, run.ID)
		if _, err = s.store.Append(se.ID, run.ID, history.EventStart, []byte(`{"chat":"print"}`), ""); err != nil {
			t.Fatal(err)
		}
		run.Status = history.RunExited
		if err = s.store.SaveRun(run); err != nil {
			t.Fatal(err)
		}
		if i < 10 {
			continue
		}
		record, err := s.store.RunRecord(se.ID, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		steps := make([]history.ChatStep, 100)
		for j := range steps {
			steps[j] = history.ChatStep{Kind: history.ChatText, Text: strings.Repeat("x", chatStepText)}
		}
		if err = s.store.SaveChatResult(record, history.ChatResult{Steps: steps}, nil); err != nil {
			t.Fatal(err)
		}
	}
	page, err := s.chatTurnPage(ctx, se.ID, "", 0)
	if err != nil || !page.More || len(page.Turns) != 1 || page.Turns[0].Number != 20 || page.Turns[0].Run != ids[19] || page.Through == 0 {
		t.Fatal(len(page.Turns), err)
	}
	if _, err = s.chatTurnPage(ctx, se.ID, "", -1); err == nil {
		t.Fatal("accepted a negative since")
	}
	unchanged, err := s.chatTurnPage(ctx, se.ID, "", page.Through)
	if err != nil || !unchanged.More || len(unchanged.Turns) != 0 || unchanged.Through != page.Through {
		t.Fatal(unchanged, err)
	}
	// The new run has no start event yet. Its zero sequence must not hide it.
	starting, err := s.store.NewChatRun(se.ID, history.ChatPrint, "test", "Test", history.Choices{})
	if err != nil {
		t.Fatal(err)
	}
	refresh, err := s.chatTurnPage(ctx, se.ID, "", page.Through)
	if err != nil || !refresh.More || refresh.Through != 0 || len(refresh.Turns) != 1 || refresh.Turns[0].Run != starting.ID || refresh.Turns[0].Number != 21 {
		t.Fatal(refresh, err)
	}
	count, err := s.store.Query(ctx, "SELECT count(*) FROM chat_turns WHERE parser_version IS NULL")
	if err != nil || count.Rows[0][0] != int64(11) {
		t.Fatal(count, err)
	}
	page, err = s.chatTurnPage(ctx, se.ID, ids[3], 0)
	if err != nil || page.More || len(page.Turns) != 3 || page.Turns[2].Run != ids[2] || page.Through != 0 {
		t.Fatal(len(page.Turns), err)
	}
	count, err = s.store.Query(ctx, "SELECT count(*) FROM chat_turns WHERE parser_version IS NULL")
	if err != nil || count.Rows[0][0] != int64(8) {
		t.Fatal(count, err)
	}
}
