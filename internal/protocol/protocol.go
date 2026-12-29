// Package protocol is what the server and a runner say to each other.
package protocol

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
	Repo  string `json:"repo,omitempty"`
	Task  string `json:"task,omitempty"`

	N        int    `json:"n,omitempty"`
	Kind     string `json:"kind,omitempty"` // text, tool, note or error
	Text     string `json:"text,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Status   string `json:"status,omitempty"` // done, failed or stopped
	Summary  string `json:"summary,omitempty"`
	Diffstat string `json:"diffstat,omitempty"`
}
