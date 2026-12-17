package main

import (
	"errors"
	"flag"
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

const artifactUsage = `Usage:
  bbflow [--dir DIR] artifact create FILE.html
  bbflow [--dir DIR] artifact update ID FILE.html`

func artifactCommand(target client.Target, args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Println(artifactUsage)
		return nil
	}
	command := args[0]
	if command != "create" && command != "update" {
		return fmt.Errorf("unknown artifact command %q\n%s", command, artifactUsage)
	}
	flags := flag.NewFlagSet("artifact "+command, flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprintln(flags.Output(), artifactUsage) }
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if command == "create" && flags.NArg() != 1 || command == "update" && flags.NArg() != 2 {
		return errors.New(artifactUsage)
	}
	session := os.Getenv("BBFLOW_SESSION")
	if session == "" {
		return errors.New("run this command in a bbflow session or set BBFLOW_SESSION to its ID")
	}
	path := flags.Arg(flags.NArg() - 1)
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
	if command == "create" {
		link, err = client.Call(target, rpc.WorkspaceServiceClient.ArtifactCreate, &pb.ArtifactCreateRequest{Session: session, Html: data})
	} else {
		link, err = client.Call(target, rpc.WorkspaceServiceClient.ArtifactUpdate, &pb.ArtifactUpdateRequest{Session: session, Id: flags.Arg(0), Html: data})
	}
	if err != nil {
		return err
	}
	fmt.Println(link.Url)
	return nil
}
