package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/crewhatch/crewhatch/internal/protocol"
)

const jobTime = time.Hour

// aboutCommits keeps an agent from reporting that its work isn't committed,
// which people and teammates would then believe.
const aboutCommits = "\n\nNote from Crewhatch: you are already on a new branch of your own. When you finish, the app commits every change you made to it. Don't commit, and don't say in your report whether anything was committed."

// left is written beside a job's files, so work can be saved after a crash.
type left struct{ Repo, Task string }

func (c *Config) jobDir(id string) string { return filepath.Join(c.dir, "jobs", id) }

// Salvage saves the work of jobs that were cut off when the runner last stopped.
func (c *Config) Salvage(ctx context.Context) {
	notes, _ := filepath.Glob(filepath.Join(c.dir, "jobs", "*.json"))
	for _, note := range notes {
		var l left
		data, err := os.ReadFile(note)
		dir := strings.TrimSuffix(note, ".json")
		if err != nil || json.Unmarshal(data, &l) != nil {
			continue
		}
		if _, err := os.Stat(dir); err == nil {
			if save(ctx, dir, message(l.Task, "Unfinished")) != nil || removeWorktree(ctx, l.Repo, dir) != nil {
				continue // leave the files where they are
			}
		}
		os.Remove(note)
	}
}

func message(task, prefix string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(task), "\n")
	if r := []rune(first); len(r) > 68 {
		first = string(r[:67]) + "…"
	}
	if prefix != "" {
		first = prefix + ": " + first
	}
	return first + "\n\nRequested in Crewhatch."
}

// work runs one job from start to finish and reports it through say.
func (c *Config) work(ctx context.Context, m protocol.Message, have []Installed, say func(protocol.Message)) {
	n := 0
	home, _ := os.UserHomeDir()
	dir := c.jobDir(m.JobID)
	note := func(kind, text string) {
		n++
		say(protocol.Message{Type: protocol.JobEvent, JobID: m.JobID, N: n, Kind: kind, Text: tidy(text, dir, home)})
	}
	end := func(status, summary, branch, diff string) {
		say(protocol.Message{Type: protocol.JobFinished, JobID: m.JobID, Status: status, Summary: tidy(summary, dir, home), Branch: branch, Diffstat: diff})
	}
	// The server's word isn't enough: this computer checks its own list again.
	repo, a := c.Repo(m.Repo), agent(m.Agent)
	if repo == nil || a == nil {
		end("failed", "This computer doesn't allow that repository or agent.", "", "")
		return
	}
	mine := pick(have, m.Agent)
	switch {
	case mine == nil:
		end("failed", a.Name+" is no longer installed on this computer.", "", "")
		return
	case mine.Problem != "":
		end("failed", a.Name+" can't work on this computer yet. "+mine.Problem+" Then restart the runner.", "", "")
		return
	case !mine.Offers(m.Model, m.Effort):
		end("failed", a.Name+" on this computer doesn't offer "+strings.TrimSpace(m.Model+" "+m.Effort)+" now. Start the job again with another model.", "", "")
		return
	}

	calm := context.WithoutCancel(ctx) // saving work still happens after Stop
	branch := branchName(m.Task, m.JobID)
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		end("failed", "Couldn't make a folder for this job.", "", "")
		return
	}
	mark, _ := json.Marshal(left{repo.Path, m.Task})
	if err := os.WriteFile(dir+".json", mark, 0o600); err != nil {
		end("failed", "Couldn't make a folder for this job.", "", "")
		return
	}
	base, err := worktree(calm, repo.Path, dir, branch)
	if err != nil {
		os.Remove(dir + ".json")
		end("failed", "Couldn't make a branch. "+err.Error(), "", "")
		return
	}
	say(protocol.Message{Type: protocol.JobStarted, JobID: m.JobID, Branch: branch})
	with := a.Name
	if m.Model != "" {
		with += " with " + m.Model
	}
	if m.Effort != "" {
		with += ", " + m.Effort + " effort,"
	}
	note("note", fmt.Sprintf("%s started on a new branch from %s at %s", with, branchOf(calm, repo.Path), base[:7]))

	runCtx, cancel := context.WithTimeout(ctx, jobTime)
	defer cancel()
	do := runAgent
	if a.Read == nil {
		do = runACP
	}
	last, problem := do(runCtx, mine.path, a, job{dir: dir, repo: repo, task: m.Task + aboutCommits, model: m.Model, effort: m.Effort}, func(kind, text string) { note(kind, short(text)) })

	prefix := ""
	if problem != "" || ctx.Err() != nil {
		prefix = "Unfinished"
	}
	if err := save(calm, dir, message(m.Task, prefix)); err != nil {
		// Never remove the only copy of the work.
		end("failed", "The work couldn't be saved to a branch, so its files were kept on this computer. "+err.Error(), branch, "")
		return
	}
	diff, _ := git(calm, dir, "diff", "--stat", base, "HEAD")
	head, _ := git(calm, dir, "rev-parse", "HEAD")
	if removeWorktree(calm, repo.Path, dir) == nil {
		os.Remove(dir + ".json")
	}
	if head == base {
		git(calm, repo.Path, "branch", "-D", branch)
		branch = ""
	}
	switch {
	case ctx.Err() != nil:
		end("stopped", "Stopped before it finished.", branch, diff)
	case errors.Is(runCtx.Err(), context.DeadlineExceeded):
		end("failed", "Stopped after one hour, the limit for a job.", branch, diff)
	case problem != "":
		end("failed", problem, branch, diff)
	default:
		if last == "" {
			last = "Finished."
		}
		end("done", last, branch, diff)
	}
}

func runAgent(ctx context.Context, program string, a *Agent, j job, note func(kind, text string)) (last, problem string) {
	cmd := exec.CommandContext(ctx, program, a.Args(j)...)
	cmd.Dir = j.dir
	cmd.Stdin = strings.NewReader(j.task) // not an argument, so it can't be read as an option
	cmd.Env = agentEnv(a.env(j.repo)...)
	ownGroup(cmd)
	cmd.WaitDelay = 5 * time.Second
	var errs tail
	cmd.Stderr = &errs
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		return "", a.Name + " couldn't be started. " + err.Error()
	}
	defer killGroup(cmd) // anything it left running
	go func() {          // a program that ignores a polite stop
		<-ctx.Done()
		if errors.Is(ctx.Err(), context.Canceled) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			time.Sleep(3 * time.Second)
			killGroup(cmd)
		}
	}()
	read := bufio.NewReaderSize(out, 1<<16)
	for {
		line, err := read.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			events, l, p := a.Read(line)
			for _, e := range events {
				note(e.Kind, e.Text)
			}
			if l != "" {
				last = l
			}
			if p != "" {
				problem = p
			}
		}
		if err != nil {
			break
		}
	}
	if err := cmd.Wait(); err != nil && problem == "" {
		problem = a.Name + " stopped with an error."
		if s := strings.TrimSpace(errs.String()); s != "" {
			problem += "\n" + s
		}
	}
	return last, problem
}

func short(s string) string {
	if r := []rune(s); len(r) > 1500 {
		return string(r[:1500]) + "…"
	}
	return s
}

// tail keeps only the end of what is written to it.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 2000 {
		t.b = append([]byte{}, t.b[len(t.b)-2000:]...)
	}
	return len(p), nil
}

func (t *tail) String() string { return strings.ToValidUTF8(string(t.b), "") }
