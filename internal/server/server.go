// Package server owns agent processes and the open history archive.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"bbflow/internal/desktop"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/guard"
	"bbflow/internal/history"
	"bbflow/internal/instance"
	"bbflow/internal/protocol"
	agent "bbflow/internal/runtime"
	"bbflow/internal/webui"
)

type Server struct {
	store    *history.Store
	info     protocol.ServerInfo
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	mu       sync.Mutex
	launchMu sync.Mutex
	sessions map[history.SessionID]*runningSession
	sides    map[history.SessionID]*runningSession // Side terminals by session ID.
	watchMu  sync.Mutex
	watchers map[history.SessionID]map[*draftWatcher]struct{} // Draft watchers by session ID.
	// Pending chat notifications share the lifetime of the server.
	push        pushClient
	pendingPush map[history.RunID]context.CancelFunc // Protected by mu.

	connections map[history.SessionID]*agent.Connection
	// ctx ends at server stop. Background jobs use it, and Serve waits for them before
	// the caller closes the archive.
	ctx  context.Context
	jobs sync.WaitGroup
	// compaction wakes the compaction of the ended terminals.
	compaction chan struct{}
	// titles counts title changes. A status watch sends it, so that views read titles again.
	titles atomic.Int64
	// plugins counts external plugin additions, updates, and removals. A status watch
	// sends it so open browser tabs refresh descriptors and invalidate model caches.
	plugins atomic.Int64
	// version is the bbflow version of the running server.
	version string
	// releases is nil for a build that cannot update, such as a development build.
	releases Releases
	updates  updates
	// remote admits the requests for the remote host of Settings.
	remote remoteAccess
	// models keeps the model lists of the tool types.
	models modelLists
	// usage keeps the last usage check of each tool type.
	usage usageReports
	// open opens a file in the default browser of the user. Tests replace it. A nil
	// open rejects workspace-open.
	open func(ctx context.Context, path string) error
	// reveal shows a file in Finder. Tests replace it. A nil reveal rejects
	// workspace-reveal.
	reveal func(ctx context.Context, path string) error
}

