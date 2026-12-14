// Package client connects the CLI to the local bbflow server.
package client

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/instance"
	"bbflow/internal/protocol"
	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/gorilla/websocket"
	"google.golang.org/protobuf/proto"
)

type Target struct{ Dir string }

var ErrServerVerification = errors.New("server verification failed")

func (t Target) descriptor() (protocol.ServerInfo, error) {
	var info protocol.ServerInfo
	dir, err := filepath.EvalSymlinks(t.Dir)
	if err != nil {
		return info, err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return info, err
	}
	info, err = instance.Read(dir)
	if err != nil {
		return info, fmt.Errorf("read bbflow instance %s (run bbflow --dir %q server start first): %w", dir, dir, err)
	}
	info.DataDir = dir
	return info, nil
}

func address(saved protocol.ServerInfo) string {
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(saved.Port))
}

func verify(saved, info protocol.ServerInfo) error {
	if saved.Instance == "" || saved.Protocol == "" || !filepath.IsAbs(saved.DataDir) || saved.Port < 1 || saved.Port > 65535 {
		return fmt.Errorf("%w: incomplete server identity", ErrServerVerification)
	}
	if info.DataDir != saved.DataDir || info.Instance != saved.Instance || info.Port != saved.Port ||
		info.Protocol != saved.Protocol || info.PID != saved.PID {
		return fmt.Errorf("%w: server identity does not match the expected instance", ErrServerVerification)
	}
	return nil
}

// Verify every new TCP connection before handing it to the HTTP transport.
// A replacement listener must never receive a command for the previous instance.
func dial(ctx context.Context, saved protocol.ServerInfo) (net.Conn, protocol.ServerInfo, error) {
	var info protocol.ServerInfo
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", address(saved))
	if err != nil {
		return nil, info, fmt.Errorf("connect to bbflow in %s: %w", saved.DataDir, err)
	}
	conn.SetDeadline(time.Now().Add(time.Second))
	info, err = greeting(conn, saved)
	if err != nil {
		conn.Close()
		return nil, info, err
	}
	conn.SetDeadline(time.Time{})
	return conn, info, nil
}

func greeting(conn net.Conn, saved protocol.ServerInfo) (protocol.ServerInfo, error) {
	var info protocol.ServerInfo
	req, err := http.NewRequest(http.MethodGet, "http://"+address(saved)+"/client-config", nil)
	if err != nil {
		return info, err
	}
	if err = req.Write(conn); err != nil {
		return info, err
	}
	reader := bufio.NewReader(conn)
	res, err := http.ReadResponse(reader, req)
	if err != nil {
		return info, err
	}
	defer res.Body.Close()
	const maxGreeting = 64 << 10
	data, err := io.ReadAll(io.LimitReader(res.Body, maxGreeting+1))
	if err != nil {
		return info, err
	}
	if res.StatusCode != http.StatusOK || len(data) > maxGreeting || reader.Buffered() != 0 || json.Unmarshal(data, &info) != nil {
		return info, fmt.Errorf("%w: invalid server greeting", ErrServerVerification)
	}
	return info, verify(saved, info)
}

// A client performs exactly one call on its verified socket. No redirect
// or automatic redial may repeat a command after a lost response.
func service(ctx context.Context, saved protocol.ServerInfo) (rpc.WorkspaceServiceClient, func(), error) {
	httpClient, release, err := verifiedHTTP(ctx, saved)
	if err != nil {
		return nil, nil, err
	}
	wire := connecthttp.NewTransport(httpClient, "http://"+address(saved), connecthttp.WithWebSocket(),
		connecthttp.WithReadMaxBytes(protocol.MaxMessage), connecthttp.WithSendMaxBytes(protocol.MaxMessage))
	return rpc.NewWorkspaceServiceClient(connect.NewClient(wire)), release, nil
}

func verifiedHTTP(ctx context.Context, saved protocol.ServerInfo) (*http.Client, func(), error) {
	conn, _, err := dial(ctx, saved)
	if err != nil {
		return nil, nil, err
	}
	var used atomic.Bool
	transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		if !used.CompareAndSwap(false, true) {
			return nil, errors.New("unexpected redial")
		}
		return conn, nil
	}}
	httpClient := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return httpClient, func() { conn.Close() }, nil
}

func (t Target) current() (protocol.ServerInfo, error) {
	saved, err := t.descriptor()
	if err == nil && saved.Protocol != protocol.Version {
		_, err = identify(saved)
		if err == nil {
			err = fmt.Errorf("%w: server uses %s, client uses %s; run bbflow --dir %q server restart", ErrServerVerification, saved.Protocol, protocol.Version, t.Dir)
		}
	}
	return saved, err
}

