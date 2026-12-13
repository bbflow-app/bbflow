package history

import (
	"database/sql"
	"encoding/json"
	"reflect"
	"slices"

	"bbflow/internal/plugin"
)

// Preferences reads only the scalar settings. It skips the ordered lists and manifests.
func (s *Store) Preferences() (Settings, error) {
	return preferences(s.db.QueryRow(preferencesSQL))
}

const preferencesSQL = `SELECT revision,appearance,coalesce(default_tool_id,''),shell_enabled=0,
 default_mode='chat',use_worktree,git_base,coalesce(title_plugin_id,'none'),title_model,title_effort,
 check_tools,check_updates,port,remote_enabled,remote_host,remote_login FROM settings WHERE id=1`

func preferences(row *sql.Row) (Settings, error) {
	var s Settings
	err := row.Scan(&s.Revision, &s.Appearance, &s.DefaultTool, &s.ShellOff, &s.Chat, &s.Worktree, &s.Base, &s.TitleTool, &s.TitleModel, &s.TitleEffort, &s.CheckTools, &s.UpdateCheck, &s.Port, &s.RemoteOn, &s.RemoteHost, &s.RemoteLogin)
	return s, err
}

// Settings reads one consistent revision across all configuration tables.
func (s *Store) Settings() (Settings, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Settings{}, err
	}
	defer tx.Rollback()
	return loadSettings(tx)
}

func eachRow(tx *sql.Tx, q string, scan func(*sql.Rows) error, args ...any) error {
	rows, err := tx.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err = scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// ToolSettings skips the prompt lists for launch and availability checks.
func (s *Store) ToolSettings() (Settings, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Settings{}, err
	}
	defer tx.Rollback()
	return loadTools(tx)
}

func loadSettings(tx *sql.Tx) (Settings, error) {
	s, err := loadTools(tx)
	if err != nil {
		return s, err
	}
	s.Prompts = []Prompt{}
	s.PromptGroups = []PromptGroup{}
	err = eachRow(tx, "SELECT id,name FROM prompt_groups ORDER BY position", func(r *sql.Rows) error {
		var g PromptGroup
		if err := r.Scan(&g.ID, &g.Name); err != nil {
			return err
		}
		s.PromptGroups = append(s.PromptGroups, g)
		return nil
	})
	if err != nil {
		return s, err
	}
	err = eachRow(tx, "SELECT id,name,text,coalesce(group_id,'') FROM prompts ORDER BY position", func(r *sql.Rows) error {
		var p Prompt
		if err := r.Scan(&p.ID, &p.Name, &p.Text, &p.Group); err != nil {
			return err
		}
		s.Prompts = append(s.Prompts, p)
		return nil
	})
	return s, err
}

func loadTools(tx *sql.Tx) (Settings, error) {
	s, err := preferences(tx.QueryRow(preferencesSQL))
	if err != nil {
		return s, err
	}
	s.Tools = []Tool{}
	s.Plugins = []plugin.Manifest{}
	indices := map[string]int{}
	err = eachRow(tx, "SELECT id,plugin_id,origin,name,enabled,path,command,first_message,coalesce(default_profile_id,'') FROM tools ORDER BY position", func(r *sql.Rows) error {
		t := Tool{Profiles: []Profile{}}
		if err := r.Scan(&t.ID, &t.Type, &t.Origin, &t.Name, &t.Enabled, &t.Path, &t.Command, &t.FirstMessage, &t.DefaultProfile); err != nil {
			return err
		}
		indices[t.ID] = len(s.Tools)
		s.Tools = append(s.Tools, t)
		return nil
	})
	if err != nil {
		return s, err
	}
	err = eachRow(tx, "SELECT tool_id,id,name,model,effort,permission FROM tool_profiles ORDER BY tool_id,position", func(r *sql.Rows) error {
		var id string
		var p Profile
		if err := r.Scan(&id, &p.ID, &p.Name, &p.Model, &p.Effort, &p.Permission); err != nil {
			return err
		}
		t := &s.Tools[indices[id]]
		t.Profiles = append(t.Profiles, p)
		return nil
	})
	if err != nil {
		return s, err
	}
	err = eachRow(tx, "SELECT manifest FROM external_plugins ORDER BY position", func(r *sql.Rows) error {
		var b []byte
		var m plugin.Manifest
		if err := r.Scan(&b); err != nil {
			return err
		}
		if err := json.Unmarshal(b, &m); err != nil {
			return err
		}
		s.Plugins = append(s.Plugins, m)
		return nil
	})
	return s, err
}

