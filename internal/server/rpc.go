package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/guard"
	"bbflow/internal/history"
	"bbflow/internal/protocol"
	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
)

type rpcKey struct{}
type rpcRequest struct {
	host, remoteLogin string
	conn              *protocol.Conn
	stop              bool
}

func currentRPC(ctx context.Context) *rpcRequest { return ctx.Value(rpcKey{}).(*rpcRequest) }

// Connect decodes a request inside the generated handler. A remote access
// change can cancel the call while Receive reads or decodes the body.
type checkedStream struct {
	connect.ServerStream
	ctx context.Context
}

func (s checkedStream) Receive(msg any) error {
	if err := s.ServerStream.Receive(msg); err != nil {
		return err
	}
	return s.ctx.Err()
}

func (s checkedStream) Send(msg any) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	return s.ServerStream.Send(msg)
}

func protect(next connect.ServerFunc) connect.ServerFunc {
	return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
		var err error
		if failure := guard.Run(spec.Procedure, func() { err = next(ctx, spec, checkedStream{stream, ctx}) }); failure != nil {
			return connect.NewError(connect.CodeInternal, protocol.WireText(failure.Error()))
		}
		var rpcErr *connect.Error
		if err != nil && !errors.As(err, &rpcErr) && ctx.Err() == nil {
			return connect.NewError(connect.CodeInvalidArgument, protocol.WireText(err.Error()))
		}
		return err
	}
}

func matches(h http.Header, key, value string) bool {
	values := h.Values(key)
	return len(values) == 1 && values[0] == value
}

func (s *Server) rpcHandler(local func(*http.Request) bool) http.Handler {
	server := connect.NewServer(protect)
	rpc.RegisterWorkspaceServiceHandler(server, &workspaceAPI{s})
	mux := http.NewServeMux()
	failures := connecthttp.NewErrorWriter()
	connecthttp.Mount(mux, server, connecthttp.WithWebSocket(),
		connecthttp.WithReadMaxBytes(protocol.MaxMessage), connecthttp.WithSendMaxBytes(protocol.MaxMessage))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		remote := !local(r)
		if !validOrigin(r, !remote) {
			http.Error(w, "invalid origin", http.StatusForbidden)
			return
		}
		view := r.URL.Path == rpc.WorkspaceServiceViewProcedure
		stream := view || r.URL.Path == rpc.WorkspaceServiceUploadProcedure
		if stream && r.Method != http.MethodGet || !stream && r.Method != http.MethodPost {
			http.Error(w, "invalid method", http.StatusMethodNotAllowed)
			return
		}
		greeting := r.URL.Path == rpc.WorkspaceServiceGetServerInfoProcedure
		if !stream && !greeting && (!matches(r.Header, protocol.ProtocolHeader, protocol.Version) ||
			!matches(r.Header, protocol.InstanceHeader, s.info.Instance)) {
			failures.Write(w, r, connect.NewError(connect.CodeAborted, "server changed; reload the page"))
			return
		}
		// HTTP shutdown does not wait for upgraded connections. Register before
		// dispatch so the store stays open until every handler returns.
		s.mu.Lock()
		if s.ctx.Err() != nil {
			s.mu.Unlock()
			http.Error(w, "server is stopping", http.StatusServiceUnavailable)
			return
		}
		s.wg.Add(1)
		s.mu.Unlock()
		defer s.wg.Done()
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		conn := &protocol.Conn{Cancel: cancel}
		if stream {
			defer conn.Close()
		} else {
			controller := http.NewResponseController(w)
			controller.SetReadDeadline(time.Now().Add(30 * time.Second))
			defer controller.SetReadDeadline(time.Time{})
			if remote {
				// The request context alone cannot interrupt HTTP body reads or
				// response writes. Only remote revocation calls Close here.
				conn.Cancel = func() {
					cancel()
					now := time.Now()
					controller.SetReadDeadline(now)
					controller.SetWriteDeadline(now)
				}
			}
		}
		if remote {
			if !s.remote.add(conn, r) {
				http.Error(w, "remote access changed", http.StatusForbidden)
				return
			}
			defer s.remote.remove(conn)
		}
		if stream {
			conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		}
		if view {
			// Give attachments time to deliver their last frame and exit status.
			defer context.AfterFunc(s.ctx, func() {
				select {
				case <-ctx.Done():
				case <-time.After(5 * time.Second):
					conn.Close()
				}
			})()
		} else {
			defer context.AfterFunc(s.ctx, cancel)()
		}
		state := &rpcRequest{conn: conn, host: r.Host}
		if remote {
			state.remoteLogin = r.Header.Get(loginHeader)
		}
		mux.ServeHTTP(w, r.WithContext(context.WithValue(ctx, rpcKey{}, state)))
		if state.stop {
			s.cancel()
		}
	})
}

