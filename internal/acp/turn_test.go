package acp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
)

// fakeAgent answers the requests of the client. Each scenario changes one part:
//   - "full" offers resume, additional directories, and the config options model and
//     thought_level, and session modes in place of a mode option. Its prompt sends a
//     thought, a tool call that needs a permission, a file read request, and a text.
//   - "load" can resume only with session/load, and it replays an update.
//   - "missing" rejects session/resume as an unknown method. "denied" requires
//     authentication instead. Both advertise session/load. "missing-only" does not.
//   - "bare" offers no capabilities and no choices.
//   - "auth" fails session/new.
//   - "version" answers with another protocol version.
//   - "exit" ends after initialize.
func fakeAgent(scenario string, input io.Reader, output io.Writer) {
	in := bufio.NewReader(input)
	write := func(v any) {
		data, _ := json.Marshal(v)
		output.Write(append(data, '\n'))
	}
	answer := func(id json.RawMessage, result any) {
		write(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	update := func(u map[string]any) {
		write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "s-1", "update": u}})
	}
	options := []map[string]any{
		{"id": "model", "category": "model", "type": "select", "currentValue": "fast", "options": []map[string]any{
			{"value": "fast", "name": "Fast"},
			{"group": "more", "name": "More", "options": []map[string]any{{"value": "deep", "name": "Deep"}}},
		}},
		{"id": "effort", "category": "thought_level", "type": "select", "currentValue": "low", "options": []map[string]any{{"value": "low"}, {"value": "high"}}},
	}
	for {
		line, err := in.ReadBytes('\n')
		if err != nil {
			return
		}
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		json.Unmarshal(line, &m)
		switch m.Method {
		case "initialize":
			caps := map[string]any{}
			version := 1
			switch scenario {
			case "full":
				caps = map[string]any{"sessionCapabilities": map[string]any{"resume": map[string]any{}, "additionalDirectories": map[string]any{}}}
			case "load":
				caps = map[string]any{"loadSession": true}
			case "missing", "denied", "missing-only":
				caps = map[string]any{"loadSession": scenario != "missing-only", "sessionCapabilities": map[string]any{"resume": map[string]any{}}}
			case "version":
				version = 2
			}
			answer(m.ID, map[string]any{"protocolVersion": version, "agentCapabilities": caps})
			if scenario == "exit" {
				return
			}
		case "session/new", "session/resume":
			if scenario == "missing" || scenario == "missing-only" {
				write(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32601, "message": "Method not found"}})
				continue
			}
			if scenario == "auth" || scenario == "denied" {
				write(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32000, "message": "Authentication required"}})
				continue
			}
			result := map[string]any{"sessionId": "s-1"}
			if scenario == "full" {
				result["configOptions"] = options
				result["modes"] = map[string]any{"currentModeId": "ask", "availableModes": []map[string]any{{"id": "ask"}, {"id": "auto"}}}
			}
			answer(m.ID, result)
		case "session/load":
			update(map[string]any{"sessionUpdate": "user_message_chunk", "content": map[string]any{"type": "text", "text": "earlier"}})
			answer(m.ID, nil)
		case "session/set_config_option":
			answer(m.ID, map[string]any{"configOptions": options})
		case "session/set_mode":
			answer(m.ID, nil)
		case "session/prompt":
			update(map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": "Look first."}})
			if scenario == "full" {
				update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1", "title": "rm x", "kind": "execute", "status": "pending"})
				write(map[string]any{"jsonrpc": "2.0", "id": "p1", "method": "session/request_permission", "params": map[string]any{
					"sessionId": "s-1", "toolCall": map[string]any{"toolCallId": "t1"},
					"options": []map[string]any{{"optionId": "yes", "kind": "allow_once"}, {"optionId": "no", "kind": "reject_once"}},
				}})
				in.ReadBytes('\n')
				write(map[string]any{"jsonrpc": "2.0", "id": 7, "method": "fs/read_text_file", "params": map[string]any{"sessionId": "s-1", "path": "/x"}})
				in.ReadBytes('\n')
			}
			update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "Done."}})
			answer(m.ID, map[string]any{"stopReason": "end_turn"})
		}
	}
}

