// Package protocol is what the server and a runner say to each other.
package protocol

import "slices"

const Version = 1

// The kinds of message. Everything a runner sends about a job has a number and
// is sent again until the server confirms it, so a dropped connection loses nothing.
const (
	Hello       = "hello"        // runner: who I am and what I have
	JobRun      = "job.run"      // server: start this job
	JobStop     = "job.stop"     // server: stop this job
	JobStarted  = "job.started"  // runner
	JobEvent    = "job.event"    // runner
	JobFinished = "job.finished" // runner
	Ack         = "ack"          // server: I have saved everything up to ID
	Refused     = "refused"      // server: this runner is too old
)

type Agent struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	// Models are the ones it offers. None means it only has its own default.
	Models []Model `json:"models,omitempty"`
	// Problem says why it can't be used now, such as a missing sign-in.
	Problem string `json:"problem,omitempty"`
}

// Model is one a person can pick. An empty ID is the agent's own default.
type Model struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Efforts []string `json:"efforts,omitempty"` // how hard it can think, from little to much
}

// Offers says whether the agent can be used with this model and effort.
func (a Agent) Offers(model, effort string) bool {
	if a.Problem != "" {
		return false
	}
	if model == "" && effort == "" {
		return true
	}
	for _, m := range a.Models {
		if m.ID == model {
			return effort == "" || slices.Contains(m.Efforts, effort)
		}
	}
	return false
}

// Repo is a folder the owner allowed. The server learns its name, never its path.
type Repo struct {
	Name   string `json:"name"`
	Branch string `json:"branch"`
}

type Message struct {
	Type string `json:"type"`
	ID   int64  `json:"id,omitempty"`

	Version int      `json:"version,omitempty"`
	Agents  []Agent  `json:"agents,omitempty"`
	Repos   []Repo   `json:"repos,omitempty"`
	Jobs    []string `json:"jobs,omitempty"` // still running, or finished but not confirmed

	JobID string `json:"job_id,omitempty"`
	Agent string `json:"agent,omitempty"`
	// Empty means the agent's own default.
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	Repo   string `json:"repo,omitempty"`
	Task   string `json:"task,omitempty"`

	N        int    `json:"n,omitempty"`
	Kind     string `json:"kind,omitempty"` // text, tool, note or error
	Text     string `json:"text,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Status   string `json:"status,omitempty"` // done, failed or stopped
	Summary  string `json:"summary,omitempty"`
	Diffstat string `json:"diffstat,omitempty"`
}
