package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"bbflow/internal/client"
	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/history"
)

func artifactCommand(target client.Target, args []string) error {
	if !(len(args) == 2 && args[0] == "create" || len(args) == 3 && args[0] == "update") {
		return errors.New("use bbflow artifact create FILE.html or bbflow artifact update ID FILE.html")
	}
	session := os.Getenv("BBFLOW_SESSION")
	if session == "" {
		return errors.New("run this command in a bbflow session or set BBFLOW_SESSION to its ID")
	}
	path := args[len(args)-1]
	switch strings.ToLower(filepath.Ext(path)) {
	case ".htm", ".html":
	default:
		return errors.New("choose an .html or .htm file")
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("the artifact must be a regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, history.MaxArtifactBytes+1))
	if err != nil {
		return err
	}
	if len(data) > history.MaxArtifactBytes {
		return errors.New("an artifact cannot exceed 4 MiB")
	}
	var link *pb.ArtifactLink
	if args[0] == "create" {
		link, err = client.Call(target, rpc.WorkspaceServiceClient.ArtifactCreate, &pb.ArtifactCreateRequest{Session: session, Html: data})
	} else {
		link, err = client.Call(target, rpc.WorkspaceServiceClient.ArtifactUpdate, &pb.ArtifactUpdateRequest{Session: session, Id: args[1], Html: data})
	}
	if err != nil {
		return err
	}
	fmt.Println(link.Url)
	return nil
}
