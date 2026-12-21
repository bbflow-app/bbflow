package server

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/plugin/builtin"
	"bbflow/internal/protocol"
	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"google.golang.org/protobuf/proto"
)

func testRPC(t *testing.T, s *Server, remote bool) (rpc.WorkspaceServiceClient, func() (context.Context, context.CancelFunc)) {
	t.Helper()
	s.ctx, s.cancel = context.WithCancel(t.Context())
	s.info.Instance = fixtureInstance
	ts := httptest.NewServer(s.rpcHandler(func(*http.Request) bool { return !remote }))
	t.Cleanup(ts.Close)
	s.info.Port = ts.Listener.Addr().(*net.TCPAddr).Port
	t.Cleanup(s.cancel)
	c := rpc.NewWorkspaceServiceClient(connect.NewClient(connecthttp.NewTransport(ts.Client(), ts.URL, connecthttp.WithReadMaxBytes(protocol.MaxMessage))))
	return c, func() (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithTimeout(t.Context(), requestLimit)
		ctx, info := connect.NewClientContext(ctx)
		info.RequestHeader().Set(protocol.ProtocolHeader, protocol.Version)
		info.RequestHeader().Set(protocol.InstanceHeader, s.info.Instance)
		if remote {
			info.RequestHeader().Set("Origin", "https://"+strings.TrimPrefix(ts.URL, "http://"))
			info.RequestHeader().Set(loginHeader, "user@example.com")
			s.remote.mu.Lock()
			s.remote.host = strings.TrimPrefix(ts.URL, "http://")
			s.remote.mu.Unlock()
		}
		return ctx, cancel
	}
}

func slowUsage(t *testing.T) (s *Server, pid string) {
	t.Helper()
	pid = filepath.Join(t.TempDir(), "pid")
	agy := usageScript(t, "agy", "echo $$ > '"+pid+"'\nexec sleep 30\n")
	return usageServer(t, map[string]string{string(builtin.AgyID): agy}, string(builtin.AgyID)), pid
}