// saveSettings replaces changed lists under the same revision guard. SetDraftMode
// owns default_mode and can change it without advancing the revision.
func saveSettings(tx *sql.Tx, old, s Settings) (Settings, error) {
	result, err := tx.Exec(`UPDATE settings SET revision=revision+1,appearance=?,default_tool_id=nullif(?,''),
 shell_enabled=?,use_worktree=?,git_base=?,title_plugin_id=nullif(?,'none'),title_model=?,title_effort=?,
 check_updates=?,port=?,remote_enabled=?,remote_host=?,remote_login=? WHERE id=1 AND revision=?`,
		s.Appearance, s.DefaultTool, !s.ShellOff, s.Worktree, s.Base, s.TitleTool, s.TitleModel, s.TitleEffort, s.UpdateCheck, s.Port, s.RemoteOn, s.RemoteHost, s.RemoteLogin, s.Revision)
	if err = revisionChanged(result, err); err != nil {
		return s, err
	}
	if !reflect.DeepEqual(old.Tools, s.Tools) {
		if _, err = tx.Exec("DELETE FROM tool_profiles; DELETE FROM tools"); err != nil {
			return s, err
		}
		for i, t := range s.Tools {
			if _, err = tx.Exec("INSERT INTO tools VALUES(?,?,?,?,?,?,?,?,?,nullif(?,''))", t.ID, i, t.Type, t.Origin, t.Name, t.Enabled, t.Path, t.Command, t.FirstMessage, t.DefaultProfile); err != nil {
				return s, err
			}
			for j, p := range t.Profiles {
				if _, err = tx.Exec("INSERT INTO tool_profiles VALUES(?,?,?,?,?,?,?)", t.ID, p.ID, j, p.Name, p.Model, p.Effort, p.Permission); err != nil {
					return s, err
				}
			}
		}
	}
	if !slices.Equal(old.Prompts, s.Prompts) || !slices.Equal(old.PromptGroups, s.PromptGroups) {
		if _, err = tx.Exec("DELETE FROM prompts; DELETE FROM prompt_groups"); err != nil {
			return s, err
		}
		for i, g := range s.PromptGroups {
			if _, err = tx.Exec("INSERT INTO prompt_groups VALUES(?,?,?)", g.ID, i, g.Name); err != nil {
				return s, err
			}
		}
		for i, p := range s.Prompts {
			if _, err = tx.Exec("INSERT INTO prompts VALUES(?,?,nullif(?,''),?,?)", p.ID, i, p.Group, p.Name, p.Text); err != nil {
				return s, err
			}
		}
	}
	// A settings save upgrades any remaining version 1 manifests.
	var upgrade bool
	if len(s.Plugins) > 0 {
		if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM external_plugins WHERE manifest->>'apiVersion'=1)").Scan(&upgrade); err != nil {
			return s, err
		}
	}
	if upgrade || !reflect.DeepEqual(old.Plugins, s.Plugins) {
		if _, err = tx.Exec("DELETE FROM external_plugins"); err != nil {
			return s, err
		}
		for i, m := range s.Plugins {
			b, err := json.Marshal(m)
			if err != nil {
				return s, err
			}
			if _, err = tx.Exec(`INSERT INTO external_plugins VALUES(?,?,?)`, m.ID, i, string(b)); err != nil {
				return s, err
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return s, err
	}
	s.Revision++
	return s, nil
}

func (s *Store) finishCheck(settings Settings) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	result, err := tx.Exec("UPDATE settings SET check_tools=0 WHERE id=1 AND revision=? AND check_tools", settings.Revision)
	if err != nil {
		return false, err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	for _, t := range settings.Tools {
		if t.Enabled {
			if _, err = tx.Exec("UPDATE tools SET enabled=1 WHERE id=? AND enabled=0", t.ID); err != nil {
				return false, err
			}
		}
	}
	return true, tx.Commit()
}

func preparationData(p Preparation) ([]byte, error) {
	p.Chat = false
	return json.Marshal(p)
}
