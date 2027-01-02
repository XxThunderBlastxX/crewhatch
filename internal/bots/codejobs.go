package bots

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/crewhatch/crewhatch/internal/db"
	"github.com/crewhatch/crewhatch/internal/model"
)

// A model that reads about finished coding jobs can start to write such news
// itself instead of using its tool. So the app tells it about jobs in its own
// voice, lists the ones that exist, and takes out any the model made up.

var jobStates = map[string]string{
	"proposed": "is waiting for a person to press Start", "queued": "is waiting for the computer", "running": "is running",
	"done": "is finished", "failed": "didn't finish", "stopped": "was stopped",
}

func jobState(j *db.Job) string {
	if j.Status == "stopped" && j.StartedAt == nil {
		return "was turned down or stopped before it started, so nothing ran"
	}
	return jobStates[j.Status]
}

func jobBranch(j *db.Job) string {
	switch {
	case j.Branch != "" && j.Status == "done":
		return " Branch: " + j.Branch + ". The app committed the changes there; nobody merged them yet, as far as the app knows."
	case j.Branch != "":
		return " Branch: " + j.Branch + "."
	case j.Status == "done":
		return " No files were changed, so there is no branch."
	}
	return ""
}

func cut(s string, most int) string {
	if len(s) > most {
		return strings.ToValidUTF8(s[:most], "") + "…"
	}
	return s
}

// jobLine is the news about a job, in the place where its card is.
func jobLine(j *db.Job, names map[uuid.UUID]string) string {
	who := names[j.RequestedBy]
	if who == "" {
		who = "someone who left"
	}
	line := fmt.Sprintf("The coding job for %s in %s %s.%s\nTask: %s", who, j.Repo, jobState(j), jobBranch(j), cut(j.Task, 2<<10))
	if j.Summary != "" {
		line += "\nResult, in the coding agent's words from before the app committed its work: " + cut(j.Summary, 4<<10)
	}
	return line
}

// jobList is for the instructions: every recent job here, newest first.
func jobList(list []db.Job) string {
	if len(list) == 0 {
		return "No coding job was ever proposed or run in this chat."
	}
	var b strings.Builder
	b.WriteString("The newest coding jobs in this chat, from the app's own records:")
	for i := range list {
		j := &list[i]
		first, _, _ := strings.Cut(strings.TrimSpace(j.Task), "\n")
		fmt.Fprintf(&b, "\n  - %s, in %s: %q. It %s.%s", j.CreatedAt.UTC().Format(time.DateTime), j.Repo, cut(first, 120), jobState(j), jobBranch(j))
	}
	b.WriteString("\n  If an earlier message, also one of yours, tells of a job that isn't here, that message was wrong: say so.")
	return b.String()
}

var (
	madeUp     = regexp.MustCompile(`(?mi)^[\s>*_#-]*\[(coding job in |crewhatch\] the coding job for )`)
	pressStart = regexp.MustCompile(`(?i)\bpress(ing)?\b[\s*_"“` + "`" + `]*start\b|\bjob (card )?((is|was|has been) )?(proposed|created|up)\b`)
	onlyPlan   = regexp.MustCompile(`(?i)^[\s*_#]*plan\b[\s*_]*:`)
)

// withoutNews cuts off news about a coding job that a model wrote as if it
// were the app.
func withoutNews(text string) (string, bool) {
	at := madeUp.FindStringIndex(text)
	if at == nil {
		return text, false
	}
	return strings.TrimSpace(text[:at[0]]), true
}

const noJob = "No coding job was created in this reply, so nothing will run. Ask me again and I'll propose one."

// falseJob tells whether an answer speaks of a coding job that doesn't exist.
func (r *run) falseJob(text string, s *scene) bool {
	if r.proposed {
		return false
	}
	if _, cut := withoutNews(text); cut {
		return true
	}
	waiting := slices.ContainsFunc(s.jobs, func(j db.Job) bool { return j.Status == "proposed" })
	return s.codes && !waiting && pressStart.MatchString(strings.ReplaceAll(text, noJob, ""))
}

// honest corrects an answer about a coding job that doesn't exist.
func (r *run) honest(text string, s *scene) string {
	wrong := r.falseJob(text, s)
	text, _ = withoutNews(text)
	if wrong {
		return withoutPromise(text + "\n\n" + noJob)
	}
	return text
}

// withoutPromise leaves out the paragraphs that promise a card, in an answer
// that says there is none.
func withoutPromise(text string) string {
	if !strings.Contains(text, noJob) {
		return text
	}
	parts := slices.DeleteFunc(strings.Split(text, "\n\n"), func(p string) bool { return p != noJob && pressStart.MatchString(p) })
	return strings.TrimSpace(strings.Join(parts, "\n\n"))
}

const forgotJob = "[Crewhatch] Only you can read this. You didn't use propose_coding_job in that answer, so there is no coding job and no card. " +
	"If the person asked for code or files to be changed, use the tool now. If they didn't, or something is missing, don't use it, and answer them again in full without saying that a job exists."

// secondChance is for a model that told of a job, or planned one, and forgot
// to make it. It gets up to two more rounds with that single tool, so nothing else
// can be done twice.
func (e *Engine) secondChance(ctx context.Context, r *run, s *scene, m model.Model, req model.Request, text string) string {
	wrong := r.falseJob(text, s)
	if r.proposed || r.ended != "" || !s.codes || len(s.computers) == 0 || !wrong && !onlyPlan.MatchString(text) || e.check(ctx, r) != nil {
		return text
	}
	said, _ := withoutNews(text)
	if said == "" {
		said = "(no answer)"
	}
	req.Turns = append(slices.Clone(req.Turns), model.Turn{Bot: true, Text: said}, model.Turn{Text: forgotJob})
	req.Tools = slices.DeleteFunc(slices.Clone(req.Tools), func(t model.Tool) bool { return t.Name != "propose_coding_job" })
	call := req.CallTool
	req.CallTool = func(ctx context.Context, name string, in json.RawMessage) (string, bool) {
		if name != "propose_coding_job" {
			return "Only propose_coding_job can be used now.", true
		}
		return call(ctx, name, in)
	}
	req.OnText = func(string) {} // the first answer stays on the screen
	again, err := m.Reply(ctx, req)
	if err == nil && r.falseJob(again, s) && e.check(ctx, r) == nil { // some models need to hear it twice
		said, _ := withoutNews(again)
		req.Turns = append(req.Turns, model.Turn{Bot: true, Text: cmp.Or(said, "(no answer)")}, model.Turn{Text: forgotJob})
		again, err = m.Reply(ctx, req)
	}
	switch {
	case err != nil:
		slog.Warn("bot got no second chance at a coding job", "bot", r.bot.Handle, "error", err)
	case r.proposed && said == "(no answer)":
		return again
	case !r.proposed && wrong && strings.TrimSpace(again) != "" && !r.falseJob(again, s):
		return again
	}
	return text // true now, or else honest corrects it
}
