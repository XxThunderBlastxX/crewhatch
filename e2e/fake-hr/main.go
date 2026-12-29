// Command fake-hr pretends to be a company's own HR software with an MCP
// address, so connecting a tool can be tried without an account anywhere.
//
//	go run ./e2e/fake-hr    # http://127.0.0.1:4020/mcp, key "demo-key"
package main

import (
	"context"
	"log"
	"net/http"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type person struct {
	Name string `json:"name" jsonschema:"full name"`
	Role string `json:"role" jsonschema:"job title"`
}

func main() {
	var mu sync.Mutex
	people := []person{{"Meera Nair", "Engineer"}, {"Tom Okafor", "Support lead"}}
	say := func(s string) *mcp.CallToolResult {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s}}}
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "fake-hr", Version: "1"}, nil)
	mcp.AddTool(s, &mcp.Tool{Name: "list_people", Title: "List people", Description: "Everyone at the company, with their job title.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			mu.Lock()
			defer mu.Unlock()
			var b strings.Builder
			for _, p := range people {
				b.WriteString(p.Name + ", " + p.Role + "\n")
			}
			return say(b.String()), nil, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "add_person", Title: "Add a person", Description: "Adds someone to the company's records."},
		func(_ context.Context, _ *mcp.CallToolRequest, p person) (*mcp.CallToolResult, any, error) {
			mu.Lock()
			defer mu.Unlock()
			people = append(people, p)
			return say("Added " + p.Name + "."), nil, nil
		})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil)
	log.Println("fake HR ready")
	log.Fatal(http.ListenAndServe("127.0.0.1:4020", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer demo-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	})))
}
