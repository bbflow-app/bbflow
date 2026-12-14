package client

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/instance"
	"bbflow/internal/protocol"
	"github.com/gorilla/websocket"
	"google.golang.org/protobuf/proto"
)

func TestMenuQuitIsBoundToItsServerInstance(t *testing.T) {
	for _, expectedID := range []string{"current", "previous"} {
		t.Run(expectedID, func(t *testing.T) {
			target, received := fixtureServer(t, "bbflow/other", nil, fixtureMessage{Type: "result", Result: json.RawMessage(`{"stopping":true}`)})
			expected, err := instance.Read(target.Dir)
			if err != nil {
				t.Fatal(err)
			}
			expected.Instance = expectedID
			err = StopInstance(expected)
			message := receiveRequest(t, received)
			if expectedID == "previous" {
				if !errors.Is(err, ErrServerVerification) || message.Type != "" {
					t.Fatalf("stale menu sent shutdown: %v %+v", err, message)
				}
			} else if err != nil || message.Request == nil || message.Request.Instance != expectedID {
				t.Fatalf("menu quit: %v %+v", err, message)
			}
		})
	}
	if err := StopInstance(protocol.ServerInfo{}); err == nil {
		t.Fatal("accepted an unbound menu quit")
	}
}

func TestMenuQuitDoesNotRereadConnectionFile(t *testing.T) {
	for _, change := range []string{"missing", "malformed", "replacement", "removed-directory"} {
		t.Run(change, func(t *testing.T) {
			target, received := fixtureServer(t, "bbflow/other", nil, fixtureMessage{Type: "result", Result: json.RawMessage(`{"stopping":true}`)})
			expected, err := instance.Read(target.Dir)
			if err != nil {
				t.Fatal(err)
			}
			switch change {
			case "missing":
				err = instance.Remove(target.Dir)
			case "malformed":
				err = os.WriteFile(filepath.Join(target.Dir, "server.json"), []byte("{"), 0600)
			case "replacement":
				other, _ := fixtureServer(t, "bbflow/other", nil, fixtureMessage{})
				var replacement protocol.ServerInfo
				replacement, err = instance.Read(other.Dir)
				if err == nil {
					replacement.DataDir, replacement.Instance = target.Dir, "replacement"
					err = instance.Publish(replacement)
				}
			case "removed-directory":
				err = os.RemoveAll(target.Dir)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = StopInstance(expected); err != nil {
				t.Fatal(err)
			}
			message := receiveRequest(t, received)
			if message.Request == nil || message.Request.Operation != "stop" || message.Request.Instance != expected.Instance || message.Request.Protocol != expected.Protocol {
				t.Fatalf("menu lost its original server: %+v", message)
			}
		})
	}
}

func fixtureServer(t *testing.T, version string, change func(*fixtureMessage), reply fixtureMessage) (Target, <-chan fixtureMessage) {
	t.Helper()
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	info := protocol.ServerInfo{Protocol: version, Instance: "current", DataDir: directory}
	received := make(chan fixtureMessage, 1)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if version == protocol.Version || version == "bbflow/70" || version == "bbflow/69" {
			if r.URL.Path == "/client-config" {
				greetingInfo := info
				greeting := fixtureMessage{Type: "server", Server: &greetingInfo}
				if change != nil {
					change(&greeting)
					received <- fixtureMessage{}
				}
				if greeting.Type != "server" {
					greeting.Server = nil
				}
				json.NewEncoder(w).Encode(greeting.Server)
				return
			}
			if r.URL.Path != rpc.WorkspaceServiceStopProcedure {
				t.Errorf("unexpected %s", r.URL.Path)
				http.NotFound(w, r)
				return
			}
			data, _ := io.ReadAll(r.Body)
			var req pb.StopRequest
			if err := proto.Unmarshal(data, &req); err != nil {
				t.Error(err)
			}
			received <- fixtureMessage{Type: "request", Request: &fixtureRequest{Protocol: r.Header.Get(protocol.ProtocolHeader), Operation: "stop", Instance: req.Instance}}
			w.Header().Set("Content-Type", "application/proto")
			data, _ = proto.Marshal(&pb.StopResult{Stopping: true})
			w.Write(data)
			return
		}
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		greetingInfo := info
		greeting := fixtureMessage{Type: "server", Server: &greetingInfo}
		if change != nil {
			change(&greeting)
		}
		conn.WriteJSON(greeting)
		conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		var message fixtureMessage
		if conn.ReadJSON(&message) == nil {
			conn.WriteJSON(reply)
		}
		received <- message
	}))
	info.Port = server.Listener.Addr().(*net.TCPAddr).Port
	server.Start()
	t.Cleanup(server.Close)
	if err = instance.Publish(info); err != nil {
		t.Fatal(err)
	}
	return Target{Dir: directory}, received
}

