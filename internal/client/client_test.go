package client

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/instance"
	"bbflow/internal/protocol"
	"google.golang.org/protobuf/proto"
)

func TestMenuQuitIsBoundToItsServerInstance(t *testing.T) {
	for _, expectedID := range []string{"current", "previous"} {
		t.Run(expectedID, func(t *testing.T) {
			var reply *pb.StopResult
			if expectedID == "current" {
				reply = &pb.StopResult{Stopping: true}
			}
			target := fixtureServer(t, protocol.Version, nil, reply)
			expected, err := instance.Read(target.Dir)
			if err != nil {
				t.Fatal(err)
			}
			expected.Instance = expectedID
			err = StopInstance(expected)
			if expectedID == "previous" {
				if !errors.Is(err, ErrServerVerification) {
					t.Fatalf("stale menu quit: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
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
			target := fixtureServer(t, protocol.Version, nil, &pb.StopResult{Stopping: true})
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
				other := fixtureServer(t, protocol.Version, nil, nil)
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
		})
	}
}

// The server expects one Stop call if reply is set and no RPC otherwise.
func fixtureServer(t *testing.T, version string, change func(*protocol.ServerInfo), reply *pb.StopResult) Target {
	t.Helper()
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	info := protocol.ServerInfo{Protocol: version, Instance: "current", DataDir: directory}
	stops := 0
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == rpc.WorkspaceServiceGetServerInfoProcedure {
			if r.Header.Get(protocol.InstanceHeader) != "" || r.Header.Get(protocol.ProtocolHeader) != "" {
				t.Error("sent identity headers before verification")
			}
			greeting := info
			if change != nil {
				change(&greeting)
			}
			data, err := proto.Marshal(bridge.ToServerInfo(greeting))
			if err != nil {
				t.Error(err)
			}
			w.Header().Set("Content-Type", "application/proto")
			w.Write(data)
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != rpc.WorkspaceServiceStopProcedure || reply == nil {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		stops++
		data, err := io.ReadAll(r.Body)
		var req pb.StopRequest
		if err != nil || proto.Unmarshal(data, &req) != nil || req.Instance != info.Instance ||
			r.Header.Get(protocol.InstanceHeader) != info.Instance || r.Header.Get(protocol.ProtocolHeader) != version {
			t.Errorf("invalid shutdown request: %v, headers: %v", &req, r.Header)
		}
		w.Header().Set("Content-Type", "application/proto")
		data, err = proto.Marshal(reply)
		if err != nil {
			t.Error(err)
		}
		w.Write(data)
	}))
	info.Port = server.Listener.Addr().(*net.TCPAddr).Port
	server.Start()
	t.Cleanup(func() {
		server.Close()
		if reply != nil && stops != 1 {
			t.Errorf("got %d Stop calls, want 1", stops)
		}
	})
	if err = instance.Publish(info); err != nil {
		t.Fatal(err)
	}
	return Target{Dir: directory}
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
			for _, mismatch := range []string{"directory", "instance", "port", "pid", "protocol", "empty-protocol", "empty-greeting"} {
				t.Run(mismatch, func(t *testing.T) {
					target := fixtureServer(t, protocol.Version, func(greeting *protocol.ServerInfo) {
						switch mismatch {
						case "directory":
							greeting.DataDir = filepath.Join(greeting.DataDir, "other")
						case "instance":
							greeting.Instance = "replacement"
						case "port":
							greeting.Port++
						case "pid":
							greeting.PID++
						case "protocol":
							greeting.Protocol = "unsupported"
						case "empty-protocol":
							greeting.Protocol = ""
						case "empty-greeting":
							*greeting = protocol.ServerInfo{}
						}
					}, nil)
					if err := operation(target); err == nil {
						t.Fatal("accepted mismatched greeting")
					}
				})
			}
		})
	}
}

func TestQueryAndHealthRequireCurrentProtocol(t *testing.T) {
	for _, health := range []bool{false, true} {
		target := fixtureServer(t, "bbflow/88", nil, nil)
		var err error
		if health {
			_, err = target.Health()
		} else {
			_, err = Call(target, rpc.WorkspaceServiceClient.Query, &pb.QueryRequest{Sql: "SELECT 1"})
		}
		if err == nil {
			t.Fatalf("health=%t accepted another protocol version", health)
		}
	}
}

// A server without GetServerInfo cannot prove its identity, so no command stops it.
func TestStopRejectsServerWithoutGetServerInfo(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	info := protocol.ServerInfo{Protocol: "bbflow/84", Instance: "current", DataDir: directory, Port: server.Listener.Addr().(*net.TCPAddr).Port}
	if err = instance.Publish(info); err != nil {
		t.Fatal(err)
	}
	if err = (Target{Dir: directory}).Stop(); !errors.Is(err, ErrServerVerification) {
		t.Fatal(err)
	}
}

func TestOtherProtocolServerOnlyAcceptsLifecycleCommands(t *testing.T) {
	target := fixtureServer(t, "bbflow/88", nil, nil)
	if info, err := target.Identify(); err != nil || info.Protocol != "bbflow/88" {
		t.Fatal(info, err)
	}
	if _, err := Call(target, rpc.WorkspaceServiceClient.ProjectList, &pb.ProjectListRequest{}); !errors.Is(err, ErrServerVerification) {
		t.Fatal("expected a protocol mismatch before project lookup", err)
	}
}

func TestStopUsesVerifiedServerProtocol(t *testing.T) {
	for _, version := range []string{protocol.Version, "bbflow/88", "bbflow/999"} {
		t.Run(version, func(t *testing.T) {
			target := fixtureServer(t, version, nil, &pb.StopResult{Stopping: true})
			if err := target.Stop(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestStopRequiresAcknowledgement(t *testing.T) {
	target := fixtureServer(t, protocol.Version, nil, &pb.StopResult{Stopping: false})
	if err := target.Stop(); err == nil {
		t.Fatal("accepted shutdown without an acknowledgement")
	}
}

func TestStopDoesNotRedialAfterGreeting(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	info := protocol.ServerInfo{Protocol: protocol.Version, Instance: "current", DataDir: dir}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != rpc.WorkspaceServiceGetServerInfoProcedure {
			t.Errorf("sent %s on a new connection", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Connection", "close")
		w.Header().Set("Content-Type", "application/proto")
		data, err := proto.Marshal(bridge.ToServerInfo(info))
		if err != nil {
			t.Error(err)
		}
		w.Write(data)
	}))
	info.Port = server.Listener.Addr().(*net.TCPAddr).Port
	server.Start()
	defer server.Close()
	if err := StopInstance(info); err == nil || errors.Is(err, ErrServerVerification) {
		t.Fatalf("expected a failed Stop after successful verification, got %v", err)
	}
}