func (s *workspaceAPI) View(ctx context.Context, stream rpc.WorkspaceServiceViewServerStream) error {
	conn := currentRPC(ctx).conn
	conn.Read, conn.Write = stream.Receive, stream.Send
	if err := conn.Send(&pb.Event{Body: &pb.Event_Server{Server: bridge.ToServerInfo(s.info)}}); err != nil {
		return err
	}
	request, err := conn.Receive()
	if err != nil {
		return err
	}
	conn.SetReadDeadline(time.Time{})

	if request == nil || request.Protocol != protocol.Version || request.Instance != s.info.Instance {
		return connect.NewError(connect.CodeFailedPrecondition, "server changed; reload the page")
	}
	if err := s.ctx.Err(); err != nil {
		return err
	}
	switch b := request.Body.(type) {
	case *pb.Control_SessionStart:
		r := b.SessionStart
		size, err := protocol.ReadSize(r.Size)
		if err != nil {
			return err
		}
		s.startPrepared(s.ctx, conn, &protocol.Start{Session: history.SessionID(r.Session), Size: size, Revision: r.Revision, Message: r.Message})
	case *pb.Control_SessionResume:
		r := b.SessionResume
		size, err := protocol.ReadSize(r.Size)
		if err != nil {
			return err
		}
		s.resumeSession(conn, history.SessionID(r.Session), history.RunID(r.Run), size, r.ScreenOnly)
	case *pb.Control_SessionContinue:
		r := b.SessionContinue
		size, err := protocol.ReadSize(r.Size)
		if err != nil {
			return err
		}
		s.continueSession(s.ctx, conn, &protocol.Continue{
			Session: history.SessionID(r.Session), Size: size, LatestRun: history.RunID(r.LatestRun),
			Tool: r.Tool, Model: r.Model, Effort: r.Effort, Permission: r.Permission,
			Inputs: inputs(r.Inputs), Message: r.Message,
		})
	case *pb.Control_SideTerminalOpen:
		r := b.SideTerminalOpen
		size, err := protocol.ReadSize(r.GetSize())
		if err != nil {
			return err
		}
		s.openSide(s.ctx, conn, history.SessionID(r.Session), "", size, true)
	case *pb.Control_SideTerminalResume:
		r := b.SideTerminalResume
		size, err := protocol.ReadSize(r.GetSize())
		if err != nil {
			return err
		}
		s.openSide(s.ctx, conn, history.SessionID(r.Session), r.Shell, size, false)
	case *pb.Control_StatusWatch:
		s.watchStatus(s.ctx, conn)
	case *pb.Control_ComposerWatch:
		s.watchComposer(s.ctx, conn, history.SessionID(b.ComposerWatch.Session))
	default:
		return errors.New("missing view")
	}
	return nil
}

func viewError(conn *protocol.Conn, err error) {
	conn.Send(&pb.Event{Body: &pb.Event_Error{Error: protocol.WireText(err.Error())}})
}