func receiveRequest(t *testing.T, received <-chan fixtureMessage) fixtureMessage {
	t.Helper()
	select {
	case message := <-received:
		return message
	case <-time.After(4 * time.Second):
		t.Fatal("connection was not closed")
		return fixtureMessage{}
	}
}

func TestClientsVerifyGreetingBeforeSendingOperation(t *testing.T) {
	for name, operation := range map[string]func(Target) error{
		"query": func(target Target) error {
			_, err := Call(target, rpc.WorkspaceServiceClient.Query, &pb.QueryRequest{Sql: "SELECT 1"})
			return err
		},
		"stop": Target.Stop,
		"menu-quit": func(target Target) error {
			info, err := instance.Read(target.Dir)
			if err != nil {
				return err
			}
			return StopInstance(info)
		},
	} {
		t.Run(name, func(t *testing.T) {
			for _, mismatch := range []string{"directory", "instance", "port", "pid", "protocol", "empty-protocol", "missing-server", "message-type"} {
				t.Run(mismatch, func(t *testing.T) {
					target, received := fixtureServer(t, protocol.Version, func(greeting *fixtureMessage) {
						switch mismatch {
						case "directory":
							greeting.Server.DataDir = filepath.Join(greeting.Server.DataDir, "other")
						case "instance":
							greeting.Server.Instance = "replacement"
						case "port":
							greeting.Server.Port++
						case "pid":
							greeting.Server.PID++
						case "protocol":
							greeting.Server.Protocol = "unsupported"
						case "empty-protocol":
							greeting.Server.Protocol = ""
						case "missing-server":
							greeting.Server = nil
						case "message-type":
							greeting.Type = "result"
						}
					}, fixtureMessage{})
					if err := operation(target); err == nil {
						t.Fatal("accepted mismatched greeting")
					}
					if message := receiveRequest(t, received); message.Type != "" {
						t.Fatalf("sent an operation before verifying identity: %+v", message)
					}
				})
			}
		})
	}
}

func TestQueryAndHealthRequireCurrentProtocol(t *testing.T) {
	for _, health := range []bool{false, true} {
		target, received := fixtureServer(t, "bbflow/other", nil, fixtureMessage{})
		var err error
		if health {
			_, err = target.Health()
		} else {
			_, err = Call(target, rpc.WorkspaceServiceClient.Query, &pb.QueryRequest{Sql: "SELECT 1"})
		}
		if err == nil {
			t.Fatalf("health=%t accepted another protocol version", health)
		}
		if message := receiveRequest(t, received); message.Type != "" {
			t.Fatalf("sent an operation with an unsupported protocol: %+v", message)
		}
	}
}

func TestEarlierConnectServerOnlyAcceptsLifecycleCommands(t *testing.T) {
	target, _ := fixtureServer(t, "bbflow/70", nil, fixtureMessage{})
	if info, err := target.Identify(); err != nil || info.Protocol != "bbflow/70" {
		t.Fatal(info, err)
	}
	if _, err := Call(target, rpc.WorkspaceServiceClient.ProjectList, &pb.ProjectListRequest{}); !errors.Is(err, ErrServerVerification) {
		t.Fatal("expected a protocol mismatch before project lookup", err)
	}
}

func TestStopUsesVerifiedServerProtocol(t *testing.T) {
	for _, version := range []string{protocol.Version, "bbflow/70", "bbflow/69", "bbflow/other"} {
		t.Run(version, func(t *testing.T) {
			target, received := fixtureServer(t, version, nil, fixtureMessage{Type: "result", Result: json.RawMessage(`{"stopping":true}`)})
			if err := target.Stop(); err != nil {
				t.Fatal(err)
			}
			message := receiveRequest(t, received)
			if message.Type != "request" || message.Request == nil || message.Request.Operation != "stop" || message.Request.Protocol != version || message.Request.Instance != "current" {
				t.Fatalf("shutdown did not use the verified greeting: %+v", message)
			}
		})
	}
}

func TestStopRequiresAcknowledgement(t *testing.T) {
	for _, reply := range []fixtureMessage{
		{Type: "error", Error: "shutdown refused"},
		{Type: "session"},
		{Type: "result"},
		{Type: "result", Result: json.RawMessage(`{"stopping":false}`)},
	} {
		target, _ := fixtureServer(t, "bbflow/other", nil, reply)
		if err := target.Stop(); err == nil {
			t.Fatalf("accepted shutdown reply: %+v", reply)
		}
	}
}

type fixtureRequest struct{ Protocol, Operation, Instance string }
type fixtureMessage struct {
	Type    string               `json:"type"`
	Error   string               `json:"error,omitempty"`
	Server  *protocol.ServerInfo `json:"server,omitempty"`
	Request *fixtureRequest      `json:"request,omitempty"`
	Result  json.RawMessage      `json:"result,omitempty"`
}
