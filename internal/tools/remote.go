package tools

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	remoteTime = 60 * time.Second
	maxAnswer  = 8 << 20 // bytes read from a tool server in one answer
	maxActions = 200
)

// dialer reaches the tool servers people connect. Anyone who can make a team can
// type an address, so addresses inside the server's own network are refused
// unless whoever runs the server listed them in CREWHATCH_LOCAL_TOOLS.
type dialer struct {
	local  map[string]bool // host:port
	http   *http.Client
	models *http.Client
}

func newDialer(local []string) *dialer {
	d := &dialer{local: map[string]bool{}}
	for _, l := range local {
		if l = strings.ToLower(strings.TrimSpace(l)); l != "" {
			d.local[l] = true
		}
	}
	plain := &net.Dialer{Timeout: 10 * time.Second}
	// Control sees the address after the name was looked up, so a name that
	// points inside can't slip through.
	guarded := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		a, err := netip.ParseAddrPort(address)
		if err != nil || !public(a.Addr()) {
			return ErrInside
		}
		return nil
	}}
	through := &http.Transport{
		Proxy: nil, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 10 * time.Second,
		ResponseHeaderTimeout: remoteTime, MaxIdleConns: 50, IdleConnTimeout: 60 * time.Second,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if d.local[strings.ToLower(address)] {
				return plain.DialContext(ctx, network, address)
			}
			return guarded.DialContext(ctx, network, address)
		},
	}
	// A redirect could carry the key to someone else.
	stay := func(*http.Request, []*http.Request) error { return ErrMoved }
	d.http = &http.Client{Transport: limited{through, maxAnswer}, CheckRedirect: stay}
	// A model on someone's own computer may first have to load.
	patient := through.Clone()
	patient.ResponseHeaderTimeout = 4 * time.Minute
	d.models = &http.Client{Transport: limited{patient, 4 * maxAnswer}, CheckRedirect: stay}
	return d
}

var (
	ErrInside = errors.New("the address is inside a private network")
	ErrMoved  = errors.New("the address redirects")
)

var inside = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("240.0.0.0/4"),
	// These wrap an IPv4 address, which could be a private one.
	netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("::/96"),
}

func public(a netip.Addr) bool {
	a = a.Unmap().WithZone("")
	for _, p := range inside {
		if p.Contains(a) {
			return false
		}
	}
	return a.IsGlobalUnicast() && !a.IsPrivate()
}

type limited struct {
	next http.RoundTripper
	most int64
}

func (l limited) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := l.next.RoundTrip(r)
	if err == nil {
		res.Body = struct {
			io.Reader
			io.Closer
		}{io.LimitReader(res.Body, l.most), res.Body}
	}
	return res, err
}

var headerName = regexp.MustCompile(`^[A-Za-z0-9-]{1,60}$`)

// checkAddress returns a tidy address, or says in words what is wrong with it.
func (d *dialer) checkAddress(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || len(raw) > 500 {
		return "", mistake("That isn't a web address. It should look like https://tools.example.com/mcp.")
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && d.local[strings.ToLower(net.JoinHostPort(u.Hostname(), port))]) {
		return "", mistake("The address must start with https://. For a tool on your own network, whoever runs this server can allow it with CREWHATCH_LOCAL_TOOLS.")
	}
	u.Fragment = ""
	return u.String(), nil
}

// target is a tool server with its key ready to use.
type target struct{ url, header, key string }

type withKey struct {
	next http.RoundTripper
	t    target
}

func (w withKey) RoundTrip(r *http.Request) (*http.Response, error) {
	if w.t.key != "" {
		r = r.Clone(r.Context())
		if w.t.header == "" {
			r.Header.Set("Authorization", "Bearer "+w.t.key)
		} else {
			r.Header.Set(w.t.header, w.t.key)
		}
	}
	res, err := w.next.RoundTrip(r)
	if err == nil && (res.StatusCode == 401 || res.StatusCode == 403) {
		res.Body.Close()
		if w.t.key == "" {
			return nil, errNoKey
		}
		return nil, errRefused
	}
	return res, err
}

var (
	errRefused = errors.New("the key was refused")
	errNoKey   = errors.New("it was refused without a key")
)

