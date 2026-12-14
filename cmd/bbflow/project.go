package main

import (
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"

	"bbflow/internal/client"
	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/history"
)

const projectUsage = `Usage:
  bbflow [--dir DIR] project list [--json]
  bbflow [--dir DIR] project show NAME
  bbflow [--dir DIR] project add NAME PATH
  bbflow [--dir DIR] project edit [--name NEW_NAME] [--folder PATH] NAME
  bbflow [--dir DIR] project remove [--yes] NAME

Use a unique name. Names ignore case for ASCII letters.
list prints names and folders. show prints the project as JSON.
add saves an existing folder. edit changes the name, folder, or both.
Only new project drafts use the new folder. Existing workspaces stay in place.
remove keeps files, sessions, and running processes.`

// Keep each list entry on one line, even when a path contains a tab or a newline.
func listField(text string) string {
	if strings.ContainsFunc(text, unicode.IsControl) {
		return fmt.Sprintf("%q", text)
	}
	return text
}

// Match the NOCASE collation of the unique index in SQLite.
func nameKey(name string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, strings.TrimSpace(name))
}

func listProjects(target client.Target) ([]history.Project, error) {
	reply, err := client.Call(target, rpc.WorkspaceServiceClient.ProjectList, &pb.ProjectListRequest{})
	if err != nil {
		return nil, err
	}
	projects := make([]history.Project, 0, len(reply.Projects))
	for _, p := range reply.Projects {
		projects = append(projects, bridge.FromProject(p))
	}
	return projects, nil
}

func findProject(projects []history.Project, name string) (history.Project, error) {
	key := nameKey(name)
	for _, p := range projects {
		if nameKey(p.Name) == key {
			return p, nil
		}
	}
	return history.Project{}, fmt.Errorf("project %q does not exist", name)
}

// The CLI resolves relative paths. The server expands ~ and checks the folder.
func projectPath(path string) (string, error) {
	if path == "" {
		return "", errors.New("provide a project folder")
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		return path, nil
	}
	return filepath.Abs(path)
}

func projectCommand(target client.Target, args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Println(projectUsage)
		return nil
	}
	action := args[0]
	flags := flag.NewFlagSet("project "+action, flag.ContinueOnError)
	flags.Usage = func() { fmt.Println(projectUsage) }
	var json, yes bool
	var edit pb.ProjectEditRequest
	want := 1
	switch action {
	case "list":
		want = 0
		flags.BoolVar(&json, "json", false, "print JSON")
	case "show":
	case "edit":
		flags.Func("name", "new project name", func(name string) error {
			name = strings.TrimSpace(name)
			if name == "" {
				return errors.New("provide a project name")
			}
			edit.Name = &name
			return nil
		})
		flags.Func("folder", "existing folder", func(path string) error {
			folder, err := projectPath(path)
			if err != nil {
				return err
			}
			edit.Workspace = &folder
			return nil
		})
	case "add":
		want = 2
	case "remove":
		flags.BoolVar(&yes, "yes", false, "skip confirmation")
	default:
		return fmt.Errorf("unknown project command %q\n%s", action, projectUsage)
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != want || (action == "edit" && flags.NFlag() == 0) {
		return errors.New(projectUsage)
	}
	if action == "add" {
		name := strings.TrimSpace(flags.Arg(0))
		if name == "" {
			return errors.New("provide a project name")
		}
		path, err := projectPath(flags.Arg(1))
		if err != nil {
			return err
		}
		added, err := client.Call(target, rpc.WorkspaceServiceClient.ProjectAdd, &pb.ProjectAddRequest{Name: name, Workspace: path})
		if err != nil {
			return err
		}
		fmt.Printf("Added project %q.\n", added.Name)
		return nil
	}
	projects, err := listProjects(target)
	if err != nil {
		return err
	}
	if action == "list" {
		if json {
			return printJSON(projects)
		}
		for _, p := range projects {
			fmt.Printf("%s\t%s\n", p.Name, listField(p.Workspace))
		}
		return nil
	}
	p, err := findProject(projects, flags.Arg(0))
	if err != nil {
		return err
	}
	switch action {
	case "show":
		return printJSON(p)
	case "edit":
		edit.Project = string(p.ID)
		_, err = client.Call(target, rpc.WorkspaceServiceClient.ProjectEdit, &edit)
		if err == nil {
			fmt.Printf("Updated project %q.\n", p.Name)
		}
	case "remove":
		if !yes {
			fmt.Printf("Remove project %q? Its sessions become standalone. Files and processes stay in place.\n", p.Name)
			if err = confirm("project removal"); err != nil {
				return err
			}
		}
		_, err = client.Call(target, rpc.WorkspaceServiceClient.ProjectRemove, &pb.ProjectRemoveRequest{Project: string(p.ID)})
		if err == nil {
			fmt.Printf("Removed project %q.\n", p.Name)
		}
	}
	return err
}
