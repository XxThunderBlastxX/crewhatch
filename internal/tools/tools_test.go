package tools

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xuri/excelize/v2"

	"github.com/crewhatch/crewhatch/internal/roles"
)

func book(t *testing.T) []byte {
	t.Helper()
	b, err := newBook([]roles.Sheet{{Name: "People", Columns: []string{"Name", "Status", "Start date", "Days"}}, {Name: "Time off", Columns: []string{"Name"}}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func change(t *testing.T, data []byte, action string, in excelInput) ([]byte, string) {
	t.Helper()
	out, said, err := changeBook(data, action, in)
	if err != nil {
		t.Fatal(err)
	}
	return out, said
}

func TestExcelAddReadChange(t *testing.T) {
	b, said := change(t, book(t), "add_row", excelInput{Sheet: "people", Values: map[string]any{"name": "Priya", "Start date": "2026-02-01", "Days": 12.5, "Status": "=1+1"}})
	if said != "Add to People\nName: Priya\nStatus: =1+1\nStart date: 2026-02-01\nDays: 12.5" {
		t.Fatalf("said %q", said)
	}
	b, _ = change(t, b, "add_row", excelInput{Sheet: "People", Values: map[string]any{"Name": "Ravi", "Status": "Active"}})
	got, err := readRows(b, excelInput{Sheet: "People"})
	if err != nil || !strings.Contains(got, `2 ["Priya","=1+1","2026-02-01","12.5"]`) || !strings.Contains(got, `3 ["Ravi","Active","",""]`) {
		t.Fatalf("got %s %v", got, err)
	}
	f, _ := openBook(b)
	if x, _ := f.GetCellFormula("People", "B2"); x != "" {
		t.Error("text that looks like a formula became one")
	}
	b, said = change(t, b, "change_row", excelInput{Sheet: "People", Row: 3, FirstCell: "ravi", Values: map[string]any{"Status": nil}})
	if said != "Change Ravi in People, row 3\nStatus: Active → empty" {
		t.Errorf("said %q", said)
	}
	if got, _ = readRows(b, excelInput{Sheet: "People", Find: "RAV"}); strings.Contains(got, "Priya") || !strings.Contains(got, "1 of 1") {
		t.Errorf("find: %s", got)
	}
	if got, _ = readRows(b, excelInput{}); !strings.Contains(got, `Sheet "People", 2 rows`) || !strings.Contains(got, `"Time off", 0 rows`) {
		t.Errorf("sheets: %s", got)
	}
}

func TestExcelRefusesWhatIsWrong(t *testing.T) {
	b, _ := change(t, book(t), "add_row", excelInput{Sheet: "People", Values: map[string]any{"Name": "Priya"}})
	f, _ := openBook(b)
	f.SetCellFormula("People", "D2", "2*3")
	buf, _ := f.WriteToBuffer()
	b = buf.Bytes()
	for name, in := range map[string]excelInput{
		"no such sheet":  {Sheet: "Pay", Row: 2, FirstCell: "Priya", Values: map[string]any{"Name": "x"}},
		"no such column": {Sheet: "People", Row: 2, FirstCell: "Priya", Values: map[string]any{"Pay": "x"}},
		"the header":     {Sheet: "People", Row: 1, FirstCell: "Name", Values: map[string]any{"Name": "x"}},
		"past the end":   {Sheet: "People", Row: 9, FirstCell: "", Values: map[string]any{"Name": "x"}},
		"another person": {Sheet: "People", Row: 2, FirstCell: "Ravi", Values: map[string]any{"Name": "x"}},
		"a formula":      {Sheet: "People", Row: 2, FirstCell: "Priya", Values: map[string]any{"Days": 3.0}},
		"a list":         {Sheet: "People", Row: 2, FirstCell: "Priya", Values: map[string]any{"Name": []any{"x"}}},
		"nothing":        {Sheet: "People", Row: 2, FirstCell: "Priya"},
	} {
		var m *Mistake
		if _, _, err := changeBook(b, "change_row", in); !errors.As(err, &m) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	// A result that depends on a changed cell is worked out again.
	f, _ = openBook(b)
	f.SetCellFormula("People", "D2", `IF(B2="Active",1,0)`)
	buf, _ = f.WriteToBuffer()
	out, _ := change(t, buf.Bytes(), "change_row", excelInput{Sheet: "People", Row: 2, FirstCell: "Priya", Values: map[string]any{"Status": "Active"}})
	if got, _ := readRows(out, excelInput{Sheet: "People"}); !strings.Contains(got, `"Active","","1"]`) {
		t.Errorf("formula result: %s", got)
	}
	if CheckWorkbook([]byte("not excel")) == nil {
		t.Error("accepted a file that isn't Excel")
	}
	e := excelize.NewFile()
	buf, _ = e.WriteToBuffer()
	if CheckWorkbook(buf.Bytes()) == nil {
		t.Error("accepted a file without column names")
	}
}

func TestKeysAreTiedToTheirConnection(t *testing.T) {
	if _, err := NewBox("short"); err == nil {
		t.Error("a short secret was accepted")
	}
	b, err := NewBox(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	sealed := b.Seal(id, "token-123")
	if strings.Contains(string(sealed), "token") {
		t.Fatal("the key is readable")
	}
	if got, err := b.Open(id, sealed); err != nil || got != "token-123" {
		t.Fatalf("got %q %v", got, err)
	}
	if _, err := b.Open(uuid.New(), sealed); err == nil {
		t.Error("another connection could read the key")
	}
	other, _ := NewBox(strings.Repeat("x", 32))
	if _, err := other.Open(id, sealed); err == nil {
		t.Error("another secret could read the key")
	}
}

func TestPrivateAddresses(t *testing.T) {
	for _, a := range []string{"127.0.0.1", "10.1.2.3", "172.17.0.1", "192.168.1.1", "169.254.169.254", "100.100.0.1", "0.0.0.0", "::1", "::ffff:10.0.0.1", "fd00::1", "fe80::1", "64:ff9b::a00:1", "2002:a00:1::", "224.0.0.1", "255.255.255.255"} {
		if public(netip.MustParseAddr(a)) {
			t.Errorf("%s counts as public", a)
		}
	}
	for _, a := range []string{"1.1.1.1", "140.82.112.3", "2606:4700::1111"} {
		if !public(netip.MustParseAddr(a)) {
			t.Errorf("%s counts as private", a)
		}
	}
	d := newDialer([]string{"tools.lan:9000"})
	for _, u := range []string{"http://example.com/mcp", "ftp://x", "file:///etc/passwd", "https://me:pw@example.com", "nope", "http://tools.lan/mcp"} {
		if _, err := d.checkAddress(u); err == nil {
			t.Errorf("%s was accepted", u)
		}
	}
	for _, u := range []string{"https://example.com/mcp", "http://tools.lan:9000/mcp"} {
		if _, err := d.checkAddress(u); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
}

func remote(t *testing.T, key string) (string, string) {
	t.Helper()
	s := mcp.NewServer(&mcp.Implementation{Name: "x", Version: "1"}, nil)
	obj := json.RawMessage(`{"type":"object"}`)
	say := func(text string, bad bool) mcp.ToolHandler {
		return func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}, IsError: bad}, nil
		}
	}
	s.AddTool(&mcp.Tool{Name: "look_up", Description: "d", InputSchema: obj, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, say("found", false))
	s.AddTool(&mcp.Tool{Name: "write", Title: "Write it", InputSchema: obj}, say("no such person", true))
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "/", http.StatusTemporaryRedirect)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(401)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, strings.TrimPrefix(srv.URL, "http://")
}

func TestRemoteTools(t *testing.T) {
	url, host := remote(t, "good")
	ctx, d := context.Background(), newDialer([]string{""})
	if _, err := d.list(ctx, target{url: url, key: "good"}); err == nil || !strings.Contains(err.Error(), "private network") {
		t.Errorf("reached the server's own machine: %v", err)
	}
	d = newDialer([]string{host})
	if _, err := d.list(ctx, target{url: url}); err == nil || !strings.Contains(err.Error(), "no key was given") || strings.Contains(err.Error(), "refused the key") {
		t.Errorf("without a key: %v", err)
	}
	if _, err := d.list(ctx, target{url: url, key: "bad"}); err == nil || !strings.Contains(err.Error(), "refused the key") {
		t.Errorf("bad key: %v", err)
	}
	if _, err := d.list(ctx, target{url: url + "/moved", key: "good"}); err == nil || !strings.Contains(err.Error(), "final address") {
		t.Errorf("followed a redirect: %v", err)
	}
	list, err := d.list(ctx, target{url: url, key: "good"})
	if err != nil || len(list) != 2 || list[0].Changes || !list[1].Changes || list[0].Title != "look up" {
		t.Fatalf("got %+v %v", list, err)
	}
	if r := Rules(list); r["look_up"] != Allow || r["write"] != Ask {
		t.Errorf("rules: %v", r)
	}
	in := json.RawMessage(`{}`)
	if text, failed, broken := d.call(ctx, target{url: url, key: "good"}, "look_up", in); text != "found" || failed || broken != nil {
		t.Errorf("got %q %v %v", text, failed, broken)
	}
	if text, failed, broken := d.call(ctx, target{url: url, key: "good"}, "write", in); text != "no such person" || !failed || broken != nil {
		t.Errorf("a no from a tool isn't a broken tool: %q %v %v", text, failed, broken)
	}
	if _, failed, broken := d.call(ctx, target{url: url, key: "good"}, "gone", in); !failed || broken != nil {
		t.Errorf("an unknown action isn't a broken tool: %v %v", failed, broken)
	}
	if _, _, broken := d.call(ctx, target{url: url, key: "bad"}, "look_up", in); broken == nil {
		t.Error("a refused key should count as broken")
	}
}
