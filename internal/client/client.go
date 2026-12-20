// Package client connects the CLI to the local bbflow server.
package client

import (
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

func localHTTP(transport *http.Transport) *http.Client {
	return &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func workspaceClient(httpClient *http.Client, saved protocol.ServerInfo) rpc.WorkspaceServiceClient {
	wire := connecthttp.NewTransport(httpClient, "http://"+address(saved), connecthttp.WithWebSocket(),
		connecthttp.WithReadMaxBytes(protocol.MaxMessage), connecthttp.WithSendMaxBytes(protocol.MaxMessage),
		connecthttp.WithConditionalOptions(func(spec connect.Spec) []connecthttp.Option {
			if spec.Procedure == rpc.WorkspaceServiceGetServerInfoProcedure {
				return []connecthttp.Option{connecthttp.WithReadMaxBytes(maxGreeting)}
			}
			return nil
		}))
	return rpc.NewWorkspaceServiceClient(connect.NewClient(wire))
}

// The greeting and the operation share one TCP connection. Never redirect or
// redial after verification, even if the server closes the connection.
func service(ctx context.Context, saved protocol.ServerInfo) (rpc.WorkspaceServiceClient, protocol.ServerInfo, func(), error) {
	var info protocol.ServerInfo
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", address(saved))
	if err != nil {
		return nil, info, nil, fmt.Errorf("connect to bbflow in %s: %w", saved.DataDir, err)
	}
	var used atomic.Bool
	transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		if !used.CompareAndSwap(false, true) {
			return nil, errors.New("unexpected redial")
		}
		return conn, nil
	}}
	httpClient := localHTTP(transport)
	client := workspaceClient(httpClient, saved)
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	info, err = greeting(ctx, saved, client, httpClient)
	if err == nil {
		err = verify(saved, info)
	}
	if err != nil {
		conn.Close()
		return nil, info, nil, err
	}
	return client, info, func() { conn.Close() }, nil
}

const maxGreeting = 64 << 10

func greeting(ctx context.Context, saved protocol.ServerInfo, client rpc.WorkspaceServiceClient, httpClient *http.Client) (protocol.ServerInfo, error) {
	// During an upgrade, identify the running server before calling Stop.
	// Protocols 69 through 87 support Stop but lack GetServerInfo.
	version, ok := strings.CutPrefix(saved.Protocol, "bbflow/")
	n, err := strconv.Atoi(version)
	if ok && err == nil && n < 69 {
		return protocol.ServerInfo{}, fmt.Errorf("%w: protocol %s requires the previous bbflow executable to stop the server. Run bbflow --dir %q server stop with that executable", ErrServerVerification, saved.Protocol, saved.DataDir)
	}
	if ok && err == nil && n <= 87 {
		var info protocol.ServerInfo
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address(saved)+"/client-config", nil)
		if err != nil {
			return info, err
		}
		res, err := httpClient.Do(req)
		if err != nil {
			return info, err
		}
		defer res.Body.Close()
		data, err := io.ReadAll(io.LimitReader(res.Body, maxGreeting+1))
		if err != nil || res.StatusCode != http.StatusOK || len(data) > maxGreeting || json.Unmarshal(data, &info) != nil {
			return info, fmt.Errorf("%w: invalid server greeting", ErrServerVerification)
		}
		return info, nil
	}
	reply, err := client.GetServerInfo(ctx, &pb.GetServerInfoRequest{})
	if err != nil {
		return protocol.ServerInfo{}, fmt.Errorf("%w: %w", ErrServerVerification, err)
	}
	return bridge.FromServerInfo(reply), nil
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
	// View sends its own greeting on the upgraded connection before any control.
	client := workspaceClient(localHTTP(&http.Transport{}), saved)
	ctx, cancel := context.WithCancel(context.Background())
	stream, err := client.View(ctx)
	if err != nil {
		cancel()
		return nil, err
	}
	conn := &protocol.ClientConn{
		Read: stream.Receive, Write: stream.Send,
		Cancel: func() {
			cancel()
			stream.Close()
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

func identify(saved protocol.ServerInfo) (protocol.ServerInfo, error) {
	_, info, release, err := service(context.Background(), saved)
	if err == nil {
		release()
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
	data, err := invoke(saved, rpc.WorkspaceServiceClient.Stop, &pb.StopRequest{Instance: saved.Instance}, 30*time.Second)
	if err != nil {
		return fmt.Errorf("cannot stop server: %w", err)
	}
	if !data.Stopping {
		return errors.New("server did not acknowledge shutdown")
	}
	return nil
}
