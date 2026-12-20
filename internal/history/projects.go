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

// ReorderProjects changes only positions. Reject a stale list if another view
// added or removed a project while the user arranged the rows.
func (s *Store) ReorderProjects(ids []ProjectID) error {
	return reorder(s.db, ids, "SELECT count(*) FROM projects", "UPDATE projects SET position=? WHERE id=?",
		"project list changed. Reopen Reorder projects and try again")
}

// Save the order only if the request names every current item exactly once.
func reorder[ID ~string](db *sql.DB, ids []ID, countQuery, update, stale string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var count int
	if err := tx.QueryRow(countQuery).Scan(&count); err != nil {
		return err
	}
	changed := errors.New(stale)
	if count != len(ids) {
		return changed
	}
	seen := make(map[ID]bool, count)
	for position, id := range ids {
		if seen[id] {
			return errors.New("duplicate ID")
		}
		seen[id] = true
		result, err := tx.Exec(update, position, id)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return changed
		}
	}
	return tx.Commit()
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
