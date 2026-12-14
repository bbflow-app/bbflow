package server

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"bbflow/internal/history"
	agent "bbflow/internal/runtime"
)

func expandWorkspace(workspace string) (string, error) {
	if workspace == "~" || strings.HasPrefix(workspace, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve workspace home directory: %w", err)
		}
		workspace = filepath.Join(home, strings.TrimPrefix(workspace[1:], "/"))
	}
	if !filepath.IsAbs(workspace) {
		return "", errors.New("use an absolute workspace path or ~/path from the server's home directory")
	}
	return workspace, nil
}

func (s *Server) projectFolder(id history.ProjectID, workspace string) (string, error) {
	path, err := expandWorkspace(workspace)
	if err != nil {
		return "", err
	}
	path, err = agent.Canonical(path)
	if err != nil {
		return "", err
	}
	projects, err := s.store.Projects()
	if err != nil {
		return "", err
	}
	for _, p := range projects {
		if p.ID != id && p.Workspace == path {
			return "", fmt.Errorf("this folder already belongs to project %q", p.Name)
		}
	}
	return path, nil
}

func (s *Server) addProject(name, workspace string) (history.Project, error) {
	path, err := s.projectFolder("", workspace)
	if err != nil {
		return history.Project{}, err
	}
	if strings.TrimSpace(name) == "" {
		name = filepath.Base(path)
	}
	return s.store.CreateProject(name, path)
}

func (s *Server) editProject(id history.ProjectID, name, workspace *string) error {
	if workspace != nil {
		path, err := s.projectFolder(id, *workspace)
		if err != nil {
			return err
		}
		workspace = &path
	}
	return s.store.EditProject(id, name, workspace)
}
