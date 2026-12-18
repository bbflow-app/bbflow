package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/protocol"
	"bbflow/internal/testview"
	"github.com/gorilla/websocket"
)

func TestBrowserLaunchAndReconnect(t *testing.T) {
	directory, home := t.TempDir(), t.TempDir()
	workspace := filepath.Join(home, "project with spaces")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	executable, _ := os.Executable()
	// The browser always uses the server's shell, resolved from its PATH.
	bin := t.TempDir()
	if err := os.Symlink("/bin/sh", filepath.Join(bin, "browser-shell")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", "browser-shell")
	t.Setenv("ENV", "")
	t.Setenv("PS1", "BBFLOW_SHELL_PROMPT> ")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	startTestServer(t, directory)
	request := shellStartRequest(t, "~/project with spaces", "Browser fixture", protocol.Size{Rows: 25, Cols: 90})
	conn, err := connectView(testTarget(t), request)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var session testview.Event
	if session, err = conn.Receive(); err != nil || session.Type != "session" || !session.Active {
		t.Fatalf("browser launch: %+v %v", session, err)
	}
	var output string
	for !strings.Contains(output, "BBFLOW_SHELL_PROMPT> ") {
		var message testview.Event
		if message, err = conn.Receive(); err != nil {
			t.Fatal(err)
		}
		if message.Type == "frame" {
			conn.Send(testview.Ack(message.Revision))
		}
		output += string(message.Data)
	}
	launch := fixtureInput(executable, "stream")
	if err = conn.Send(testview.Input(&pb.Keystrokes{Data: launch})); err != nil {
		t.Fatal(err)
	}
	output = ""
	for !strings.Contains(output, "READY") {
		var message testview.Event
		if message, err = conn.Receive(); err != nil {
			t.Fatal(err)
		}
		if message.Type == "frame" {
			conn.Send(testview.Ack(message.Revision))
		}
		output += string(message.Data)
	}
	store := archive(t, directory)
	before, err := store.Session(session.Session)
	if err != nil || before.Run == nil || before.Run.PID == 0 {
		t.Fatalf("missing recorded process: %+v %v", before, err)
	}
	canonical, err := filepath.EvalSymlinks(workspace)
	if err != nil || before.Workspace != canonical {
		t.Fatalf("workspace was not expanded and canonicalized: %q, %v", before.Workspace, err)
	}
	// Composer submissions use the ordinary input stream with an optional receipt.
	input := []byte("\x1b[200~hello café\rsecond line\x1b[201~\r")
	if err = conn.Send(testview.Input(&pb.Keystrokes{Id: "composer-fixture", Data: input})); err != nil {
		t.Fatal(err)
	}
	for {
		var message testview.Event
		if message, err = conn.Receive(); err != nil {
			t.Fatal(err)
		}
		if message.Type == "frame" {
			conn.Send(testview.Ack(message.Revision))
		}
		if message.Type == "input-ack" {
			if message.ID != "composer-fixture" || message.Error != "" {
				t.Fatalf("input receipt: %+v", message)
			}
			break
		}
	}
	evidence, err := store.Query(t.Context(), "SELECT data FROM "+recording(session.Session)+" WHERE kind='input' ORDER BY seq")
	if err != nil || len(evidence.Rows) != 2 || !bytes.Equal(evidence.Rows[0][0].([]byte), launch) || !bytes.Equal(evidence.Rows[1][0].([]byte), input) {
		t.Fatalf("composer input was not recorded once, byte for byte: %+v %v", evidence, err)
	}
	conn.Close()
	waitFor(t, func() bool { return sessionInfos(t, 10)[0].Viewers == 0 })
	resumed := resumeView(t, session.Session)
	waitFor(t, func() bool { return strings.Contains(resumed.text(), "READY") })
	after, err := store.Session(session.Session)
	if err != nil || after.Run.PID != before.Run.PID {
		t.Fatalf("resume changed process: %+v %v", after, err)
	}
	resumed.Write([]byte("q"))
	resumed.wait(t, 19)
	waitFor(t, func() bool { return strings.Contains(resumed.text(), "FINISHED") })
	recorded := recordedOutput(t, store, session.Session)
	if !strings.Contains(recorded, "FINISHED") {
		t.Fatalf("missing durable output: %q", recorded)
	}
}

func TestEmbeddedWebUI(t *testing.T) {
	t.Parallel()
	port := startTestServer(t, t.TempDir())
	address := "127.0.0.1:" + port
	client := &http.Client{Timeout: 3 * time.Second}
	get := func(path, cache string) ([]byte, *http.Response) {
		t.Helper()
		response, err := client.Get("http://" + address + path)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil || response.StatusCode != http.StatusOK || len(data) == 0 {
			t.Fatalf("asset %s: %d %v", path, response.StatusCode, err)
		}
		if response.Header.Get("Cache-Control") != cache || response.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(response.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Fatalf("missing browser protections: %v", response.Header)
		}
		return data, response
	}
	page, _ := get("/", "no-store")
	protected := []string{"/", "/client-config"}
	for ext, contentType := range map[string]string{"css": "text/css", "js": "text/javascript"} {
		path := regexp.MustCompile(`/assets/app-[0-9a-f]{32}\.` + ext).FindString(string(page))
		if path == "" {
			t.Fatalf("missing %s bundle URL", ext)
		}
		protected = append(protected, path)
		data, response := get(path, "private, max-age=31536000, immutable")
		sum := sha256.Sum256(data)
		if path != fmt.Sprintf("/assets/app-%x.%s", sum[:16], ext) {
			t.Errorf("%s does not match the content hash", path)
		}
		if !response.Uncompressed || response.Header.Get("Vary") != "Accept-Encoding" || !strings.HasPrefix(response.Header.Get("Content-Type"), contentType) {
			t.Errorf("%s: expected gzip and %s, got %v", path, contentType, response.Header)
		}
		if ext == "js" && !bytes.Contains(data, []byte(protocol.Version)) {
			t.Fatal("browser protocol differs from server")
		}
	}
	for _, path := range []string{"/manifest.webmanifest", "/push.js", "/assets/favicon.svg", "/assets/apple-touch-icon.png", "/assets/menubar.png", "/assets/licenses.txt", "/client-config"} {
		data, response := get(path, "no-store")
		if path == "/manifest.webmanifest" && (!strings.Contains(response.Header.Get("Content-Type"), "application/manifest+json") || !json.Valid(data)) {
			t.Fatal("invalid web app manifest")
		}
		if path == "/push.js" && !strings.Contains(response.Header.Get("Content-Type"), "javascript") {
			t.Fatal("invalid service worker type")
		}
		if path == "/assets/licenses.txt" {
			for _, notice := range []string{"Copyright (c) 2026 yunsong", "@xterm/xterm", "The Gorilla WebSocket Authors", "The Go Authors", "The Ebitengine Authors", "Apache License"} {
				if !strings.Contains(string(data), notice) {
					t.Fatalf("embedded license notices omit %q", notice)
				}
			}
		}
		if path == "/client-config" {
			var info protocol.ServerInfo
			if json.Unmarshal(data, &info) != nil || info.Protocol != protocol.Version || info.Instance == "" {
				t.Fatal("invalid browser connection information")
			}
		}
	}
	for _, path := range protected {
		request, _ := http.NewRequest("GET", "http://"+address+path, nil)
		request.Host = "foreign.example:" + port
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusForbidden {
			t.Fatalf("foreign host reached %s", path)
		}
	}
	for _, path := range []string{"/assets/", "/assets/vendor/", "/history.sqlite", "/server.json"} {
		response, err := client.Get("http://" + address + path)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusNotFound {
			t.Fatalf("unexpected file exposure at %s: %d", path, response.StatusCode)
		}
	}
}

func TestWebSocketEndpointAndBrowserOrigins(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	port := startTestServer(t, directory)
	address := "127.0.0.1:" + port
	for _, test := range []struct {
		name, host, origin, path string
		status                   int
	}{
		{"CLI", address, "", viewPath, 101},
		{"browser", address, "http://" + address, viewPath, 101},
		{"localhost browser", "localhost:" + port, "http://localhost:" + port, viewPath, 101},
		{"foreign origin", address, "https://example.com", viewPath, 403},
		{"different port", address, "http://127.0.0.1:1", viewPath, 403},
		{"opaque origin", address, "null", viewPath, 403},
		{"foreign host", "example.com:" + port, "http://example.com:" + port, viewPath, 403},
		{"unknown path", address, "", "/other", 404},
	} {
		t.Run(test.name, func(t *testing.T) {
			headers := http.Header{"Host": {test.host}}
			if test.origin != "" {
				headers.Set("Origin", test.origin)
			}
			dialer := viewDialer()
			conn, response, err := dialer.Dial("ws://"+address+test.path, headers)
			if response != nil {
				defer response.Body.Close()
			}
			if conn != nil {
				defer conn.Close()
			}
			if response == nil || response.StatusCode != test.status {
				t.Fatalf("unexpected handshake: %v %v", response, err)
			}
			if test.status != http.StatusSwitchingProtocols {
				if err == nil {
					t.Fatal("upgraded a rejected connection")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			readGreeting(t, conn)
		})
	}
}

const viewPath = rpc.WorkspaceServiceViewProcedure

func viewDialer() *websocket.Dialer {
	return &websocket.Dialer{HandshakeTimeout: time.Second, Subprotocols: []string{"connectrpc.1+json"}}
}

// Use the public Connect JSON subprotocol independently of the Go client.
func readGreeting(t *testing.T, conn *websocket.Conn) protocol.ServerInfo {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err := conn.WriteMessage(websocket.TextMessage, []byte("M[]")); err != nil {
		t.Fatal(err)
	}
	_, meta, err := conn.ReadMessage()
	if err != nil || !bytes.HasPrefix(meta, []byte("M")) {
		t.Fatalf("metadata %q: %v", meta, err)
	}
	_, data, err := conn.ReadMessage()
	var greeting struct{ Server protocol.ServerInfo }
	if err != nil || len(data) < 2 || data[0] != 'B' || json.Unmarshal(data[1:], &greeting) != nil || greeting.Server.Protocol != protocol.Version || greeting.Server.Instance == "" {
		t.Fatalf("greeting %q: %v", data, err)
	}
	return greeting.Server
}

func TestConnectRejectsWrongProtocol(t *testing.T) {
	port := startTestServer(t, t.TempDir())
	conn, _, err := viewDialer().Dial("ws://127.0.0.1:"+port+viewPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	info := readGreeting(t, conn)
	if err = conn.WriteMessage(websocket.TextMessage, []byte(`B{"protocol":"unsupported","instance":"`+info.Instance+`","statusWatch":{}}`)); err != nil {
		t.Fatal(err)
	}
	_, data, err := conn.ReadMessage()
	if err != nil || !strings.HasPrefix(string(data), "S") || !strings.Contains(string(data), "failed_precondition") {
		t.Fatalf("status %q: %v", data, err)
	}
}

func TestServerStopClosesIdleAndStalledClients(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	port := startTestServer(t, directory)
	address := "127.0.0.1:" + port
	idleHTTP, err := net.DialTimeout("tcp", address, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer idleHTTP.Close()
	idleWS, _, err := viewDialer().Dial("ws://"+address+viewPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer idleWS.Close()
	readGreeting(t, idleWS)
	request := shellStartRequest(t, t.TempDir(), "", protocol.Size{Rows: 24, Cols: 80})
	stalled, err := connectView(testTarget(t), request)
	if err != nil {
		t.Fatal(err)
	}
	defer stalled.Close()
	stalled.SetReadDeadline(time.Now().Add(5 * time.Second))
	var session, status, frame testview.Event
	if session, err = stalled.Receive(); err != nil || session.Type != "session" {
		t.Fatalf("stalled session: %+v %v", session, err)
	}
	if status, err = stalled.Receive(); err != nil || status.Type != "status" || status.Status != "running" {
		t.Fatalf("stalled status: %+v %v", status, err)
	}
	if frame, err = stalled.Receive(); err != nil || frame.Type != "frame" {
		t.Fatalf("stalled frame: %+v %v", frame, err)
	}
	// Never acknowledge this frame. Shutdown must not wait for the usual 30-second
	// acknowledgment deadline. Process cleanup and durable capture must continue.
	if output, err := testCommand("--dir", directory, "server", "stop").CombinedOutput(); err != nil {
		t.Fatalf("stop with idle clients: %s %v", output, err)
	}
	idleHTTP.SetReadDeadline(time.Now().Add(time.Second))
	if _, err = idleHTTP.Read(make([]byte, 1)); err == nil {
		t.Fatal("HTTP connection survived stop")
	} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatal("HTTP connection was not closed", err)
	}
	idleWS.SetReadDeadline(time.Now().Add(time.Second))
	// Connect may send a final status before closing the socket.
	_, data, err := idleWS.ReadMessage()
	if err == nil && bytes.HasPrefix(data, []byte("S")) {
		_, _, err = idleWS.ReadMessage()
	}
	if err == nil {
		t.Fatal("WebSocket connection survived stop")
	} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatal("WebSocket connection was not closed", err)
	}
	stalled.SetReadDeadline(time.Now().Add(time.Second))
	var m testview.Event
	if m, err = stalled.Receive(); err == nil {
		t.Fatalf("unexpected stalled stream event: %+v", m)
	} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatal("stalled stream was not closed", err)
	}
	saved, err := archive(t, directory).Session(session.Session)
	if err != nil || saved.Run == nil || saved.Run.Status != "stopped" {
		t.Fatalf("stalled client prevented process cleanup: %+v %v", saved, err)
	}
}

func TestStoppedSessionRestoresFinalScreenWithoutReplayingEvents(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	startTestServer(t, directory)
	view := launchAgent(t, t.TempDir(), "stream")
	waitFor(t, func() bool { return strings.Contains(view.text(), "READY") })
	id := sessionInfos(t, 1)[0].ID
	stopTestSession(t, id)
	store := archive(t, directory)
	before, err := recordedEvents(t, store, id)
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		conn, err := connectView(testTarget(t), &pb.Control{Body: &pb.Control_SessionResume{SessionResume: &pb.Resume{Session: string(id), Size: protocol.WireSize(protocol.Size{Rows: 40, Cols: 120})}}})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		var m testview.Event
		if m, err = conn.Receive(); err != nil || m.Type != "session" || m.Active || m.Status != "stopped" {
			t.Fatalf("session: %+v %v", m, err)
		}
		if m, err = conn.Receive(); err != nil || m.Type != "frame" || !m.Full || !strings.Contains(string(m.Data), "READY") {
			t.Fatalf("screen: %+v %v", m, err)
		}
		conn.Send(testview.Ack(m.Revision))
		if m, err = conn.Receive(); err != nil || m.Type != "history-end" {
			t.Fatalf("ended: %+v %v", m, err)
		}
		conn.Close()
	}
	after, err := recordedEvents(t, store, id)
	if err != nil || len(after) != len(before) {
		t.Fatalf("history reload changed recording: %v", err)
	}
}
