package history

import (
	"database/sql"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Project struct {
	ID        ProjectID `json:"id"`
	Name      string    `json:"name"`
	Workspace string    `json:"workspace"`
	Created   string    `json:"created"`
}

func validName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 200 || strings.ContainsFunc(name, unicode.IsControl) {
		return "", errors.New("use a name of 1–200 characters without control characters")
	}
	return name, nil
}

func (s *Store) Projects() ([]Project, error) {
	rows, err := s.db.Query(`SELECT id,name,workspace,created FROM projects
 ORDER BY position`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Project{}
	for rows.Next() {
		var p Project
		if err := rows.Scan(&p.ID, &p.Name, &p.Workspace, &p.Created); err != nil {
			return nil, err
		}
		result = append(result, p)
	}
	return result, rows.Err()
}

func (s *Store) Project(id ProjectID) (Project, error) {
	var p Project
	err := s.db.QueryRow("SELECT id,name,workspace,created FROM projects WHERE id=?", id).Scan(&p.ID, &p.Name, &p.Workspace, &p.Created)
	if errors.Is(err, sql.ErrNoRows) {
		err = errors.New("project not found")
	}
	return p, err
}

func (s *Store) CreateProject(name, workspace string) (Project, error) {
	name, err := validName(name)
	if err != nil {
		return Project{}, err
	}
	p := Project{ID: ProjectID(ID()), Name: name, Workspace: workspace, Created: Now()}
	_, err = s.db.Exec(`INSERT INTO projects(id,name,workspace,created,position)
 SELECT ?,?,?,?,coalesce(max(position)+1,0) FROM projects`, p.ID, p.Name, p.Workspace, p.Created)
	return p, projectWriteError(err)
}

func projectWriteError(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: projects.name") {
		return errors.New("a project with this name already exists")
	}
	return err
}

func changedRow(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return errors.New("item not found")
	}
	return err
}

// EditProject keeps each omitted field, including changes from another view.
func (s *Store) EditProject(id ProjectID, name, workspace *string) error {
	if name != nil {
		trimmed, err := validName(*name)
		if err != nil {
			return err
		}
		name = &trimmed
	}
	return projectWriteError(changedRow(s.db.Exec(`UPDATE projects SET name=coalesce(?,name),
 workspace=coalesce(?,workspace) WHERE id=?`, name, workspace, id)))
}

// MoveProject swaps two positions in one statement. A removal can leave a gap,
// so find the neighbor by row number in the current order.
func (s *Store) MoveProject(id ProjectID, step int32) error {
	if step != -1 && step != 1 {
		return errors.New("project step must be -1 or 1")
	}
	result, err := s.db.Exec(`WITH ordered AS MATERIALIZED (
   SELECT id, position, row_number() OVER (ORDER BY position) AS n FROM projects
 )
 UPDATE projects SET position = CASE WHEN projects.id = a.id THEN b.position ELSE a.position END
 FROM ordered a JOIN ordered b ON b.n = a.n + ?
 WHERE a.id = ? AND projects.id IN (a.id, b.id)`, step, id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return errors.New("project or adjacent project not found")
	}
	return err
}

// Foreign keys detach sessions without deleting their history or workspace paths.
func (s *Store) RemoveProject(id ProjectID) error {
	return changedRow(s.db.Exec("DELETE FROM projects WHERE id=?", id))
}

// RenameSession sets the user title. An empty title removes it, and the session shows
// its derived title again.
func (s *Store) RenameSession(id SessionID, title string) error {
	var err error
	if strings.TrimSpace(title) == "" {
		title = ""
	} else if title, err = validName(title); err != nil {
		return err
	}
	return changedRow(s.db.Exec("UPDATE sessions SET title=? WHERE id=?", title, id))
}
