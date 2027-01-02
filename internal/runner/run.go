package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/crewhatch/crewhatch/internal/protocol"
)

// CheckServer refuses to send secrets over an open connection to another machine.
func CheckServer(raw string) (string, error) {
	u, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("%q isn't a server address. It looks like https://chat.example.com", raw)
	}
	h := u.Hostname()
	if u.Scheme == "http" && h != "localhost" && h != "127.0.0.1" && h != "::1" {
		return "", errors.New("use an https address. Over http, anyone on the network could take over this runner")
	}
	return u.Scheme + "://" + u.Host, nil
}

// Pair trades a short code from the app for this runner's own secret.
func (c *Config) Pair(ctx context.Context, server, code, name string) (tokenInFile bool, err error) {
	server, err = CheckServer(server)
	if err != nil {
		return false, err
	}
	body, _ := json.Marshal(map[string]string{"code": code, "name": name})
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", server+"/api/runner/pair", bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return false, fmt.Errorf("couldn't reach %s: %w", server, err)
	}
	defer res.Body.Close()
	var out struct{ ID, Token, Workspace, Error string }
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&out); err != nil {
		return false, fmt.Errorf("%s doesn't answer like a Crewhatch server", server)
	}
	if res.StatusCode != http.StatusCreated {
		return false, errors.New(out.Error)
	}
	c.Server, c.RunnerID, c.Name, c.Workspace = server, out.ID, name, out.Workspace
	if err := c.Save(); err != nil {
		return false, err
	}
	return c.SaveToken(out.Token)
}

// Runner holds the jobs under way and what the server hasn't confirmed yet.
type Runner struct {
	cfg *Config
	log func(format string, args ...any)

	mu     sync.Mutex
	nextID int64
	outbox []protocol.Message
	wake   chan struct{}
	jobs   map[string]context.CancelFunc
	slots  chan struct{}
	agents []Installed
	looked time.Time
	wg     sync.WaitGroup
}

func NewRunner(c *Config, log func(string, ...any)) *Runner {
	return &Runner{cfg: c, log: log, wake: make(chan struct{}, 1), jobs: map[string]context.CancelFunc{}, slots: make(chan struct{}, 2)}
}

// ErrFinal means trying again won't help.
type ErrFinal struct{ Message string }

func (e *ErrFinal) Error() string { return e.Message }

// Run stays connected until ctx ends.
func (r *Runner) Run(ctx context.Context) error {
	token, err := r.cfg.Token()
	if err != nil {
		return &ErrFinal{"this computer isn't paired. Run: crewhatch-runner pair"}
	}
	r.cfg.Salvage(ctx)
	defer r.wg.Wait() // jobs save their work before the program ends
	wait := time.Second
	for {
		began := time.Now()
		err := r.connect(ctx, token)
		var final *ErrFinal
		if ctx.Err() != nil {
			return nil
		}
		if errors.As(err, &final) {
			return err
		}
		if time.Since(began) > time.Minute {
			wait = time.Second
		}
		r.log("Connection lost. Trying again in %s.", wait)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		wait = min(wait*2, 30*time.Second)
	}
}

