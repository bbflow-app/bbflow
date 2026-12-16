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
		head, err := revision(ctx, dir, "HEAD")
		if err != nil {
			return "", err
		}
		resolved, err := mergeBase(ctx, dir, head, base)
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

// Only follow a branch that the launch name identifies directly. Expressions
// such as @{u} depend on the checkout. On a case-insensitive file system,
// even "head" can resolve to the branch of the main checkout.
func launchBranch(ctx context.Context, dir, name string) (string, error) {
	if name == "" || commitPrefix.MatchString(name) || strings.Contains(name, "@{") || strings.ContainsAny(name, "~^:") {
		return "", nil
	}
	out, _, err := gitRead(ctx, dir, 4096, "rev-parse", "--verify", "--quiet", "--symbolic-full-name", "--end-of-options", name)
	if err != nil && !isQuietMiss(err) {
		return "", err
	}
	ref := strings.TrimSpace(string(out))
	if branchRef(ref) && (ref == name || ref == "refs/"+name || ref == "refs/heads/"+name || ref == "refs/remotes/"+name) {
		return ref, nil
	}
	return "", nil
}

// A worktree keeps its creation commit even when the diff follows a branch.
func resolveBase(ctx context.Context, dir, head string, w *history.Worktree, selected string) (*protocol.Base, string, error) {
	ref := selected
	fromHead := w != nil && (w.Base == "HEAD" || w.Base == "@")
	if ref == "" {
		var err error
		if w == nil || fromHead {
			ref, err = defaultBranch(ctx, dir)
		} else {
			ref, err = launchBranch(ctx, dir, w.Base)
		}
		if err != nil {
			return nil, "", err
		}
	}
	const unavailable = "The worktree base is unavailable."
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
			if selected != "" || w == nil || !fromHead || base.Commit == w.Commit {
				return base, "", nil
			}
			start, err := revision(ctx, dir, w.Commit)
			if err != nil || start == "" {
				return nil, unavailable, err
			}
			_, _, err = gitRead(ctx, dir, 4096, "merge-base", "--is-ancestor", start, base.Commit)
			if isQuietMiss(err) {
				return &protocol.Base{Commit: start}, "", nil
			}
			return base, "", err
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
		warning = unavailable
	}
	return nil, warning, nil
}
