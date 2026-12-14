// Package acp is the client side of the Agent Client Protocol (ACP) for chat turns.
// The agent reads and writes JSON-RPC 2.0 messages, one on each line of its standard input
// and output. The caller starts the agent, records each line, passes each line of the
// agent to Receive, and calls End when the output of the agent ends.
package acp

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// protocolVersion is the ACP version that bbflow speaks.
const protocolVersion = 1

// Turn is one chat turn.
type Turn struct {
	// Message is the text of the prompt.
	Message string
	Files   []File
	Config  map[string]string
	// Resume is the ID of the ACP session that the turn continues, or empty for a new
	// session.
	Resume string
	// Folder is the handoff folder that a new session gets as an additional directory,
	// or empty.
	Folder string
	// Model, Effort, and Mode are the values of the session config options of the
	// categories model, thought_level, and mode. An empty value keeps the choice of the
	// agent.
	Model, Effort, Mode string
	// Dir is the working directory of the session.
	Dir string
}

// Client is the client side of the connection to one agent.
type Client struct {
	live
	caps    capabilities
	send    func(line []byte) error
	writeMu sync.Mutex
	mu      sync.Mutex
	next    int
	pending map[string]request
	ended   bool
	end     chan struct{}
}

// NewClient returns a client that writes each line to the agent with send. send gets
// the line without its line end.
func NewClient(send func(line []byte) error) *Client {
	return &Client{send: send, pending: map[string]request{}, end: make(chan struct{})}
}

type request struct {
	method string
	reply  chan response
}

// response is the answer of the agent to a request of the client.
type response struct {
	result json.RawMessage
	err    *rpcError
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	return e.Message
}