// run runs a turn with the fake agent in this process, over pipes. It returns the
// messages that the client sent, by method or by ID.
func run(t *testing.T, scenario string, turn Turn) (map[string]map[string]any, error) {
	t.Helper()
	if turn.Message == "" {
		turn.Message = "Hi"
	}
	agentIn, clientOut, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	clientIn, agentOut, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, f := range []*os.File{agentIn, clientOut, clientIn, agentOut} {
			f.Close()
		}
	})
	var mu sync.Mutex
	messages := map[string]map[string]any{}
	client := NewClient(func(line []byte) error {
		var m map[string]any
		if err := json.Unmarshal(line, &m); err != nil {
			t.Errorf("a sent line is not JSON: %q", line)
		}
		key, _ := m["method"].(string)
		if key == "" {
			key = fmt.Sprint(m["id"])
		}
		mu.Lock()
		messages[key] = m
		mu.Unlock()
		_, err := clientOut.Write(append(line, '\n'))
		return err
	})
	go func() {
		fakeAgent(scenario, agentIn, agentOut)
		agentOut.Close()
	}()
	read := make(chan struct{})
	go func() {
		defer close(read)
		reader := bufio.NewReader(clientIn)
		for {
			line, err := reader.ReadBytes('\n')
			if len(line) > 0 {
				client.Receive(line)
				if state := client.Snapshot(); state != nil && len(state.Requests) > 0 {
					req := state.Requests[0]
					if !req.Allow || client.Respond(req.ID, turn.Message == "Allow") != nil || client.Respond(req.ID, true) == nil {
						t.Error("invalid permission decision")
					}
				}
			}
			if err != nil {
				client.End()
				return
			}
		}
	}()
	err = client.Turn(turn, "test", nil, nil)
	clientOut.Close()
	<-read
	mu.Lock()
	defer mu.Unlock()
	return messages, err
}

func params(m map[string]any) map[string]any {
	p, _ := m["params"].(map[string]any)
	return p
}

// A new session gets the handoff folder as an additional directory and the choices. A
// mode without a mode option is a session mode. The user rejects the permission
// request once, and it offers no file reads.
func TestTurnSetsTheChoicesAndRejectsPermissions(t *testing.T) {
	messages, err := run(t, "full", Turn{Folder: "/data/handoff", Model: "deep", Effort: "high", Mode: "auto", Message: "Fix it"})
	if err != nil {
		t.Fatal(err)
	}
	if dirs := params(messages["session/new"])["additionalDirectories"]; fmt.Sprint(dirs) != "[/data/handoff]" {
		t.Fatalf("additional directories = %v", dirs)
	}
	// The client sets the model first, then the effort.
	if p := params(messages["session/set_config_option"]); p["configId"] != "effort" || p["value"] != "high" {
		t.Fatalf("the last config option = %v", p)
	}
	if p := params(messages["session/set_mode"]); p["modeId"] != "auto" || p["sessionId"] != "s-1" {
		t.Fatalf("set_mode = %v", p)
	}
	if p := params(messages["session/prompt"]); fmt.Sprint(p["prompt"]) != "[map[text:Fix it type:text]]" {
		t.Fatalf("prompt = %v", p)
	}
	if r := fmt.Sprint(messages["p1"]["result"]); r != "map[outcome:map[optionId:no outcome:selected]]" {
		t.Fatalf("the answer to the permission request = %v", r)
	}
	if e := fmt.Sprint(messages["7"]["error"]); !strings.Contains(e, "-32601") {
		t.Fatalf("the answer to the file read = %v", e)
	}
}

