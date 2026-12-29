package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"
)

func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	var errs strings.Builder
	cmd.Stderr = &errs
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(errs.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

// AddRepo checks a folder and returns the repository it belongs to.
func AddRepo(ctx context.Context, path string) (*Repo, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	top, err := git(ctx, path, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, fmt.Errorf("%s isn't a git repository", path)
	}
	if _, err := git(ctx, top, "rev-parse", "HEAD"); err != nil {
		return nil, errors.New("this repository has no commits yet, so there is nothing to branch from")
	}
	return &Repo{Name: filepath.Base(top), Path: top}, nil
}

func branchOf(ctx context.Context, path string) string {
	b, err := git(ctx, path, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ""
	}
	return b
}

// branchName makes a readable branch such as crewhatch/fix-login-3fa9c1.
func branchName(task, job string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(task), "\n")
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(first) {
		if r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			if dash && b.Len() > 30 {
				break // long enough, and this is the end of a word
			}
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		} else {
			dash = true
		}
		if b.Len() >= 40 {
			break
		}
	}
	id := strings.ReplaceAll(job, "-", "")
	if len(id) > 6 {
		id = id[:6]
	}
	if b.Len() == 0 {
		return "crewhatch/job-" + id
	}
	return "crewhatch/" + strings.TrimRight(b.String(), "-") + "-" + id
}

// worktree gives a job its own copy of the files on a new branch, so it can't
// touch what the owner has open.
func worktree(ctx context.Context, repo, dir, branch string) (base string, err error) {
	if base, err = git(ctx, repo, "rev-parse", "HEAD"); err != nil {
		return "", err
	}
	_, err = git(ctx, repo, "worktree", "add", "-b", branch, dir, base)
	return base, err
}

// save commits whatever the agent left. The repository's own commit hooks and
// signing are skipped, because they can wait for a person who isn't there.
func save(ctx context.Context, dir, message string) error {
	if _, err := git(ctx, dir, "add", "-A"); err != nil {
		return err
	}
	if _, err := git(ctx, dir, "diff", "--cached", "--quiet"); err == nil {
		return nil // nothing to save
	}
	args := []string{"-c", "commit.gpgsign=false"}
	if who, err := git(ctx, dir, "config", "user.email"); err != nil || who == "" {
		args = append(args, "-c", "user.name=Crewhatch", "-c", "user.email=runner@crewhatch.invalid")
	}
	_, err := git(ctx, dir, append(args, "commit", "--no-verify", "-m", message)...)
	return err
}

func removeWorktree(ctx context.Context, repo, dir string) error {
	_, err := git(ctx, repo, "worktree", "remove", "--force", dir)
	return err
}