// message is a JSON-RPC message.
type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  any             `json:"params,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// incoming is a JSON-RPC message from the agent.
type incoming struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

// Receive handles one line of the agent. It answers a request of the agent, and it passes
// a response to its request. Other lines change nothing.
func (c *Client) Receive(line []byte) {
	var m incoming
	if json.Unmarshal(line, &m) != nil {
		return
	}
	switch {
	case m.Method == "session/update" && len(m.ID) == 0:
		c.update(m.Params)
	case m.Method != "" && len(m.ID) > 0:
		c.answer(m)
	case m.Method == "" && len(m.ID) > 0:
		c.mu.Lock()
		req, ok := c.pending[string(m.ID)]
		delete(c.pending, string(m.ID))
		if ok {
			if req.method == "session/prompt" {
				c.prompt = ""
				c.requests = nil
			} else if m.Error == nil {
				m.Error = c.setupResult(req.method, m.Result)
			}
			req.reply <- response{result: m.Result, err: m.Error}
		}
		c.mu.Unlock()
	}
}

// Apply setup responses before reading any subsequent session updates.
// The caller holds mu. Bound the live data that goes to every view.
func (c *Client) setupResult(method string, raw json.RawMessage) *rpcError {
	if method == "initialize" {
		return nil
	}
	if len(raw) > liveLimit {
		return &rpcError{Message: "the ACP setup response exceeds 1 MiB"}
	}
	var next session
	if err := json.Unmarshal(raw, &next); err != nil {
		return &rpcError{Message: "invalid session response: " + err.Error()}
	}
	switch method {
	case "session/new":
		c.session = next
	case "session/load", "session/resume":
		next.SessionID = c.SessionID
		c.session = next
	case "session/set_config_option":
		if next.ConfigOptions != nil {
			c.ConfigOptions = next.ConfigOptions
		}
	}
	return nil
}

// ResumeID is empty for agents that can only continue on the current connection.
func (c *Client) ResumeID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.caps.LoadSession || c.caps.SessionCapabilities.Resume != nil {
		return c.SessionID
	}
	return ""
}

func (c *Client) Active() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.ended && !c.stopping
}

// End tells that the output of the agent ended. Each request then fails.
func (c *Client) End() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.ended {
		c.ended = true
		close(c.end)
	}
}

// write sends a message to the agent.
func (c *Client) write(m message) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.sendLocked(m)
}

func (c *Client) sendLocked(m message) error {
	m.JSONRPC = "2.0"
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	c.mu.Lock()
	if c.ended || c.stopping && m.Method != "" && m.Method != "session/cancel" {
		c.mu.Unlock()
		return errors.New("the connection stopped")
	}
	if m.Method == "session/prompt" {
		c.prompt = string(m.ID)
	}
	c.mu.Unlock()
	return c.send(data)
}

// call sends a request and waits for its response.
func (c *Client) call(method string, params any) (json.RawMessage, error) {
	return c.request(method, params, nil)
}

// request sends a request and waits for its response. sent, when it is not nil, runs
// after the write of the request, with its error.
func (c *Client) request(method string, params any, sent func(error)) (json.RawMessage, error) {
	c.mu.Lock()
	if c.ended {
		c.mu.Unlock()
		return nil, fmt.Errorf("the agent ended before it answered %s", method)
	}
	c.next++
	id := strconv.Itoa(c.next)
	reply := make(chan response, 1)
	c.pending[id] = request{method: method, reply: reply}
	c.mu.Unlock()
	err := c.write(message{ID: json.RawMessage(id), Method: method, Params: params})
	if sent != nil {
		sent(err)
	}
	if err != nil {
		return nil, fmt.Errorf("send %s: %w", method, err)
	}
	var r response
	select {
	case r = <-reply:
	case <-c.end:
		// An agent may exit immediately after writing the result.
		select {
		case r = <-reply:
		default:
			return nil, fmt.Errorf("the agent ended before it answered %s", method)
		}
	}
	if r.err != nil {
		return nil, fmt.Errorf("%s failed: %w", method, r.err)
	}
	return r.result, nil
}

// capabilities are the agent capabilities that a turn uses.
type capabilities struct {
	Prompt              struct{ Image, Audio, EmbeddedContext bool } `json:"promptCapabilities"`
	LoadSession         bool                                         `json:"loadSession"`
	SessionCapabilities struct {
		Resume                *struct{} `json:"resume"`
		AdditionalDirectories *struct{} `json:"additionalDirectories"`
	} `json:"sessionCapabilities"`
}

// session is the result of session/new, session/resume, and session/load.
type session struct {
	SessionID     string         `json:"sessionId"`
	ConfigOptions []configOption `json:"configOptions"`
	Modes         *struct {
		AvailableModes []struct {
			ID string `json:"id"`
		} `json:"availableModes"`
	} `json:"modes"`
}

// configOption is a session config option. A select option lists its values, or groups
// of values.
type configOption struct {
	Name         string          `json:"name"`
	ID           string          `json:"id"`
	Category     string          `json:"category"`
	Type         string          `json:"type"`
	CurrentValue json.RawMessage `json:"currentValue"`
	Options      []struct {
		Name    string
		Value   string `json:"value"`
		Options []struct {
			Name  string
			Value string `json:"value"`
		} `json:"options"`
	} `json:"options"`
}

// values lists the values of a select option.
func (o configOption) values() []string {
	var values []string
	for _, option := range o.Options {
		if option.Value != "" {
			values = append(values, option.Value)
		}
		for _, grouped := range option.Options {
			values = append(values, grouped.Value)
		}
	}
	return values
}

// open negotiates the connection once. The stdout reader applies responses
// and changes to the session in the order in which the agent sent them.
func (c *Client) open(turn Turn, version string) error {
	result, err := c.call("initialize", map[string]any{
		"protocolVersion": protocolVersion,
		"clientCapabilities": map[string]any{
			"fs":       map[string]bool{"readTextFile": false, "writeTextFile": false},
			"terminal": false,
			"session":  map[string]any{"configOptions": map[string]any{"boolean": struct{}{}}},
		},
		"clientInfo": map[string]string{"name": "bbflow", "version": version},
	})
	if err != nil {
		return err
	}
	var init struct {
		ProtocolVersion   int          `json:"protocolVersion"`
		AgentCapabilities capabilities `json:"agentCapabilities"`
	}
	if err = json.Unmarshal(result, &init); err != nil {
		return fmt.Errorf("read the answer to initialize: %w", err)
	}
	if init.ProtocolVersion != protocolVersion {
		return fmt.Errorf("the agent speaks ACP version %d; bbflow speaks version %d", init.ProtocolVersion, protocolVersion)
	}
	caps := init.AgentCapabilities
	c.mu.Lock()
	c.caps = caps
	c.SessionID = turn.Resume
	c.mu.Unlock()
	params := map[string]any{"cwd": turn.Dir, "mcpServers": []any{}}
	method := "session/new"
	switch {
	case turn.Resume == "":
		if turn.Folder != "" && caps.SessionCapabilities.AdditionalDirectories != nil {
			params["additionalDirectories"] = []string{turn.Folder}
		}
	case caps.SessionCapabilities.Resume != nil:
		method, params["sessionId"] = "session/resume", turn.Resume
	case caps.LoadSession:
		method, params["sessionId"] = "session/load", turn.Resume
	default:
		return errors.New("the agent cannot resume a session")
	}
	_, err = c.call(method, params)
	// Some agents advertise resume even when their ACP library disables it.
	if method == "session/resume" && caps.LoadSession {
		if failure, ok := errors.AsType[*rpcError](err); ok && failure.Code == -32601 {
			method = "session/load"
			_, err = c.call(method, params)
		}
	}
	if err != nil {
		return err
	}
	if c.current().SessionID == "" {
		return fmt.Errorf("the answer to %s has no session ID", method)
	}
	return nil
}

func (c *Client) current() session {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.session
}

// Turn runs one prompt at a time. The callbacks bracket the only write
// that can deliver the draft to the agent.
func (c *Client) Turn(turn Turn, version string, before func() error, sent func(error)) error {
	if c.current().SessionID == "" {
		if err := c.open(turn, version); err != nil {
			return err
		}
	}
	for _, choice := range []struct{ category, value, name string }{
		{"model", turn.Model, "model"}, {"thought_level", turn.Effort, "thinking effort"}, {"mode", turn.Mode, "permission mode"},
	} {
		if choice.value != "" {
			if err := c.choose(choice.category, choice.value, choice.name); err != nil {
				return err
			}
		}
	}
	// Respect the agent's order and recheck dependent options after each change.
	applied := 0
	for _, o := range c.current().ConfigOptions {
		if value, ok := turn.Config[o.ID]; ok {
			if err := c.set(o.ID, value, o.Name); err != nil {
				return err
			}
			applied++
		}
	}
	if applied != len(turn.Config) {
		return errors.New("the agent no longer offers the selected options")
	}
	params := map[string]any{"sessionId": c.current().SessionID, "prompt": c.caps.blocks(turn)}
	if !c.Active() {
		return errors.New("the connection stopped")
	}
	if before != nil {
		if err := before(); err != nil {
			return err
		}
	}
	result, err := c.request("session/prompt", params, sent)
	if err != nil {
		return err
	}
	var response struct{ StopReason string }
	if json.Unmarshal(result, &response) != nil || response.StopReason == "" {
		return errors.New("the agent returned no stop reason")
	}
	return nil
}

func (c *Client) choose(category, value, name string) error {
	s := c.current()
	for _, option := range s.ConfigOptions {
		if (option.Category == category || option.Category == "" && option.ID == category) && option.Type == "select" {
			return c.set(option.ID, value, name)
		}
	}
	if category == "mode" && s.Modes != nil {
		var modes []string
		for _, mode := range s.Modes.AvailableModes {
			modes = append(modes, mode.ID)
		}
		if !slices.Contains(modes, value) {
			return fmt.Errorf("the agent has no %s %q; it offers %s", name, value, strings.Join(modes, ", "))
		}
		_, err := c.call("session/set_mode", map[string]string{"sessionId": s.SessionID, "modeId": value})
		return err
	}
	return fmt.Errorf("the agent offers no %s choice over ACP", name)
}