func (d *dialer) open(ctx context.Context, t target) (*mcp.ClientSession, error) {
	c := *d.http
	c.Transport = withKey{d.http.Transport, t}
	client := mcp.NewClient(&mcp.Implementation{Name: "crewhatch", Version: "1"}, &mcp.ClientOptions{Capabilities: &mcp.ClientCapabilities{}})
	return client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: t.url, HTTPClient: &c, MaxRetries: -1, DisableStandaloneSSE: true, MaxEventSize: maxAnswer,
	}, nil)
}

// list asks a server what it can do. What it says about itself is only a hint,
// so an admin decides what each action may do.
func (d *dialer) list(ctx context.Context, t target) ([]Action, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	s, err := d.open(ctx, t)
	if err != nil {
		return nil, explain(err)
	}
	defer s.Close()
	out, seen := []Action{}, map[string]bool{}
	for tool, err := range s.Tools(ctx, nil) {
		if err != nil {
			return nil, explain(err)
		}
		if len(out) == maxActions {
			break
		}
		in, err := json.Marshal(tool.InputSchema)
		if err != nil || len(in) > 32<<10 || tool.Name == "" || len(tool.Name) > 128 || seen[tool.Name] {
			continue
		}
		seen[tool.Name] = true
		a := Action{Name: tool.Name, Title: tool.Title, Description: clip(tool.Description, 2000), Schema: in, Changes: true}
		if h := tool.Annotations; h != nil {
			a.Changes = !h.ReadOnlyHint
			if a.Title == "" {
				a.Title = h.Title
			}
		}
		if a.Title == "" {
			a.Title = strings.NewReplacer("_", " ", "-", " ").Replace(tool.Name)
		}
		a.Title = clip(a.Title, 100)
		out = append(out, a)
	}
	if len(out) == 0 {
		return nil, mistake("It answered, but it offers nothing a teammate can use.")
	}
	return out, nil
}

// call uses one action. broken means the server itself couldn't be used, and
// not just that it said no to this request.
func (d *dialer) call(ctx context.Context, t target, name string, input json.RawMessage) (text string, failed bool, broken error) {
	ctx, cancel := context.WithTimeout(ctx, remoteTime)
	defer cancel()
	s, err := d.open(ctx, t)
	if err != nil {
		return "", true, explain(err)
	}
	defer s.Close()
	res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: input})
	var said *jsonrpc.Error
	if errors.As(err, &said) { // it works, and turned down this request
		return "The tool refused: " + clip(said.Message, 500), true, nil
	}
	if err != nil {
		return "", true, explain(err)
	}
	if res.NeedsInput() {
		return "The tool asked for more details in a way Crewhatch can't answer yet.", true, nil
	}
	var parts []string
	for _, c := range res.Content {
		switch c := c.(type) {
		case *mcp.TextContent:
			parts = append(parts, c.Text)
		case *mcp.ResourceLink:
			parts = append(parts, c.Name+" "+c.URI)
		default:
			parts = append(parts, "(something that isn't text)")
		}
	}
	if len(parts) == 0 && res.StructuredContent != nil {
		parts = append(parts, quote(res.StructuredContent))
	}
	if len(parts) == 0 {
		parts = append(parts, "Done. The tool sent nothing back.")
	}
	return strings.Join(parts, "\n"), res.IsError, nil
}

// explain keeps a server's own words out of the chat and in the log.
func explain(err error) error {
	slog.Warn("a connected tool didn't work", "error", err)
	var m *Mistake
	switch {
	case errors.As(err, &m):
		return m
	case errors.Is(err, errRefused):
		return mistake("It refused the key. Check the key and what it is allowed to do.")
	case errors.Is(err, errNoKey):
		return mistake("It didn't let Crewhatch in, and no key was given. Check the address. If the tool needs a key, add it.")
	case errors.Is(err, ErrInside):
		return mistake("That address is inside a private network. Whoever runs this server can allow it with CREWHATCH_LOCAL_TOOLS.")
	case errors.Is(err, ErrMoved):
		return mistake("That address sends visitors somewhere else. Use the final address.")
	case errors.Is(err, context.DeadlineExceeded):
		return mistake("It took too long to answer.")
	}
	return mistake("It couldn't be reached, or it isn't an MCP server.")
}

func clip(s string, n int) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}