// waitProcess waits until the process of the file starts, or until it ends.
func waitProcess(t *testing.T, pid string, running bool) {
	t.Helper()
	deadline := time.Now().Add(requestLimit)
	for time.Now().Before(deadline) {
		data, _ := os.ReadFile(pid)
		if id, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
			if (syscall.Kill(id, 0) == nil) == running {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the usage check did not reach running=%v", running)
}

func TestRPCConcurrentCancellation(t *testing.T) {
	t.Parallel()
	for _, stop := range []bool{false, true} {
		s, pid := slowUsage(t)
		client, open := testRPC(t, s, false)
		ctx, cancel := open()
		done := make(chan error, 1)
		go func() {
			_, err := client.ToolUsage(ctx, &pb.ToolUsageRequest{ToolType: string(builtin.AgyID), Refresh: true})
			done <- err
		}()
		waitProcess(t, pid, true)
		read, finish := open()
		if _, err := client.SettingsGet(read, &pb.SettingsGetRequest{}); err != nil {
			t.Fatal(err)
		}
		finish()
		if stop {
			s.cancel()
		} else {
			cancel()
		}
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("canceled call succeeded")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("call did not stop")
		}
		cancel()
		waitProcess(t, pid, false)
	}
}

func revealServer(t *testing.T, reveal func(context.Context, string) error) (*Server, *pb.WorkspaceRevealRequest) {
	t.Helper()
	s := diffServer(t)
	s.reveal = reveal
	workspace := t.TempDir()
	writeFiles(t, workspace, map[string]string{"notes.md": "# Notes\n"})
	id := diffSession(t, s, workspace)
	return s, &pb.WorkspaceRevealRequest{Session: string(id), Diff: bridge.ToDiffRequest(protocol.DiffRequest{Path: "notes.md"})}
}

func TestRPCRecoversPanic(t *testing.T) {
	s, req := revealServer(t, func(context.Context, string) error { panic("fixture panic") })
	client, open := testRPC(t, s, false)
	ctx, cancel := open()
	defer cancel()
	_, err := client.WorkspaceReveal(ctx, req)
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeInternal || strings.Contains(err.Error(), "fixture panic") {
		t.Fatal(err)
	}
	ctx, cancel = open()
	defer cancel()
	if _, err = client.SettingsGet(ctx, &pb.SettingsGetRequest{}); err != nil {
		t.Fatal(err)
	}
}

func TestRemoteSaveReturnsReplyBeforeRevocation(t *testing.T) {
	const host, login = "my-mac.example.ts.net", "user@example.com"
	s, _ := composerServer(t)
	settings, err := s.store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	settings.RemoteOn, settings.RemoteHost, settings.RemoteLogin = true, host, login
	if settings, err = s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	s.remote.saved(settings, nil)

	client, open := testRPC(t, s, true)
	ctx, cancel := open()
	defer cancel()
	settings.RemoteOn = false
	input := bridge.ToSettings(settings)
	reply, err := client.SettingsSave(ctx, &pb.SettingsSaveRequest{Settings: input})
	if err != nil || reply.RemoteOn {
		t.Fatal(reply, err)
	}
	ctx, cancel = open()
	defer cancel()
	if _, err = client.SettingsGet(ctx, &pb.SettingsGetRequest{}); err == nil {
		t.Fatal("remote read after revocation")
	}
}

func TestGetServerInfoChecksOriginWithoutIdentityHeaders(t *testing.T) {
	s, _ := composerServer(t)
	s.ctx = t.Context()
	s.info.Protocol = protocol.Version
	handler := s.rpcHandler(func(*http.Request) bool { return true })
	for _, origin := range []string{"http://other.test", "http://localhost:1234"} {
		req := httptest.NewRequest(http.MethodPost, "http://localhost:1234"+rpc.WorkspaceServiceGetServerInfoProcedure, nil)
		req.Header.Set("Content-Type", "application/proto")
		req.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if origin == "http://other.test" {
			if w.Code != http.StatusForbidden {
				t.Fatalf("foreign origin: HTTP %d", w.Code)
			}
			continue
		}
		var info pb.ServerInfo
		if w.Code != http.StatusOK || proto.Unmarshal(w.Body.Bytes(), &info) != nil || bridge.FromServerInfo(&info) != s.info {
			t.Fatalf("greeting: HTTP %d, %v", w.Code, &info)
		}
	}
}

// Exercise the public JSON endpoint without the generated client. Only a request
// for the expected server from the page's own origin can change the title.
func TestRPCIdentityAndOrigin(t *testing.T) {
	s, id := composerServer(t)
	s.ctx = t.Context()
	handler := s.rpcHandler(func(*http.Request) bool { return true })
	for _, tc := range []struct {
		name, origin, version, instance string
		status                          int
	}{
		{"foreign", "http://other.test", protocol.Version, fixtureInstance, 403},
		{"opaque", "null", protocol.Version, fixtureInstance, 403},
		{"wrong scheme", "https://localhost:1234", protocol.Version, fixtureInstance, 403},
		{"wrong version", "http://localhost:1234", "bbflow/old", fixtureInstance, 409},
		{"replacement", "http://localhost:1234", protocol.Version, "other", 409},
		{"missing instance", "", protocol.Version, "", 409},
		{"browser", "http://localhost:1234", protocol.Version, fixtureInstance, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "http://localhost:1234"+rpc.WorkspaceServiceSessionRenameProcedure,
				strings.NewReader(`{"session":"`+string(id)+`","name":"Updated"}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Connect-Protocol-Version", "1")
			req.Header.Set(protocol.ProtocolHeader, tc.version)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.instance != "" {
				req.Header.Set(protocol.InstanceHeader, tc.instance)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Fatalf("HTTP %d: %s", w.Code, w.Body)
			}
			session, err := s.store.Session(id)
			if err != nil || (session.Title == "Updated") != (tc.status == 200) {
				t.Fatalf("title %q: %v", session.Title, err)
			}
		})
	}
}

func TestRejectOversizedRPC(t *testing.T) {
	s, _ := composerServer(t)
	client, open := testRPC(t, s, false)
	ctx, cancel := open()
	defer cancel()
	_, err := client.PluginCheck(ctx, &pb.PluginCheckRequest{Plugin: make([]byte, protocol.MaxMessage)})
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeResourceExhausted {
		t.Fatalf("oversized request: %v", err)
	}
	ctx, cancel = open()
	defer cancel()
	if _, err := client.SettingsGet(ctx, &pb.SettingsGetRequest{}); err != nil {
		t.Fatal(err)
	}
}

// Revoke access after admission, while Connect still has to read the command.
type revokingBody struct {
	io.ReadCloser
	revoke func()
}

func (b *revokingBody) Read(p []byte) (int, error) {
	if b.revoke != nil {
		b.revoke()
		b.revoke = nil
	}
	return b.ReadCloser.Read(p)
}

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	read, write bool
}

func (w *deadlineRecorder) SetReadDeadline(t time.Time) error {
	if !t.IsZero() && !t.After(time.Now()) {
		w.read = true
	}
	return nil
}
func (w *deadlineRecorder) SetWriteDeadline(t time.Time) error {
	if !t.IsZero() && !t.After(time.Now()) {
		w.write = true
	}
	return nil
}

func TestRemoteRevocationDuringRPCBody(t *testing.T) {
	const host, login = "my-mac.example.ts.net", "user@example.com"
	s, id := composerServer(t)
	s.ctx = t.Context()
	settings, err := s.store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	settings.RemoteOn, settings.RemoteHost, settings.RemoteLogin = true, host, login
	s.remote.saved(settings, nil)
	req := httptest.NewRequest(http.MethodPost, "https://"+host+rpc.WorkspaceServiceSessionRenameProcedure,
		strings.NewReader(`{"session":"`+string(id)+`","name":"Revoked"}`))
	req.Header.Set("Origin", "https://"+host)
	req.Header.Set(loginHeader, login)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	req.Header.Set(protocol.ProtocolHeader, protocol.Version)
	req.Header.Set(protocol.InstanceHeader, s.info.Instance)
	req.Body = &revokingBody{ReadCloser: req.Body, revoke: func() {
		settings.RemoteOn = false
		settings.Revision++
		s.remote.saved(settings, nil)
	}}
	w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	s.rpcHandler(func(*http.Request) bool { return false }).ServeHTTP(w, req)
	if !w.read || !w.write || w.Code == http.StatusOK {
		t.Fatalf("read=%t write=%t code=%d", w.read, w.write, w.Code)
	}
	session, err := s.store.Session(id)
	if err != nil || session.Title == "Revoked" {
		t.Fatalf("rename after revocation: %q, %v", session.Title, err)
	}
}

func TestUsageReplyWithInvalidUTF8(t *testing.T) {
	kind := string(builtin.AgyID)
	script := usageScript(t, "agy", `printf 'caf\351 \377 bad output\n' >&2
exit 1
`)
	s := usageServer(t, map[string]string{kind: script}, kind)
	client, open := testRPC(t, s, false)
	ctx, cancel := open()
	defer cancel()
	reply, err := client.ToolUsage(ctx, &pb.ToolUsageRequest{ToolType: kind, Refresh: true})
	if err != nil || !strings.Contains(reply.GetError(), "caf\uFFFD \uFFFD bad output") {
		t.Fatalf("usage error %q, RPC error %v", reply.GetError(), err)
	}
}

func TestViewErrorWithInvalidUTF8(t *testing.T) {
	var event pb.Event
	conn := &protocol.Conn{Cancel: func() {}, Write: func(v *pb.Event) error {
		data, err := proto.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err = proto.Unmarshal(data, &event); err != nil {
			t.Fatal(err)
		}
		return nil
	}}
	defer conn.Close()
	viewError(conn, errors.New("failure: \xff"))
	if event.GetError() != "failure: \uFFFD" {
		t.Fatalf("view error %q", event.GetError())
	}
}
