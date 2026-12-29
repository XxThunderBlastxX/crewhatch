package model

import (
	"context"
	"strings"
	"time"
)

// StandIn answers when no model is set up. It never pretends to be one: its
// job is to show that a bot was reached and what is still missing.
type StandIn struct{}

func (StandIn) Name() string { return "stand-in" }
func (StandIn) Real() bool   { return false }

func (StandIn) Reply(ctx context.Context, r Request) (string, error) {
	text := "I got your message, but I can't think yet. No AI model is connected to this server, so this is a fixed reply.\n\nAn admin can add a model key in the server settings."
	for _, t := range r.Tools {
		if t.Name == "propose_coding_job" {
			text += " You can already start a coding job with me: press **Start a coding job** under the message box."
		}
	}
	so := ""
	for _, word := range strings.SplitAfter(text, " ") {
		select {
		case <-ctx.Done():
			return so, ctx.Err()
		case <-time.After(12 * time.Millisecond):
		}
		so += word
		r.OnText(so)
	}
	return text, nil
}
