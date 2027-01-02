package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// rpc is a conversation with an agent in JSON-RPC, one message on each line.
// ACP works this way, and so does Codex's own app server.
type rpc struct {
	cmd  *exec.Cmd
	errs tail
	// heard gets what the agent says on its own. What it returns answers a question.
	heard func(method string, params json.RawMessage) (any, error)

	write sync.Mutex
	in    io.WriteCloser

	mu      sync.Mutex
	last    int64
	waiting map[int64]chan rpcMessage
	gone    chan struct{} // closed when the agent stops talking
}

type rpcMessage struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  any             `json:"params,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	var data struct{ Message, Details string }
	json.Unmarshal(e.Data, &data)
	for _, more := range []string{data.Message, data.Details} {
		if more != "" && more != e.Message {
			return e.Message + ": " + more
		}
	}
	return e.Message
}

var errGone = errors.New("it closed without an answer")

// agentEnv is this program's environment without its own settings and secrets.
func agentEnv(more ...string) []string {
	var env []string
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "CREWHATCH_") {
			env = append(env, v)
		}
	}
	return append(env, more...)
}

func dial(program string, args []string, dir string, env []string, heard func(string, json.RawMessage) (any, error)) (*rpc, error) {
	r := &rpc{cmd: exec.Command(program, args...), heard: heard, waiting: map[int64]chan rpcMessage{}, gone: make(chan struct{})}
	r.cmd.Dir, r.cmd.Env, r.cmd.Stderr = dir, env, &r.errs
	r.cmd.WaitDelay = 5 * time.Second
	ownGroup(r.cmd)
	r.cmd.Cancel = nil // only for commands with a context
	in, err := r.cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := r.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := r.cmd.Start(); err != nil {
		return nil, err
	}
	r.in = in
	go r.listen(out)
	return r, nil
}

func (r *rpc) listen(out io.Reader) {
	defer close(r.gone)
	read := bufio.NewReaderSize(out, 1<<16)
	for {
		line, err := read.ReadBytes('\n')
		var m struct {
			ID     json.RawMessage
			Method string
			Params json.RawMessage
			Result json.RawMessage
			Error  *rpcError
		}
		if len(bytes.TrimSpace(line)) > 0 && json.Unmarshal(line, &m) == nil {
			asked := len(m.ID) > 0 && string(m.ID) != "null"
			switch {
			case m.Method != "":
				var answer any
				var problem error
				if r.heard != nil {
					answer, problem = r.heard(m.Method, m.Params)
				} else if asked {
					problem = errors.New("not supported")
				}
				if asked {
					back := rpcMessage{ID: m.ID, Result: answer}
					if problem != nil {
						back.Result, back.Error = nil, &rpcError{Code: -32601, Message: problem.Error()}
					}
					r.send(back)
				}
			case asked:
				var id int64
				if json.Unmarshal(m.ID, &id) != nil {
					break
				}
				r.mu.Lock()
				got := r.waiting[id]
				delete(r.waiting, id)
				r.mu.Unlock()
				if got != nil {
					got <- rpcMessage{Result: m.Result, Error: m.Error}
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func (r *rpc) send(m rpcMessage) error {
	m.Version = "2.0"
	line, err := json.Marshal(m)
	if err != nil {
		return err
	}
	r.write.Lock()
	defer r.write.Unlock()
	_, err = r.in.Write(append(line, '\n'))
	return err
}

func (r *rpc) tell(method string, params any) error {
	return r.send(rpcMessage{Method: method, Params: params})
}

// ask waits for the answer and puts it in out.
func (r *rpc) ask(ctx context.Context, method string, params, out any) error {
	got := make(chan rpcMessage, 1)
	r.mu.Lock()
	r.last++
	n := r.last
	r.waiting[n] = got
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.waiting, n)
		r.mu.Unlock()
	}()
	id, _ := json.Marshal(n)
	if err := r.send(rpcMessage{ID: id, Method: method, Params: params}); err != nil {
		return errGone
	}
	take := func(m rpcMessage) error {
		if m.Error != nil {
			return m.Error
		}
		raw, _ := m.Result.(json.RawMessage)
		if out == nil || len(raw) == 0 {
			return nil
		}
		return json.Unmarshal(raw, out)
	}
	select {
	case m := <-got:
		return take(m)
	case <-ctx.Done():
		return ctx.Err()
	case <-r.gone:
		select { // it answered and then closed
		case m := <-got:
			return take(m)
		default:
			return errGone
		}
	}
}

// close ends the agent and everything it started.
func (r *rpc) close() {
	r.in.Close()
	select {
	case <-r.gone:
	case <-time.After(time.Second):
	}
	killGroup(r.cmd)
	<-r.gone // nothing is heard after this
	r.cmd.Wait()
}