// A choice that is the current value sends no request.
func TestTurnKeepsACurrentValue(t *testing.T) {
	messages, err := run(t, "full", Turn{Model: "fast"})
	if err != nil || messages["session/set_config_option"] != nil {
		t.Fatalf("%v\n%v", err, messages)
	}
}

// A turn resumes with session/resume, or else with session/load. An agent that can do
// neither fails the turn before the prompt.
func TestTurnResumes(t *testing.T) {
	for scenario, method := range map[string]string{"full": "session/resume", "load": "session/load", "missing": "session/load"} {
		messages, err := run(t, scenario, Turn{Resume: "s-1", Folder: "/data/handoff"})
		if err != nil {
			t.Fatalf("%s: %v", scenario, err)
		}
		if p := params(messages[method]); p["sessionId"] != "s-1" || p["additionalDirectories"] != nil || messages["session/new"] != nil {
			t.Fatalf("%s: %v", scenario, messages)
		}
		if scenario == "missing" && params(messages["session/resume"])["sessionId"] != "s-1" {
			t.Fatalf("expected a resume before load: %v", messages)
		}
		if p := params(messages["session/prompt"]); p["sessionId"] != "s-1" {
			t.Fatalf("%s: prompt = %v", scenario, p)
		}
	}
	for _, scenario := range []string{"missing-only", "denied"} {
		messages, err := run(t, scenario, Turn{Resume: "s-1"})
		if err == nil || messages["session/resume"] == nil || messages["session/load"] != nil || messages["session/prompt"] != nil {
			t.Fatalf("%s: %v\n%v", scenario, err, messages)
		}
	}
	messages, err := run(t, "bare", Turn{Resume: "s-1"})
	if err == nil || !strings.Contains(err.Error(), "cannot resume") || messages["session/prompt"] != nil {
		t.Fatalf("a resume without the capability: %v\n%v", err, messages)
	}
}

// A choice that the agent does not offer fails the turn before the prompt, and the error
// names the values that it offers.
func TestTurnRejectsAChoiceThatTheAgentLacks(t *testing.T) {
	for _, c := range []struct {
		scenario string
		turn     Turn
		want     string
	}{
		{"full", Turn{Model: "huge"}, `no model "huge"; it offers fast, deep`},
		{"full", Turn{Mode: "plan"}, `no permission mode "plan"; it offers ask, auto`},
		{"bare", Turn{Effort: "high"}, "offers no thinking effort choice"},
	} {
		messages, err := run(t, c.scenario, c.turn)
		if err == nil || !strings.Contains(err.Error(), c.want) || messages["session/prompt"] != nil {
			t.Fatalf("%+v: %v\n%v", c.turn, err, messages)
		}
	}
}

