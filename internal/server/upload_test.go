package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/history"
	"bbflow/internal/protocol"
	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
)

func openUpload(t *testing.T, s *Server, remote bool) rpc.WorkspaceServiceUploadClientStream {
	t.Helper()
	s.ctx = t.Context()
	s.info.Protocol = protocol.Version
	handler := s.rpcHandler(func(*http.Request) bool { return !remote })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if remote {
			r.Header.Set(loginHeader, "user@example.com")
			r.Header.Set("Origin", "https://"+r.Host)
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(s.wg.Wait)
	if remote {
		s.remote.saved(history.Settings{RemoteOn: true, RemoteHost: server.Listener.Addr().String(), RemoteLogin: "user@example.com"}, nil)
	}
	wire := connecthttp.NewTransport(server.Client(), server.URL, connecthttp.WithWebSocket())
	client := rpc.NewWorkspaceServiceClient(connect.NewClient(wire))
	ctx, cancel := context.WithTimeout(t.Context(), requestLimit)
	t.Cleanup(cancel)
	stream, err := client.Upload(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stream.Close() })
	greeting, err := stream.Receive()
	if err != nil || greeting.GetServer().GetInstance() != s.info.Instance || greeting.GetServer().GetProtocol() != protocol.Version {
		t.Fatal(greeting, err)
	}
	return stream
}

func uploadStart(sid history.SessionID, size uint32) *pb.UploadRequest {
	return &pb.UploadRequest{Body: &pb.UploadRequest_Start{Start: &pb.UploadStart{
		Session: string(sid), Protocol: protocol.Version, Instance: fixtureInstance,
		Name: "demo.mov", MediaType: "video/quicktime", Size: size,
	}}}
}

func sendChunk(t *testing.T, stream rpc.WorkspaceServiceUploadClientStream, msg *pb.UploadRequest, expected uint32) {
	t.Helper()
	if err := stream.Send(msg); err != nil {
		t.Fatal(err)
	}
	reply, err := stream.Receive()
	if err != nil {
		t.Fatal(err)
	}
	if ack, ok := reply.Body.(*pb.UploadResponse_Received); !ok || ack.Received != expected {
		t.Fatalf("expected %d bytes, got %v", expected, reply)
	}
}

func TestUploadChunks(t *testing.T) {
	t.Parallel()
	for _, size := range []uint32{0, protocol.UploadChunk + 3, protocol.MaxAttachment} {
		s, sid := composerServer(t)
		stream := openUpload(t, s, false)
		sendChunk(t, stream, uploadStart(sid, size), 0)
		chunk := make([]byte, protocol.UploadChunk)
		for sent := uint32(0); sent < size; {
			n := min(protocol.UploadChunk, size-sent)
			chunk[0]++
			sent += n
			sendChunk(t, stream, &pb.UploadRequest{Body: &pb.UploadRequest_Data{Data: chunk[:n]}}, sent)
		}
		if attachmentCount(t, s) != 0 {
			t.Fatal("saved before the stream ended")
		}
		if err := stream.CloseSend(); err != nil {
			t.Fatal(err)
		}
		reply, err := stream.Receive()
		file := reply.GetAttachment()
		if err != nil || file == nil || file.Size != int32(size) || file.Name != "demo.mov" || file.MediaType != "video/quicktime" {
			t.Fatal(reply, err)
		}
		if _, err := stream.Receive(); err != io.EOF || attachmentCount(t, s) != 1 {
			t.Fatalf("expected one attachment and a clean end: %v", err)
		}
		f, err := os.Open(file.Path)
		if err != nil {
			t.Fatal(err)
		}
		chunk[0] = 0
		got := make([]byte, protocol.UploadChunk)
		for left := size; left > 0; {
			n := min(protocol.UploadChunk, left)
			chunk[0]++
			if _, err := io.ReadFull(f, got[:n]); err != nil || !bytes.Equal(got[:n], chunk[:n]) {
				t.Fatalf("wrong chunk at %d: %v", size-left, err)
			}
			left -= n
		}
		f.Close()
	}
}

