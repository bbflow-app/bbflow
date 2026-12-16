package server

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"bbflow/internal/history"
	"bbflow/internal/protocol"
	agent "bbflow/internal/runtime"
)

func managedWorktree(session history.Session, dir string) *history.Worktree {
	w := session.Worktree
	if w != nil && w.State == history.WorktreeReady && w.Commit != "" && within(w.Path, dir) {
		return w
	}
	return nil
}

// Read branch tips only when the user opens the base picker. Keep full refs so a
// local branch named origin/main stays distinct from the remote-tracking branch.
func (s *Server) workspaceBases(ctx context.Context, id history.SessionID) (protocol.WorkspaceBases, error) {
	var result protocol.WorkspaceBases
	session, err := s.store.Session(id)
	if err != nil {
		return result, err
	}
	dir, err := agent.Canonical(session.Workspace)
	if err != nil {
		return result, err
	}
	if w := managedWorktree(session, dir); w != nil {
		result.WorktreeCommit = w.Commit
	}
	result.Selected, err = s.store.DiffBase(id)
	if err != nil {
		return result, err
	}
	out, more, err := gitRead(ctx, dir, 1<<20, "for-each-ref", "--format=%(refname)%09%(objectname)%09%(symref)", "refs/heads", "refs/remotes")
	if err != nil {
		return result, err
	}
	result.Truncated = more
	for line := range strings.SplitSeq(string(out), "\n") {
		ref, rest, _ := strings.Cut(line, "\t")
		commit, symbolic, ok := strings.Cut(rest, "\t")
		if !ok || symbolic != "" || !utf8.ValidString(ref) {
			continue
		}
		result.Branches = append(result.Branches, protocol.DiffBranch{Ref: ref, Commit: commit})
	}
	return result, nil
}

var commitPrefix = regexp.MustCompile(`^[0-9a-fA-F]{4,64}$`)

func branchRef(ref string) bool {
	return strings.HasPrefix(ref, "refs/heads/") || strings.HasPrefix(ref, "refs/remotes/")
}

func (s *Server) setWorkspaceBase(ctx context.Context, id history.SessionID, base string) (string, error) {
	session, err := s.store.Session(id)
	if err != nil {
		return "", err
	}
	dir, err := agent.Canonical(session.Workspace)
	if err != nil {
		return "", err
	}
	switch {
	case base == "":
		// Clear the override, even if the previous branch or commit is gone.
	case branchRef(base):
		if _, _, err := gitRead(ctx, dir, 4096, "check-ref-format", base); err != nil {
			return "", errors.New("invalid branch name")
		}
		resolved, err := mergeBase(ctx, dir, "HEAD", base)
		if err != nil {
			return "", err
		}
		if resolved == nil {
			return "", errors.New("the branch is missing or has no common commit with HEAD")
		}
	case commitPrefix.MatchString(base):
		// Resolve only object IDs. A branch with a hexadecimal name must not
		// turn an unknown ID into a valid selection.
		out, more, err := gitRead(ctx, dir, 256, "rev-parse", "--disambiguate="+strings.ToLower(base))
		if err != nil {
			return "", err
		}
		ids := strings.Fields(string(out))
		if more || len(ids) != 1 {
			return "", errors.New("no unique commit matches that ID")
		}
		base = ids[0]
		kind, _, err := gitRead(ctx, dir, 64, "cat-file", "-t", base)
		if err != nil || string(kind) != "commit\n" {
			return "", errors.New("the ID must name a commit")
		}
	default:
		return "", errors.New("select a branch or enter a commit ID")
	}
	return base, s.store.SaveDiffBase(id, base)
}

func mergeBase(ctx context.Context, dir, head, ref string) (*protocol.Base, error) {
	tip, err := revision(ctx, dir, ref)
	if err != nil || tip == "" || head == "" {
		return nil, err
	}
	out, _, err := gitRead(ctx, dir, 4096, "merge-base", head, tip)
	if isQuietMiss(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	branch := strings.TrimPrefix(strings.TrimPrefix(ref, "refs/remotes/"), "refs/heads/")
	return &protocol.Base{Commit: strings.TrimSpace(string(out)), Branch: branch}, nil
}

func defaultBranch(ctx context.Context, dir string) (string, error) {
	out, _, err := gitRead(ctx, dir, 4096, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD")
	if err != nil && !isQuietMiss(err) {
		return "", err
	}
	if ref := strings.TrimSpace(string(out)); ref != "" {
		if tip, err := revision(ctx, dir, ref); err != nil || tip != "" {
			return ref, err
		}
	}
	return "refs/heads/main", nil
}

// A worktree keeps its creation commit even when the diff follows a branch.
// Resolve named launch branches in the repository. Never evaluate HEAD or a
// revision expression again as a moving branch in the new checkout.
func resolveBase(ctx context.Context, dir, head string, w *history.Worktree, selected string) (*protocol.Base, string, error) {
	ref := selected
	fromHead := w != nil && (w.Base == "HEAD" || w.Base == "@")
	if ref == "" {
		switch {
		case w == nil || fromHead:
			var err error
			ref, err = defaultBranch(ctx, dir)
			if err != nil {
				return nil, "", err
			}
		case w.Base != "" && !commitPrefix.MatchString(w.Base):
			out, _, err := gitRead(ctx, dir, 4096, "rev-parse", "--verify", "--quiet", "--symbolic-full-name", "--end-of-options", w.Base)
			if err != nil && !isQuietMiss(err) {
				return nil, "", err
			}
			if name := strings.TrimSpace(string(out)); branchRef(name) {
				ref = name
			}
		}
	}
	warning := ""
	if branchRef(ref) {
		base, err := mergeBase(ctx, dir, head, ref)
		if err != nil {
			return nil, "", err
		}
		if selected == "" && w == nil {
			if base != nil && base.Commit == head {
				base = nil
			}
			return base, "", nil
		}
		if base != nil {
			// HEAD can be a feature branch. Do not widen its diff to include
			// commits that already existed at worktree creation.
			if selected == "" && w != nil && fromHead && base.Commit != w.Commit {
				_, _, err = gitRead(ctx, dir, 4096, "merge-base", "--is-ancestor", w.Commit, base.Commit)
				if isQuietMiss(err) {
					base = nil
				} else if err != nil {
					return nil, "", err
				}
			}
			if base != nil {
				return base, "", nil
			}
		} else if selected != "" {
			warning = fmt.Sprintf("Cannot find a merge base with %s.", ref)
		}
	} else if selected != "" {
		commit, err := revision(ctx, dir, selected)
		if err != nil {
			return nil, "", err
		}
		if commit != "" {
			return &protocol.Base{Commit: commit, Fixed: w == nil || commit != w.Commit}, "", nil
		}
		warning = "The selected commit is unavailable."
	}
	if w != nil {
		commit, err := revision(ctx, dir, w.Commit)
		if err != nil {
			return nil, "", err
		}
		if commit != "" {
			if warning != "" {
				warning += " Using the worktree base."
			}
			return &protocol.Base{Commit: commit}, warning, nil
		}
		warning = "The worktree base is unavailable."
	}
	return nil, warning, nil
}