func (r *Runner) connect(ctx context.Context, token string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	hi := protocol.Message{Type: protocol.Hello, Version: protocol.Version}
	for _, a := range r.look(ctx) {
		hi.Agents = append(hi.Agents, a.Agent)
	}
	for _, repo := range r.cfg.Repos {
		hi.Repos = append(hi.Repos, protocol.Repo{Name: repo.Name, Branch: branchOf(ctx, repo.Path)})
	}
	dial, stop := context.WithTimeout(ctx, 20*time.Second)
	ws, res, err := websocket.Dial(dial, r.cfg.Server+"/api/runner/ws", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + token}},
	})
	stop()
	if err != nil {
		if res != nil && res.StatusCode == http.StatusUnauthorized {
			return &ErrFinal{"this computer was removed from Crewhatch. Pair it again"}
		}
		return err
	}
	defer ws.CloseNow()
	ws.SetReadLimit(1 << 20)

	r.mu.Lock()
	seen := map[string]bool{}
	for id := range r.jobs {
		seen[id] = true
	}
	for _, m := range r.outbox {
		seen[m.JobID] = true
	}
	r.mu.Unlock()
	for id := range seen {
		hi.Jobs = append(hi.Jobs, id)
	}
	if err := wsjson.Write(ctx, ws, hi); err != nil {
		return err
	}
	r.log("Connected to %s as %q. Waiting for jobs.", r.cfg.Workspace, r.cfg.Name)

	go func() {
		defer cancel()
		var sent int64
		t := time.NewTicker(20 * time.Second)
		defer t.Stop()
		for {
			r.mu.Lock()
			var next []protocol.Message
			for _, m := range r.outbox {
				if m.ID > sent {
					next = append(next, m)
				}
			}
			r.mu.Unlock()
			for _, m := range next {
				if wsjson.Write(ctx, ws, m) != nil {
					return
				}
				sent = m.ID
			}
			select {
			case <-ctx.Done():
				return
			case <-r.wake:
			case <-t.C:
				p, done := context.WithTimeout(ctx, 10*time.Second)
				err := ws.Ping(p)
				done()
				if err != nil {
					return
				}
			}
		}
	}()
	for {
		var m protocol.Message
		if err := wsjson.Read(ctx, ws, &m); err != nil {
			return err
		}
		switch m.Type {
		case protocol.Refused:
			return &ErrFinal{m.Text}
		case protocol.Ack:
			r.mu.Lock()
			for len(r.outbox) > 0 && r.outbox[0].ID <= m.ID {
				r.outbox = r.outbox[1:]
			}
			r.mu.Unlock()
		case protocol.JobRun:
			r.start(m)
		case protocol.JobStop:
			r.mu.Lock()
			if stop := r.jobs[m.JobID]; stop != nil {
				stop()
			}
			r.mu.Unlock()
		}
	}
}

// look finds the agents, but not again at every lost connection.
func (r *Runner) look(ctx context.Context) []Installed {
	r.mu.Lock()
	have, looked := r.agents, r.looked
	r.mu.Unlock()
	if time.Since(looked) < 5*time.Minute {
		return have
	}
	have = r.cfg.Agents(ctx)
	if ctx.Err() != nil {
		return have // cut short, so it doesn't count
	}
	for _, a := range have {
		if a.Problem != "" {
			r.log("%s can't be used. %s", a.Name, a.Problem)
		}
	}
	r.mu.Lock()
	r.agents, r.looked = have, time.Now()
	r.mu.Unlock()
	return have
}

func (r *Runner) say(m protocol.Message) {
	r.mu.Lock()
	r.nextID++
	m.ID = r.nextID
	r.outbox = append(r.outbox, m)
	r.mu.Unlock()
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func (r *Runner) start(m protocol.Message) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.jobs[m.JobID] != nil {
		return
	}
	for _, o := range r.outbox {
		if o.JobID == m.JobID {
			return // done here, and the server hasn't heard yet
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.jobs[m.JobID] = cancel
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer func() {
			r.mu.Lock()
			delete(r.jobs, m.JobID)
			r.mu.Unlock()
			cancel()
		}()
		select {
		case r.slots <- struct{}{}:
			defer func() { <-r.slots }()
		case <-ctx.Done():
			r.say(protocol.Message{Type: protocol.JobFinished, JobID: m.JobID, Status: "stopped", Summary: "Stopped before it started."})
			return
		}
		first, _, _ := strings.Cut(m.Task, "\n")
		r.log("Started in %s: %s", m.Repo, first)
		r.mu.Lock()
		have := r.agents
		r.mu.Unlock()
		r.cfg.work(ctx, m, have, r.say)
		r.log("Finished in %s: %s", m.Repo, first)
	}()
}

// StopAll ends every job, so the program can close.
func (r *Runner) StopAll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, stop := range r.jobs {
		stop()
	}
}