// An error of the agent, another protocol version, or an agent that ends early fails the
// turn.
func TestTurnFailures(t *testing.T) {
	for scenario, want := range map[string]string{
		"auth":    "session/new failed: Authentication required",
		"version": "ACP version 2",
		"exit":    "ended before it answered session/new",
	} {
		if _, err := run(t, scenario, Turn{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v", scenario, err)
		}
	}
}

func TestAllowOnce(t *testing.T) {
	messages, err := run(t, "full", Turn{Message: "Allow"})
	if err != nil || fmt.Sprint(messages["p1"]["result"]) != "map[outcome:map[optionId:yes outcome:selected]]" {
		t.Fatalf("approval: %v, %v", messages["p1"], err)
	}
}

func TestNativePrompt(t *testing.T) {
	turn := Turn{Message: "Check", Files: []File{
		{Reference: "'a'", MediaType: "image/png", Data: []byte{1, 2}},
		{Reference: "'b'", MediaType: "audio/wav", Data: []byte{3, 4}},
		{Reference: "'c'", Path: "/a b", MediaType: "text/plain", Data: []byte("abc")},
		{Reference: "'d'", Path: "/binary", Data: []byte{0xff}},
	}}
	var caps capabilities
	encoded := func() string { data, _ := json.Marshal(caps.blocks(turn)); return string(data) }
	if got := encoded(); got != `[{"text":"Check\n\n'a'\n'b'\n'c'\n'd'","type":"text"}]` {
		t.Fatal(got)
	}
	caps.Prompt.Image, caps.Prompt.Audio, caps.Prompt.EmbeddedContext = true, true, true
	for _, want := range []string{`"data":"AQI=","mimeType":"image/png","type":"image"`, `"data":"AwQ=","mimeType":"audio/wav","type":"audio"`, `"text":"abc","uri":"file:///a%20b"`, `"blob":"/w=="`} {
		if got := encoded(); !strings.Contains(got, want) {
			t.Fatalf("%s missing %s", got, want)
		}
	}
}

func TestLiveChoicesAndCommands(t *testing.T) {
	var client *Client
	var changes []string
	client = NewClient(func(line []byte) error {
		var msg incoming
		json.Unmarshal(line, &msg)
		switch msg.Method {
		case "session/set_config_option":
			changes = append(changes, string(msg.Params))
			client.Receive(fmt.Appendf(nil, `{"jsonrpc":"2.0","id":%s,"result":{}}`, msg.ID))
		case "session/prompt":
			client.Receive(fmt.Appendf(nil, `{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}`, msg.ID))
		default:
			t.Fatalf("unexpected request: %s", line)
		}
		return nil
	})
	client.SessionID = "one"
	client.Receive([]byte(`{"method":"session/update","params":{"sessionId":"one","update":{"sessionUpdate":"config_option_update","configOptions":[{"id":"fast","type":"boolean","currentValue":false},{"id":"window","type":"select","currentValue":"short","options":[{"group":"test","options":[{"value":"long","name":"Long"}]}]}]}}}`))
	client.Receive([]byte(`{"method":"session/update","params":{"sessionId":"one","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"check","input":{"hint":"files"}}]}}}`))
	client.Receive([]byte(`{"method":"session/update","params":{"sessionId":"another","update":{"sessionUpdate":"available_commands_update","availableCommands":[]}}}`))
	a := client.Snapshot()
	if len(a.Commands) != 1 || a.Commands[0].Hint != "files" || len(a.Options) != 2 || a.Options[1].Values[0].Name != "Long" {
		t.Fatalf("unexpected options: %+v", a)
	}
	if err := client.Turn(Turn{Config: map[string]string{"window": "long", "fast": "true"}}, "test", nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(changes) != 2 || !strings.Contains(changes[0], `"value":true`) || !strings.Contains(changes[1], `"value":"long"`) {
		t.Fatal(changes)
	}
	if err := client.Turn(Turn{Config: map[string]string{"fast": "sometimes"}}, "test", nil, nil); err == nil {
		t.Fatal("sent an invalid option")
	}
}

func TestPendingPermissionsOverlap(t *testing.T) {
	c := NewClient(func([]byte) error { return nil })
	c.SessionID, c.prompt = "session", "1"
	request := func(id int) {
		c.Receive(fmt.Appendf(nil, `{"jsonrpc":"2.0","id":%d,"method":"session/request_permission","params":{"sessionId":"session","toolCall":{"toolCallId":"test"},"options":[{"optionId":"no","kind":"reject_once"}]}}`, id))
	}
	request(1)
	first := c.Pending()
	request(2)
	if first == "" || c.Pending() != first || len(c.Snapshot().Requests) != 2 {
		t.Fatal("overlapping requests must share a wait")
	}
	for i, p := range c.Snapshot().Requests {
		if c.Pending() != first {
			t.Fatalf("lost wait before answer %d", i)
		}
		if err := c.Respond(p.ID, false); err != nil {
			t.Fatal(err)
		}
	}
	if c.Pending() != "" {
		t.Fatal("still waiting after both answers")
	}
	request(3)
	if next := c.Pending(); next == "" || next == first {
		t.Fatal("a new request must start a new wait")
	}
}
