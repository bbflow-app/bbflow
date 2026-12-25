package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/history"
	"bbflow/internal/protocol"
	"connectrpc.com/connect/v2"
)

// Allow time for a complete 1 MiB message on a slow link.
var uploadIdle = 30 * time.Second

func (s *workspaceAPI) Upload(ctx context.Context, stream rpc.WorkspaceServiceUploadServerStream) error {
	conn := currentRPC(ctx).conn
	if err := stream.Send(&pb.UploadResponse{Body: &pb.UploadResponse_Server{Server: bridge.ToServerInfo(s.info)}}); err != nil {
		return err
	}
	first, err := stream.Receive()
	if err != nil {
		return err
	}
	start := first.GetStart()
	if start == nil || start.Protocol != protocol.Version || start.Instance != s.info.Instance {
		return connect.NewError(connect.CodeFailedPrecondition, "server changed; reload the page")
	}
	sid := history.SessionID(start.Session)
	var files []history.ArtifactFile
	if site := start.Artifact; site != nil {
		if len(site.Files) > history.MaxArtifactFiles || start.Name != "" || start.MediaType != "" {
			return errors.New("invalid artifact manifest")
		}
		for _, f := range site.Files {
			files = append(files, history.ArtifactFile{Path: f.GetPath(), Size: f.GetSize()})
		}
		size, err := history.ArtifactSize(files)
		if err != nil {
			return err
		}
		if size != start.Size {
			return errors.New("invalid artifact size")
		}
		if _, err := s.store.Session(sid); err != nil {
			return err
		}
	} else if err := s.checkUpload(sid, start.Name, start.MediaType, int(start.Size)); err != nil {
		return err
	}
	// Unlink the private file immediately. Closing it discards partial data,
	// even if the process exits before the upload finishes.
	file, err := os.CreateTemp("", "bbflow-upload-*")
	if err != nil {
		return err
	}
	defer file.Close()
	if err := os.Remove(file.Name()); err != nil {
		return err
	}
	var received uint32
	for {
		conn.SetReadDeadline(time.Now().Add(uploadIdle))
		if err := stream.Send(&pb.UploadResponse{Body: &pb.UploadResponse_Received{Received: received}}); err != nil {
			return err
		}
		msg, err := stream.Receive()
		if err == io.EOF {
			if received != start.Size {
				return errors.New("upload ended before the file was complete")
			}
			break
		}
		if err != nil {
			return err
		}
		data := msg.GetData()
		if len(data) == 0 || len(data) != min(protocol.UploadChunk, int(start.Size-received)) {
			return errors.New("invalid upload chunk size")
		}
		if _, err := file.Write(data); err != nil {
			return err
		}
		received += uint32(len(data))
	}
	conn.SetReadDeadline(time.Time{})
	if err := ctx.Err(); err != nil {
		return err
	}
	if site := start.Artifact; site != nil {
		settings, err := s.store.Preferences()
		if err != nil {
			return err
		}
		base := fmt.Sprintf("http://localhost:%d", s.info.Port)
		if settings.RemoteAccess() {
			base = "https://" + settings.RemoteHost
		}
		id, err := s.store.SaveArtifact(ctx, sid, history.ArtifactID(site.Id), files, file)
		if err != nil {
			return err
		}
		return stream.Send(&pb.UploadResponse{Body: &pb.UploadResponse_ArtifactUrl{ArtifactUrl: base + "/artifacts/" + string(id)}})
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	attachment, err := s.saveUpload(sid, start.Name, start.MediaType, int(received), file)
	if err != nil {
		return err
	}
	return stream.Send(&pb.UploadResponse{Body: &pb.UploadResponse_Attachment{Attachment: bridge.ToAttachment(attachment)}})
}

func (s *Server) checkUpload(sid history.SessionID, name, mediaType string, size int) error {
	if size < 0 || size > protocol.MaxAttachment {
		return errors.New("each file must be 128 MiB or smaller")
	}
	if name == "" || len(name) > 255 || len(mediaType) > 200 ||
		!utf8.ValidString(name) || !utf8.ValidString(mediaType) || strings.ContainsAny(name, "/\\") || name == "." || name == ".." ||
		strings.IndexFunc(name+mediaType, unicode.IsControl) >= 0 {
		return errors.New("invalid file name or media type")
	}
	_, err := s.store.Session(sid)
	return err
}

func (s *Server) saveUpload(sid history.SessionID, name, mediaType string, size int, data io.Reader) (protocol.Attachment, error) {
	attachment := protocol.Attachment{Name: name, MediaType: mediaType, Size: size}
	metadata, err := json.Marshal(attachment)
	if err != nil {
		return attachment, err
	}
	seq, err := s.store.AppendAttachment(sid, size, string(metadata), data)
	if err != nil {
		return attachment, err
	}
	return s.attachment(sid, seq, true)
}
