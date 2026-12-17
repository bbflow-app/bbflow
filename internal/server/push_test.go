package server

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	pb "bbflow/internal/gen/bbflow/v1"
	"bbflow/internal/history"
	"bbflow/internal/protocol"
	agent "bbflow/internal/runtime"
)

type pushTransport struct {
	mu     sync.Mutex
	err    error
	status int
	tokens []string
	bodies [][]byte
}

func (p *pushTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return nil, p.err
	}
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	p.bodies = append(p.bodies, data)
	p.tokens = append(p.tokens, r.Header.Get("Authorization"))
	return &http.Response{StatusCode: p.status, Body: http.NoBody, Header: make(http.Header)}, nil
}

func pushFixture(t *testing.T) (*Server, *pushTransport, *pb.PushSubscribeRequest) {
	t.Helper()
	s, _ := composerServer(t)
	s.ctx = t.Context()
	s.info.Port = 4321
	transport := &pushTransport{status: http.StatusCreated}
	s.push.transport = transport
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	encode := base64.RawURLEncoding.EncodeToString
	return s, transport, &pb.PushSubscribeRequest{Endpoint: "https://web.push.apple.com/synthetic", Auth: encode(make([]byte, 16)), P256Dh: encode(key.PublicKey().Bytes())}
}

func TestPushControls(t *testing.T) {
	s, transport, req := pushFixture(t)
	client, open := testRPC(t, s, false)
	ctx, cancel := open()
	defer cancel()
	key, err := client.PushKey(ctx, &pb.PushKeyRequest{})
	if err != nil || key.PublicKey == "" {
		t.Fatal(key, err)
	}
	endpoint := &pb.PushEndpoint{Endpoint: req.Endpoint}
	if _, err = client.PushTest(ctx, endpoint); err == nil {
		t.Fatal("test with notifications off")
	}
	for range 2 {
		if state, err := client.PushSubscribe(ctx, req); err != nil || !state.Enabled {
			t.Fatal(state, err)
		}
		if state, err := client.PushStatus(ctx, endpoint); err != nil || !state.Enabled {
			t.Fatal(state, err)
		}
		if result, err := client.PushTest(ctx, endpoint); err != nil || !result.Accepted {
			t.Fatal(result, err)
		}
	}
	if len(transport.tokens) != 2 || !strings.HasPrefix(transport.tokens[0], "vapid t=") || !strings.HasSuffix(transport.tokens[0], "k="+key.PublicKey) || transport.tokens[0] != transport.tokens[1] {
		t.Fatal("wrong VAPID token")
	}
	if bytes.Equal(transport.bodies[0], transport.bodies[1]) || bytes.Contains(transport.bodies[0], []byte("Test notification")) {
		t.Fatal("missing payload encryption")
	}
	transport.status = http.StatusServiceUnavailable
	if _, err := client.PushTest(ctx, endpoint); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatal(err)
	}
	if state, err := client.PushStatus(ctx, endpoint); err != nil || !state.Enabled {
		t.Fatal(state, err)
	}
	transport.status = http.StatusGone
	if _, err := client.PushTest(ctx, endpoint); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatal(err)
	}
	if state, err := client.PushStatus(ctx, endpoint); err != nil || state.Enabled {
		t.Fatal(state, err)
	}
	if _, err := client.PushSubscribe(ctx, req); err != nil {
		t.Fatal(err)
	}
	if state, err := client.PushUnsubscribe(ctx, endpoint); err != nil || state.Enabled {
		t.Fatal(state, err)
	}
	if _, err := client.PushTest(ctx, endpoint); err == nil || len(transport.tokens) != 4 {
		t.Fatal("test sent after unsubscribe")
	}
	for _, url := range []string{"http://web.push.apple.com/test", "https://localhost/private", "https://web.push.apple.com@localhost/path", "https://fcm.googleapis.com:1234/test"} {
		req.Endpoint = url
		if _, err := client.PushSubscribe(ctx, req); err == nil {
			t.Fatal("accepted invalid push service")
		}
	}
}