func (t Target) Connect(request *pb.Control) (*protocol.ClientConn, error) {
	saved, err := t.current()
	if err != nil {
		return nil, err
	}
	client, release, err := service(context.Background(), saved)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	stream, err := client.View(ctx)
	if err != nil {
		cancel()
		release()
		return nil, err
	}
	conn := &protocol.ClientConn{
		Read: stream.Receive, Write: stream.Send,
		Cancel: func() {
			cancel()
			stream.Close()
			release()
		},
	}

	conn.SetReadDeadline(time.Now().Add(time.Second))
	greeting, err := conn.Receive()
	if err == nil {
		if greeting.GetServer() == nil {
			err = ErrServerVerification
		} else {
			err = verify(saved, bridge.FromServerInfo(greeting.GetServer()))
		}
	}
	conn.SetReadDeadline(time.Time{})
	if err == nil {
		request = proto.CloneOf(request)
		request.Protocol, request.Instance = protocol.Version, saved.Instance
		err = conn.Send(request)
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

func (t Target) Health() (protocol.ServerInfo, error) {
	saved, err := t.current()
	if err != nil {
		return saved, err
	}
	return identify(saved)
}

func (t Target) Identify() (protocol.ServerInfo, error) {
	saved, err := t.descriptor()
	if err != nil {
		return saved, err
	}
	return identify(saved)
}

// Protocol 69 moved the greeting and shutdown to Connect. Only these lifecycle
// operations accept another protocol version.
func usesConnect(version string) bool {
	number, ok := strings.CutPrefix(version, "bbflow/")
	n, err := strconv.Atoi(number)
	return ok && err == nil && n >= 69
}

func identify(saved protocol.ServerInfo) (protocol.ServerInfo, error) {
	if !usesConnect(saved.Protocol) {
		return identifyLegacy(saved, false)
	}
	conn, info, err := dial(context.Background(), saved)
	if err == nil {
		conn.Close()
	}
	return info, err
}

func (t Target) Stop() error {
	saved, err := t.descriptor()
	if err != nil {
		return fmt.Errorf("refusing to stop an unverified server: %w", err)
	}
	return StopInstance(saved)
}

// StopInstance uses the identity that launched the menu, even if server.json changed.
func StopInstance(saved protocol.ServerInfo) error {
	if err := verify(saved, saved); err != nil {
		return err
	}
	if !usesConnect(saved.Protocol) {
		_, err := identifyLegacy(saved, true)
		return err
	}
	data, err := invoke(saved, rpc.WorkspaceServiceClient.Stop, &pb.StopRequest{Instance: saved.Instance}, 30*time.Second)
	if err != nil {
		return fmt.Errorf("cannot stop server: %w", err)
	}
	if !data.Stopping {
		return errors.New("server did not acknowledge shutdown")
	}
	return nil
}

func acknowledged(data []byte) error {
	var reply struct{ Stopping bool }
	if json.Unmarshal(data, &reply) != nil || !reply.Stopping {
		return errors.New("server did not acknowledge shutdown")
	}
	return nil
}

// Only lifecycle operations can contact a server from before Connect.
func identifyLegacy(saved protocol.ServerInfo, stop bool) (protocol.ServerInfo, error) {
	var info protocol.ServerInfo
	dialer := websocket.Dialer{HandshakeTimeout: time.Second}
	conn, _, err := dialer.Dial("ws://"+address(saved)+"/ws", nil)
	if err != nil {
		return info, err
	}
	defer conn.Close()
	conn.SetReadLimit(protocol.MaxMessage)
	conn.SetReadDeadline(time.Now().Add(time.Second))
	var greeting struct {
		Type   string
		Server *protocol.ServerInfo
	}
	if err = conn.ReadJSON(&greeting); err != nil {
		return info, err
	}
	if greeting.Type != "server" || greeting.Server == nil {
		return info, ErrServerVerification
	}
	info = *greeting.Server
	if err = verify(saved, info); err != nil || !stop {
		return info, err
	}
	conn.SetWriteDeadline(time.Now().Add(time.Second))
	request := map[string]string{"operation": "stop", "protocol": info.Protocol, "instance": info.Instance}
	if err = conn.WriteJSON(map[string]any{"type": "request", "request": request}); err != nil {
		return info, err
	}
	conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	var reply struct {
		Type, Error string
		Result      json.RawMessage
	}
	if err = conn.ReadJSON(&reply); err != nil {
		return info, err
	}
	if reply.Type != "result" || reply.Error != "" {
		return info, errors.New("server refused shutdown")
	}
	return info, acknowledged(reply.Result)
}
