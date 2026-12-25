package client

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"time"

	pb "bbflow/internal/gen/bbflow/v1"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/history"
	"bbflow/internal/protocol"
)

func (t Target) Upload(session history.SessionID, path string) (protocol.Attachment, error) {
	var file protocol.Attachment
	info, err := os.Stat(path)
	if err != nil {
		return file, err
	}
	if !info.Mode().IsRegular() || info.Size() > protocol.MaxAttachment {
		return file, errors.New("attach a regular file up to 128 MiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return file, err
	}
	defer f.Close()

	result, err := t.upload(&pb.UploadStart{Session: string(session), Name: filepath.Base(path),
		MediaType: mime.TypeByExtension(filepath.Ext(path)), Size: uint32(info.Size())}, f)
	if err != nil {
		return file, err
	}
	attachment := result.GetAttachment()
	if attachment == nil || attachment.Id <= 0 || int64(attachment.Size) != info.Size() {
		return file, errors.New("invalid upload result")
	}
	return bridge.FromAttachment(attachment), nil
}

// UploadArtifact streams the files in manifest order, without padding between files.
func (t Target) UploadArtifact(session history.SessionID, id history.ArtifactID, files []history.ArtifactFile, data io.Reader) (string, error) {
	size, err := history.ArtifactSize(files)
	if err != nil {
		return "", err
	}
	site := &pb.ArtifactUpload{Id: string(id)}
	for _, f := range files {
		site.Files = append(site.Files, &pb.ArtifactFile{Path: f.Path, Size: f.Size})
	}
	result, err := t.upload(&pb.UploadStart{Session: string(session), Size: size, Artifact: site}, data)
	if err != nil {
		return "", err
	}
	if result.GetArtifactUrl() == "" {
		return "", errors.New("invalid artifact reply")
	}
	return result.GetArtifactUrl(), nil
}

func (t Target) upload(start *pb.UploadStart, f io.Reader) (*pb.UploadResponse, error) {
	saved, err := t.current()
	if err != nil {
		return nil, err
	}
	start.Protocol, start.Instance = protocol.Version, saved.Instance
	// Allow 1 Mbit/s in addition to the usual command timeout.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second+time.Duration(start.Size/125)*time.Millisecond)
	defer cancel()
	client := workspaceClient(localHTTP(&http.Transport{}), saved)
	stream, err := client.Upload(ctx)
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	timer := time.AfterFunc(time.Second, cancel)
	greeting, err := stream.Receive()
	timer.Stop()
	if err != nil {
		return nil, err
	}
	if greeting.GetServer() == nil {
		return nil, ErrServerVerification
	}
	if err := verify(saved, bridge.FromServerInfo(greeting.GetServer())); err != nil {
		return nil, err
	}
	if err := stream.Send(&pb.UploadRequest{Body: &pb.UploadRequest_Start{Start: start}}); err != nil {
		return nil, err
	}
	buf := make([]byte, min(protocol.UploadChunk, start.Size))
	var sent uint32
	for {
		reply, err := stream.Receive()
		if err != nil {
			return nil, err
		}
		ack, ok := reply.Body.(*pb.UploadResponse_Received)
		if !ok || ack.Received != sent {
			return nil, errors.New("invalid upload progress")
		}
		if sent == start.Size {
			break
		}
		chunk := buf[:min(protocol.UploadChunk, start.Size-sent)]
		if _, err := io.ReadFull(f, chunk); err != nil {
			return nil, err
		}
		if err := stream.Send(&pb.UploadRequest{Body: &pb.UploadRequest_Data{Data: chunk}}); err != nil {
			return nil, err
		}
		sent += uint32(len(chunk))
	}
	if _, err := f.Read(make([]byte, 1)); err != io.EOF {
		return nil, errors.New("file changed during upload")
	}
	if err := stream.CloseSend(); err != nil {
		return nil, err
	}
	result, err := stream.Receive()
	if err != nil {
		return nil, err
	}
	if _, err := stream.Receive(); err != io.EOF {
		if err == nil {
			err = errors.New("unexpected upload reply")
		}
		return nil, err
	}
	return result, nil
}
