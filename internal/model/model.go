// Package model is a thin layer over the companies that provide models, so the
// rest of the server doesn't care which one a team uses.
package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/crewhatch/crewhatch/internal/config"
)

// Turn is one side's words. Bot is true for what this bot said earlier.
type Turn struct {
	Bot  bool
	Text string
}

type Tool struct {
	Name        string
	Description string
	Properties  map[string]any
	Required    []string
	Extra       map[string]any // the rest of the input's JSON schema
}

type Request struct {
	System string
	Turns  []Turn
	Tools  []Tool
	// OnText gets the whole reply so far each time it grows.
	OnText func(text string)
	// CallTool runs a tool and returns what the model should read.
	CallTool func(ctx context.Context, name string, input json.RawMessage) (result string, failed bool)
	// Check runs before every round after the first. An error ends the reply.
	Check func(ctx context.Context) error
	// Used gets how many tokens each round took.
	Used func(tokens int64)
}

type Model interface {
	// Name is shown to people. Real is false for the stand-in.
	Name() string
	Real() bool
	Reply(ctx context.Context, r Request) (string, error)
}

// Problem is an error whose words are safe and useful to show in the chat.
type Problem struct{ Message string }

func (p *Problem) Error() string { return p.Message }

func problem(format string, args ...any) error { return &Problem{fmt.Sprintf(format, args...)} }

// ForPeople turns any error into a line for the chat.
func ForPeople(err error) string {
	var p *Problem
	if errors.As(err, &p) {
		return p.Message
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "The model took too long to answer. Try again."
	}
	return "Something went wrong while I was answering. Try again, or ask an admin to check the server log."
}

// A model may go back and forth with tools this many times in one reply.
const maxRounds = 12

const tooMany = "(I stopped here, because I had used my tools too many times in one reply. Tell me to go on if you want more.)"

func New(c *config.Config) Model {
	switch c.Provider {
	case "anthropic":
		return newAnthropic(c)
	case "openai":
		return newOpenAI(c)
	}
	return StandIn{}
}

func statusProblem(provider string, status int) error {
	switch {
	case status == 401 || status == 403:
		return problem("%s refused the team's key. An admin needs to check it on the server.", provider)
	case status == 404:
		return problem("%s doesn't know the model this server is set to use. An admin needs to check CREWHATCH_MODEL.", provider)
	case status == 429:
		return problem("%s is limiting requests right now. Try again in a minute.", provider)
	case status >= 500:
		return problem("%s is having trouble right now. Try again in a minute.", provider)
	}
	return problem("%s refused the request (code %d). The server log has the details.", provider, status)
}

// guess is about how many tokens a text is, for services that don't say.
func guess(chars int) int64 { return int64(chars)/4 + 1 }

func join(a, b string) string {
	if strings.TrimSpace(a) == "" {
		return b
	}
	return a + "\n\n" + b
}