// On cancellation, Serve stops new requests and waits for agent cleanup. The caller
// owns the archive and the exclusive server lock for its directory. Serve publishes
// server.json and returns the published identity. The caller removes that descriptor
// after its own cleanup, immediately before it releases the lock. Until then, clients
// can identify a server that is shutting down. version is the bbflow version of the
// server. A nil releases disables bbflow updates. Plugin checks remain available.
func Serve(ctx context.Context, listener net.Listener, store *history.Store, version string, releases Releases) (protocol.ServerInfo, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	executable, _ := os.Executable()
	s := &Server{ctx: ctx, store: store, cancel: cancel, sessions: make(map[history.SessionID]*runningSession), sides: make(map[history.SessionID]*runningSession), info: protocol.ServerInfo{
		Protocol: protocol.Version, Instance: history.ID(), PID: os.Getpid(),
		DataDir: filepath.Dir(store.Path), Port: listener.Addr().(*net.TCPAddr).Port,
		Executable: executable,
	}, version: version, releases: releases, open: desktop.OpenInBrowser, reveal: desktop.Reveal, compaction: make(chan struct{}, 1)}
	s.updates.load(store)
	s.removeFirstMessages()
	// Remote access stays off when the settings cannot be read.
	if settings, err := store.Preferences(); err == nil {
		s.remote.saved(settings, nil)
	}
	if err := s.checkTools(ctx); err != nil {
		return protocol.ServerInfo{}, err
	}
	if err := instance.Publish(s.info); err != nil {
		return protocol.ServerInfo{}, err
	}
	s.jobs.Add(1)
	guard.Go("release check", func() {
		defer s.jobs.Done()
		s.checkReleases(ctx)
	})
	s.jobs.Add(3)
	guard.Go("terminal recency", func() {
		defer s.jobs.Done()
		if err := s.store.FillRecency(ctx); err != nil && ctx.Err() == nil {
			log.Printf("cannot find the recency of some terminals: %v", err)
		}
	})
	guard.Go("row log replay", func() {
		defer s.jobs.Done()
		s.fillRowLogs(ctx)
	})
	s.compactLater()
	guard.Go("terminal compaction", func() {
		defer s.jobs.Done()
		s.compactTerminals(ctx)
	})
	// local tells if a request is for the loopback host of the server and came without a
	// reverse proxy. Each other request needs remote access.
	local := func(r *http.Request) bool {
		return !forwarded(r) && (r.Host == listener.Addr().String() || r.Host == fmt.Sprintf("localhost:%d", s.info.Port))
	}
	mux := http.NewServeMux()
	webui.Register(mux, func() (string, error) {
		settings, err := s.store.Preferences()
		return settings.Appearance, err
	})
	mux.HandleFunc("GET /artifacts/{id}", s.viewArtifact)
	mux.HandleFunc("GET /client-config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(s.info)
	})
	mux.Handle("/"+rpc.WorkspaceServiceName+"/", s.rpcHandler(local))
	mux.HandleFunc("POST "+protocol.UploadPath, func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		if ctx.Err() != nil {
			s.mu.Unlock()
			http.Error(w, "server is stopping", http.StatusServiceUnavailable)
			return
		}
		// The store stays open until each upload ends.
		s.wg.Add(1)
		s.mu.Unlock()
		defer s.wg.Done()
		s.receiveUpload(w, r, local(r))
	})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Apply the Host restriction to both assets and WebSockets. A request that is not
		// local needs remote access. RPCs also check the browser origin.
		connect := fmt.Sprintf("ws://127.0.0.1:%d ws://localhost:%d", s.info.Port, s.info.Port)
		if !local(r) {
			if err := s.remote.check(r); err != nil {
				http.Error(w, err.Error(), http.StatusForbidden)
				return
			}
			// The admitted Host is the remote host of this page.
			connect = "wss://" + r.Host
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", fmt.Sprintf("default-src 'none'; manifest-src 'self'; worker-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; connect-src 'self' %s; img-src 'self' data:; media-src data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'", connect))
		mux.ServeHTTP(w, r)
	})
	httpServer := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	// Let net/http finish writing the Stop reply, including its last
	// chunk, before closing active HTTP connections.
	stopped := make(chan struct{})
	guard.Go("server stop", func() {
		defer close(stopped)
		<-ctx.Done()
		grace, finish := context.WithTimeout(context.Background(), time.Second)
		defer finish()
		if err := httpServer.Shutdown(grace); err != nil {
			httpServer.Close()
		}
	})
	err := httpServer.Serve(listener)
	s.mu.Lock()
	cancel()
	s.mu.Unlock()
	<-stopped
	s.wg.Wait()
	s.jobs.Wait()
	var closing sync.WaitGroup
	for _, c := range s.connections {
		closing.Add(1)
		guard.Go("close ACP connection", func() { defer closing.Done(); c.Close() })
	}
	closing.Wait()
	if errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed) {
		return s.info, nil
	}
	return s.info, err
}

// checkPort rejects a new port for Settings when another program holds it now. A port
// that is free now can still be held at the next start. The check skips the saved port,
// so other settings can save while another program holds that port. SaveSettings checks
// the range.
func (s *Server) checkPort(port int) error {
	if port < history.MinPort || port > 65535 || port == s.info.Port {
		return nil
	}
	saved, err := s.store.Preferences()
	if err != nil || port == saved.Port {
		return err
	}
	listener, err := ListenLoopback(port)
	if errors.Is(err, syscall.EADDRINUSE) {
		return fmt.Errorf("another program uses port %d; choose another port", port)
	}
	if err != nil {
		return fmt.Errorf("cannot use port %d: %w", port, err)
	}
	return listener.Close()
}