func TestUploadRejectsInvalidStart(t *testing.T) {
	for name, change := range map[string]func(*pb.UploadStart){
		"mixed upload": func(h *pb.UploadStart) {
			h.Artifact = &pb.ArtifactUpload{Files: []*pb.ArtifactFile{{Path: "index.html"}}}
		},
		"artifact size": func(h *pb.UploadStart) {
			h.Name, h.MediaType = "", ""
			h.Artifact = &pb.ArtifactUpload{Files: []*pb.ArtifactFile{{Path: "index.html", Size: 1}}}
		},
		"artifact path": func(h *pb.UploadStart) {
			h.Name, h.MediaType = "", ""
			h.Artifact = &pb.ArtifactUpload{Files: []*pb.ArtifactFile{{Path: "index.html"}, {Path: "../outside"}}}
		},
		"version":  func(h *pb.UploadStart) { h.Protocol = "wrong" },
		"instance": func(h *pb.UploadStart) { h.Instance = "wrong" },
		"session":  func(h *pb.UploadStart) { h.Session = "missing" },
		"name":     func(h *pb.UploadStart) { h.Name = "../file" },
		"type":     func(h *pb.UploadStart) { h.MediaType = strings.Repeat("a", 201) },
		"size":     func(h *pb.UploadStart) { h.Size = protocol.MaxAttachment + 1 },
	} {
		t.Run(name, func(t *testing.T) {
			s, sid := composerServer(t)
			stream := openUpload(t, s, false)
			first := uploadStart(sid, 0)
			change(first.GetStart())
			if err := stream.Send(first); err != nil {
				t.Fatal(err)
			}
			if _, err := stream.Receive(); err == nil || attachmentCount(t, s) != 0 {
				t.Fatal("accepted invalid upload")
			}
		})
	}
}

func TestUploadDropsIncompleteFiles(t *testing.T) {
	for _, name := range []string{"short", "large", "extra", "second start", "early end", "cancel", "cancel before end", "revoked", "idle"} {
		t.Run(name, func(t *testing.T) {
			s, sid := composerServer(t)
			if name == "idle" {
				before := uploadIdle
				uploadIdle = 250 * time.Millisecond
				t.Cleanup(func() { uploadIdle = before })
			}
			stream := openUpload(t, s, name == "revoked")
			start := uploadStart(sid, protocol.UploadChunk+1)
			sendChunk(t, stream, start, 0)
			chunk := &pb.UploadRequest{Body: &pb.UploadRequest_Data{Data: make([]byte, protocol.UploadChunk)}}
			var err error
			switch name {
			case "short":
				err = stream.Send(&pb.UploadRequest{Body: &pb.UploadRequest_Data{Data: []byte{1}}})
			case "large":
				err = stream.Send(&pb.UploadRequest{Body: &pb.UploadRequest_Data{Data: make([]byte, protocol.UploadChunk+1)}})
			case "extra":
				sendChunk(t, stream, chunk, protocol.UploadChunk)
				err = stream.Send(chunk)
			case "second start":
				err = stream.Send(start)
			case "early end":
				sendChunk(t, stream, chunk, protocol.UploadChunk)
				err = stream.CloseSend()
			case "cancel", "cancel before end":
				sendChunk(t, stream, chunk, protocol.UploadChunk)
				if name == "cancel before end" {
					sendChunk(t, stream, &pb.UploadRequest{Body: &pb.UploadRequest_Data{Data: []byte{1}}}, protocol.UploadChunk+1)
				}
				stream.Close()
			case "revoked":
				sendChunk(t, stream, chunk, protocol.UploadChunk)
				s.remote.saved(history.Settings{Revision: 1}, nil)
			case "idle":
				// Wait for the server to end the stream.
			}
			if err != nil {
				t.Fatal(err)
			}
			if name != "cancel" && name != "cancel before end" {
				if _, err := stream.Receive(); err == nil || errors.Is(err, io.EOF) {
					t.Fatalf("expected an upload error, got %v", err)
				}
			}
			s.wg.Wait()
			if count := attachmentCount(t, s); count != 0 {
				t.Fatalf("stored %d partial attachments", count)
			}
		})
	}
}
