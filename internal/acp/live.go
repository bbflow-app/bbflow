package acp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"bbflow/internal/history"
	"bbflow/internal/protocol"
)

const liveLimit = 1 << 20

// The connection owns these choices and requests. Only the stdout reader
// changes the advertised choices, in wire order.
type live struct {
	session
	commands []protocol.ChatCommand
	requests []permission
	batch    protocol.ChatPermissionID
	prompt   string
	stopping bool
}

type permission struct {
	rpc           json.RawMessage
	view          protocol.ChatPermission
	allow, reject string
}

// Pending identifies a continuous wait, even when several requests overlap.
func (c *Client) Pending() protocol.ChatPermissionID {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended || len(c.requests) == 0 {
		return ""
	}
	return c.batch
}

func (c *Client) Snapshot() *protocol.ChatAgent {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended {
		return nil
	}
	a := &protocol.ChatAgent{Commands: c.commands}
	for _, p := range c.requests {
		a.Requests = append(a.Requests, p.view)
	}
	for _, o := range c.ConfigOptions {
		v := protocol.ChatOption{ID: protocol.ChatOptionID(o.ID), Name: o.Name, Category: o.Category, Current: string(o.CurrentValue)}
		if v.Name == "" {
			v.Name = o.ID
		}
		switch o.Type {
		case "select":
			json.Unmarshal(o.CurrentValue, &v.Current)
			for _, x := range o.Options {
				if x.Value != "" {
					v.Values = append(v.Values, protocol.ChatValue{Value: x.Value, Name: x.Name})
				}
				for _, y := range x.Options {
					v.Values = append(v.Values, protocol.ChatValue{Value: y.Value, Name: y.Name})
				}
			}
		case "boolean":
			v.Values = []protocol.ChatValue{{Value: "true", Name: "On"}, {Value: "false", Name: "Off"}}
		default:
			continue
		}
		if len(v.Values) > 0 {
			a.Options = append(a.Options, v)
		}
	}
	return a
}

func (c *Client) update(raw json.RawMessage) {
	var p struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			Kind          string         `json:"sessionUpdate"`
			ConfigOptions []configOption `json:"configOptions"`
			Commands      []struct {
				Name, Description string
				Input             struct{ Hint string }
			} `json:"availableCommands"`
			Mode string `json:"currentModeId"`
		}
	}
	if !bytes.Contains(raw, []byte("available_commands_update")) && !bytes.Contains(raw, []byte("config_option_update")) && !bytes.Contains(raw, []byte("current_mode_update")) {
		return
	}
	if len(raw) > liveLimit || json.Unmarshal(raw, &p) != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if p.SessionID != c.SessionID || c.SessionID == "" {
		return
	}
	switch p.Update.Kind {
	case "available_commands_update":
		var commands []protocol.ChatCommand
		for _, v := range p.Update.Commands {
			if v.Name != "" && !strings.ContainsAny(v.Name, " \t\r\n") {
				commands = append(commands, protocol.ChatCommand{Name: v.Name, Description: v.Description, Hint: v.Input.Hint})
			}
		}
		c.commands = commands
	case "config_option_update":
		c.ConfigOptions = p.Update.ConfigOptions
	case "current_mode_update":
		options := slices.Clone(c.ConfigOptions)
		for i, o := range options {
			if o.Category == "mode" {
				options[i].CurrentValue, _ = json.Marshal(p.Update.Mode)
			}
		}
		c.ConfigOptions = options
	}
}

// Each button addresses one pending request, even if the agent reuses a JSON-RPC ID.
func (c *Client) answer(m incoming) {
	if m.Method != "session/request_permission" {
		c.write(message{ID: m.ID, Error: &rpcError{Code: -32601, Message: "Method not found: bbflow offers no " + m.Method}})
		return
	}
	var params struct {
		SessionID string
		ToolCall  json.RawMessage
		Options   []struct{ OptionID, Kind string }
	}
	var tool struct{ ToolCallID, Title string }
	p := permission{rpc: m.ID}
	if json.Unmarshal(m.Params, &params) == nil && json.Unmarshal(params.ToolCall, &tool) == nil && tool.ToolCallID != "" {
		seen := map[string]bool{}
		for _, o := range params.Options {
			if o.OptionID == "" || seen[o.OptionID] {
				c.write(p.response(""))
				return
			}
			seen[o.OptionID] = true
			switch o.Kind {
			case "allow_once":
				p.allow = o.OptionID
			case "reject_once":
				p.reject = o.OptionID
			}
		}
	}
	c.mu.Lock()
	active := !c.ended && !c.stopping && c.prompt != "" && params.SessionID == c.SessionID
	if active && len(params.ToolCall) <= 128<<10 && len(c.requests) < 8 && (p.allow != "" || p.reject != "") {
		p.view = protocol.ChatPermission{ID: protocol.ChatPermissionID(history.ID()), Title: tool.Title, Input: string(params.ToolCall), Allow: p.allow != ""}
		if len(c.requests) == 0 {
			c.batch = p.view.ID
		}
		c.requests = append(c.requests, p)
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	c.write(p.response(""))
}

func (p permission) response(id string) message {
	outcome := map[string]string{"outcome": "cancelled"}
	if id != "" {
		outcome = map[string]string{"outcome": "selected", "optionId": id}
	}
	return message{ID: p.rpc, Result: map[string]any{"outcome": outcome}}
}

func (c *Client) Respond(id protocol.ChatPermissionID, allow bool) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	i := slices.IndexFunc(c.requests, func(p permission) bool { return p.view.ID == id })
	if i < 0 || c.ended || c.stopping || c.prompt == "" {
		c.mu.Unlock()
		return errors.New("the permission request is no longer pending")
	}
	p := c.requests[i]
	choice := p.reject
	if allow {
		if p.allow == "" {
			c.mu.Unlock()
			return errors.New("the agent did not offer a one-time approval")
		}
		choice = p.allow
	}
	c.requests = slices.Delete(c.requests, i, i+1)
	c.mu.Unlock()
	return c.sendLocked(p.response(choice))
}

// Cancel prevents a later prompt during setup. It leaves the reader active
// for final tool updates and the agent's response.
func (c *Client) Cancel() {
	c.mu.Lock()
	c.stopping = true
	pending := c.requests
	c.requests = nil
	id, active := c.SessionID, c.prompt != ""
	c.mu.Unlock()
	if !active {
		c.End()
		return
	}
	c.write(message{Method: "session/cancel", Params: map[string]string{"sessionId": id}})
	for _, p := range pending {
		c.write(p.response(""))
	}
}

func (c *Client) set(id, value, name string) error {
	c.mu.Lock()
	options, sid := c.ConfigOptions, c.SessionID
	c.mu.Unlock()
	for _, o := range options {
		if o.ID != id {
			continue
		}
		args := map[string]any{"sessionId": sid, "configId": id, "value": value}
		switch o.Type {
		case "select":
			values := o.values()
			if !slices.Contains(values, value) {
				return fmt.Errorf("the agent has no %s %q; it offers %s", name, value, strings.Join(values, ", "))
			}
			var current string
			if json.Unmarshal(o.CurrentValue, &current) == nil && current == value {
				return nil
			}
		case "boolean":
			if value != "true" && value != "false" {
				return fmt.Errorf("invalid value for %s", id)
			}
			if string(o.CurrentValue) == value {
				return nil
			}
			args["type"], args["value"] = "boolean", value == "true"
		default:
			return fmt.Errorf("unsupported ACP option %q", id)
		}
		_, err := c.call("session/set_config_option", args)
		return err
	}
	return fmt.Errorf("the agent no longer offers %q", id)
}
