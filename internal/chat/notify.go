package chat

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/crewhatch/crewhatch/internal/db"
	"github.com/crewhatch/crewhatch/internal/hub"
)

// Why someone should look at a message.
const (
	Mention  = "mention"  // they were tagged
	Reply    = "reply"    // someone wrote in a thread they are in
	Direct   = "message"  // a person wrote to them privately
	Answer   = "answer"   // a bot finished what they asked for
	Approval = "approval" // an action waits for their yes
	Ended    = "job"      // their coding job ended
)

// Notify tells people about a message. Only those who can see the channel hear
// of it. What the sidebar already marks as unread isn't kept a second time: it
// only pops up in tabs that are open now.
func (s *Service) Notify(ctx context.Context, m *db.Message, kind string, users ...uuid.UUID) {
	if len(users) == 0 {
		return
	}
	if err := s.notify(ctx, m, kind, users); err != nil {
		slog.Error("someone wasn't notified", "error", err)
	}
}

func (s *Service) notify(ctx context.Context, m *db.Message, kind string, users []uuid.UUID) error {
	c, err := s.Q.GetChannel(ctx, m.ChannelID)
	if err != nil {
		return err
	}
	keep := c.Kind == "channel" || m.ThreadID != nil || kind == Approval || kind == Ended
	for _, u := range users {
		if _, err := s.Visible(ctx, u, c.ID); errors.Is(err, ErrNotFound) {
			continue
		} else if err != nil {
			return err
		}
		if keep {
			_, err := s.Q.CreateNotice(ctx, db.CreateNoticeParams{WorkspaceID: c.WorkspaceID, UserID: u, ChannelID: c.ID, MessageID: m.ID, Kind: kind})
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
		}
		s.Hub.Publish(c.WorkspaceID, []uuid.UUID{u}, hub.Event{Type: "notify", Data: map[string]any{
			"kind": kind, "channel_id": c.ID, "thread_id": m.ThreadID, "message_id": m.ID,
			"from_user": m.UserID, "from_bot": m.BotID, "body": Clip(m.Body, 200),
		}})
	}
	return nil
}

// Clip shortens words for a preview.
func Clip(s string, runes int) string {
	if utf8.RuneCountInString(s) <= runes {
		return s
	}
	return string([]rune(s)[:runes]) + "…"
}

// Tags inside code are examples, not calls for someone.
var code = regexp.MustCompile("(?s)```.*?(?:```|$)|`[^`\n]*`")

func WithoutCode(body string) string { return code.ReplaceAllString(body, " ") }

// People returns who is tagged by name, as in "@Asha Rao, have a look".
func People(body string, list []db.ListMembersRow) []uuid.UUID {
	list = slices.Clone(list)
	slices.SortStableFunc(list, func(a, b db.ListMembersRow) int { return len(b.Name) - len(a.Name) })
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsNumber(r) || r == '_' }
	body = WithoutCode(body)
	var out []uuid.UUID
	for i := strings.IndexByte(body, '@'); i >= 0; {
		before, _ := utf8.DecodeLastRuneInString(body[:i])
		rest := body[i+1:]
		if i == 0 || !word(before) && before != '@' && before != '.' {
			found := ""
			for _, m := range list {
				if found != "" && !strings.EqualFold(m.Name, found) {
					continue
				}
				if len(rest) < len(m.Name) || !strings.EqualFold(rest[:len(m.Name)], m.Name) {
					continue
				}
				if next, _ := utf8.DecodeRuneInString(rest[len(m.Name):]); word(next) {
					continue
				}
				found = m.Name // two people can share a name
				if !slices.Contains(out, m.ID) {
					out = append(out, m.ID)
				}
			}
		}
		next := strings.IndexByte(rest, '@')
		if next < 0 {
			break
		}
		i += 1 + next
	}
	return out
}
