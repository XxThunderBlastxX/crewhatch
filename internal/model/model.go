// Package model is a thin layer over the companies that provide models, so the
// rest of the server doesn't care which one a team uses.
package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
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

// Provider is a company or server that runs models, with its key ready to use.
type Provider struct {
	Name   string // as people know it
	Format string // "anthropic", or "openai" for everything that copies its format
	URL    string
	Key    string
	HTTP   *http.Client
}

func (p Provider) key() string {
	if p.Key == "" {
		return "none" // some servers of your own don't check it
	}
	return p.Key
}

func New(p Provider, name string) Model {
	if p.Format == "anthropic" {
		return newAnthropic(p, name)
	}
	return newOpenAI(p, name)
}

// List asks a provider which models it has.
func List(ctx context.Context, p Provider) ([]string, error) {
	if p.Format == "anthropic" {
		return listAnthropic(ctx, p)
	}
	return listOpenAI(ctx, p)
}

var errDone = errors.New("done")

// Try checks that a model answers and can use tools, which bots depend on. It
// costs a few words.
func Try(ctx context.Context, m Model) error {
	rounds := 0
	_, err := m.Reply(ctx, Request{
		System: "This is a short connection test.",
		Turns:  []Turn{{Text: "Use the tool named check once. After that, answer with the word OK."}},
		Tools:  []Tool{{Name: "check", Description: "Checks the connection.", Properties: map[string]any{"word": map[string]any{"type": "string", "description": "Any word"}}}},
		OnText: func(string) {},
		Used:   func(int64) { rounds++ },
		Check: func(context.Context) error {
			if rounds > 1 { // the tool's answer was accepted
				return errDone
			}
			return nil
		},
		CallTool: func(context.Context, string, json.RawMessage) (string, bool) { return "It works.", false },
	})
	if errors.Is(err, errDone) {
		return nil
	}
	return err
}

// noCredit is how Anthropic and OpenAI say that an account has run out of money.
// Neither has a status of its own for it.
func noCredit(words string) bool {
	return strings.Contains(words, "credit balance is too low") || strings.Contains(words, "insufficient_quota")
}

func statusProblem(p Provider, model string, status int, words string) error {
	switch {
	case status == 402 || noCredit(words):
		return problem("The team's account at %s has no credit left. Someone has to add some there.", p.Name)
	case (status == 401 || status == 400) && model == "": // Google says 400
		return problem("%s refused this key. Check that all of it was copied and that it's still active.", p.Name)
	case status == 401:
		return problem("%s refused the team's key. An admin can change it in Settings.", p.Name)
	case status == 403:
		return problem("%s doesn't allow this with the team's key. An admin should check what the key may do, and its limit.", p.Name)
	case status == 404 && model != "":
		return problem("%s doesn't know the model %s. An admin can pick another in Settings.", p.Name, model)
	case status == 404:
		return problem("%s has no list of models at that address. Check the address and its format.", p.Name)
	case status == 429:
		return problem("%s is limiting requests right now. Try again in a minute.", p.Name)
	case status >= 500:
		return problem("%s is having trouble right now. Try again in a minute.", p.Name)
	case status == 400 && model != "":
		return problem("%s couldn't use the model %s for this. It may not be made for chat with tools. An admin can pick another in Settings.", p.Name, model)
	}
	return problem("%s refused the request (code %d). The server log has the details.", p.Name, status)
}

// Refused explains a status that a provider answered with.
func Refused(p Provider, status int) error { return statusProblem(p, "", status, "") }

// guess is about how many tokens a text is, for services that don't say.
func guess(chars int) int64 { return int64(chars)/4 + 1 }

func join(a, b string) string {
	if strings.TrimSpace(a) == "" {
		return b
	}
	return a + "\n\n" + b
}