func TestPushUnseenTurn(t *testing.T) {
	s, transport, req := pushFixture(t)
	if err := s.store.Subscribe(history.PushSubscription{Host: "localhost:4321", Endpoint: req.Endpoint, Auth: req.Auth, P256dh: req.P256Dh}); err != nil {
		t.Fatal(err)
	}
	api := &workspaceAPI{s}
	r := &runningSession{chat: true}
	s.sessions = map[history.SessionID]*runningSession{"session": r}
	run := history.Run{SessionID: "session", ID: "first", Status: history.RunExited}
	view := func() {
		_, _ = api.ChatViewed(t.Context(), &pb.ChatViewedRequest{Session: "session", Run: string(run.ID)})
	}
	view()
	s.schedulePush(r, run, 0)
	s.jobs.Wait()
	run.ID = "second"
	s.schedulePush(r, run, time.Minute)
	view()
	s.jobs.Wait()
	run.ID, run.Status = "third", history.RunStopped
	s.schedulePush(r, run, 0)
	s.jobs.Wait()
	if len(transport.bodies) != 0 {
		t.Fatal("notified for viewed or stopped turn")
	}
	run.ID, run.Status = "fourth", history.RunFailed
	s.schedulePush(r, run, 0)
	s.jobs.Wait()
	run.ID, run.Status = "fifth", history.RunExited
	s.schedulePush(r, run, 0)
	s.jobs.Wait()
	if len(transport.bodies) != 2 || len(s.pendingPush) != 0 {
		t.Fatal("missing notification or leaked timer")
	}
	run.ID = "sixth"
	s.schedulePush(r, run, 100*time.Millisecond)
	if err := s.store.Unsubscribe(req.Endpoint); err != nil {
		t.Fatal(err)
	}
	s.jobs.Wait()
	if len(transport.bodies) != 2 {
		t.Fatal("notified after unsubscribe")
	}
}

// An actual short process can end between two status snapshots. The server must
// still schedule its notification without a connected browser.
func TestPushAfterChatProcessExit(t *testing.T) {
	s, transport, req := pushFixture(t)
	if err := s.store.Subscribe(history.PushSubscription{Host: "localhost:4321", Endpoint: req.Endpoint, Auth: req.Auth, P256dh: req.P256Dh}); err != nil {
		t.Fatal(err)
	}
	project, err := s.store.CreateProject("Test", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.store.CreatePreparation("Chat", project.Workspace, project.ID, history.Preparation{Chat: true})
	if err != nil {
		t.Fatal(err)
	}
	s.sessions = map[history.SessionID]*runningSession{}
	launch := &agent.Launch{Shell: "/bin/sh", Run: protocol.Run{Command: "exit 0"}, Chat: &agent.Chat{}}
	if err := s.startChat(session, launch, 0); err != nil {
		t.Fatal(err)
	}
	s.wg.Wait()
	s.mu.Lock()
	pending := s.pendingPush[launch.Chat.RunID] != nil
	s.mu.Unlock()
	if !pending {
		t.Fatal("no pending notification after the chat exited")
	}
	api := &workspaceAPI{s}
	_, _ = api.ChatViewed(t.Context(), &pb.ChatViewedRequest{Session: string(session.ID), Run: string(launch.Chat.RunID)})
	s.jobs.Wait()
	if len(transport.bodies) != 0 {
		t.Fatal("sent after the user viewed the turn")
	}
}

func TestPushSendErrors(t *testing.T) {
	s, transport, req := pushFixture(t)
	var logged bytes.Buffer
	writer := log.Writer()
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(writer) })
	p := history.PushSubscription{Endpoint: req.Endpoint, Auth: req.Auth, P256dh: req.P256Dh, Host: "localhost:4321"}
	if err := s.store.Subscribe(p); err != nil {
		t.Fatal(err)
	}
	transport.err = context.DeadlineExceeded
	s.schedulePush(&runningSession{}, history.Run{ID: "timeout", Status: history.RunExited}, 0)
	s.jobs.Wait()
	if !strings.Contains(logged.String(), "timed out") || strings.Contains(logged.String(), "synthetic") {
		t.Fatal(logged.String())
	}
	transport.err = errors.New("transport failure at " + req.Endpoint)
	api := &workspaceAPI{s}
	if _, err := api.PushTest(t.Context(), &pb.PushEndpoint{Endpoint: req.Endpoint}); err == nil || strings.Contains(err.Error(), "synthetic") || strings.Contains(logged.String(), "synthetic") {
		t.Fatal(err, logged.String())
	}
	transport.err = nil
	p.P256dh = "!"
	if err := s.sendPush(t.Context(), p, "Test", "/settings"); err == nil || !strings.Contains(err.Error(), "base64") {
		t.Fatal(err)
	}
}
