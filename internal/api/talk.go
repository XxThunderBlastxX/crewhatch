package api

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/crewhatch/crewhatch/internal/chat"
	"github.com/crewhatch/crewhatch/internal/db"
	"github.com/crewhatch/crewhatch/internal/tools"
)

const (
	maxFile    = 25 << 20 // bytes in one file
	maxFiles   = 10       // files in one message
	maxStored  = 5 << 30  // bytes of files in one workspace
	maxReplies = 500      // newest replies shown in a thread
)

var errNoFile = errors.New("a file can't be attached")

// --- threads ---

// threadStart finds the message a thread hangs from, in the channel at hand.
func (s *Server) threadStart(c *gin.Context, id uuid.UUID) (*db.Message, bool) {
	m, err := s.Q.GetMessage(c, id)
	if err == nil && m.ChannelID != channel(c).ID {
		err = chat.ErrNotFound
	}
	if err != nil {
		fail(c, err)
		return nil, false
	}
	if m.ThreadID != nil {
		refuse(c, 400, "That message is already part of a thread.")
		return nil, false
	}
	return &m, true
}

func (s *Server) showThread(c *gin.Context) {
	id, ok := param(c, "message")
	if !ok {
		return
	}
	first, ok := s.threadStart(c, id)
	if !ok {
		return
	}
	rows, err := s.Q.ListThread(c, db.ListThreadParams{ThreadID: &first.ID, BeforeSeq: math.MaxInt64, MaxRows: maxReplies + 1})
	if err != nil {
		fail(c, err)
		return
	}
	more := len(rows) > maxReplies
	if more {
		rows = rows[:maxReplies]
	}
	slices.Reverse(rows)
	views, err := s.Chat.Views(c, append([]db.Message{*first}, rows...))
	if err != nil {
		fail(c, err)
		return
	}
	// The channel was read first, so its number can be too low but never too high.
	c.JSON(200, gin.H{"messages": views, "more": more, "last_rev": channel(c).LastRev})
}

// --- notices ---

// tell lets people know about a message another person wrote.
func (s *Server) tell(c *gin.Context, ch *db.Channel, m *chat.Message) {
	others := func(list []uuid.UUID) []uuid.UUID {
		return slices.DeleteFunc(list, func(u uuid.UUID) bool { return u == *m.UserID })
	}
	if ch.Kind == "dm" {
		users, err := s.Q.ListChannelViewers(c, ch.ID)
		if err != nil {
			slog.Error("nobody was notified", "error", err)
			return
		}
		kind := chat.Direct
		if m.ThreadID != nil {
			kind = chat.Reply
		}
		s.Chat.Notify(c, &m.Message, kind, others(users)...)
		return
	}
	people, err := s.Q.ListMembers(c, ch.WorkspaceID)
	if err != nil {
		slog.Error("nobody was notified", "error", err)
		return
	}
	s.Chat.Notify(c, &m.Message, chat.Mention, others(chat.People(m.Body, people))...)
	if m.ThreadID != nil {
		in, err := s.Q.ListThreadPeople(c, *m.ThreadID)
		if err != nil {
			slog.Error("a thread's people weren't notified", "error", err)
			return
		}
		s.Chat.Notify(c, &m.Message, chat.Reply, others(in)...) // skips who was just tagged
	}
}

func (s *Server) listNotices(c *gin.Context) {
	w, u := member(c).WorkspaceID, me(c).ID
	list, err := s.Q.ListNotices(c, db.ListNoticesParams{WorkspaceID: w, UserID: u})
	if err != nil {
		fail(c, err)
		return
	}
	n, err := s.Q.CountUnreadNotices(c, db.CountUnreadNoticesParams{WorkspaceID: w, UserID: u})
	if err != nil {
		fail(c, err)
		return
	}
	for i := range list {
		list[i].Body = chat.Clip(list[i].Body, 200)
	}
	c.JSON(200, gin.H{"notices": list, "unread": n})
}

func (s *Server) readNotices(c *gin.Context) {
	if err := s.Q.ReadAllNotices(c, db.ReadAllNoticesParams{WorkspaceID: member(c).WorkspaceID, UserID: me(c).ID}); err != nil {
		fail(c, err)
		return
	}
	c.Status(204)
}

// --- files ---

// Pictures a browser may show inside the app. Everything else is only ever
// downloaded, because a page or an SVG could run code as our own site.
var pictures = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}

func fileName(s string) string {
	s = path.Base(strings.ReplaceAll(s, `\`, "/"))
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		// Also the marks that turn text around, which can hide a file's real ending.
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, s))
	if r := []rune(s); len(r) > 150 {
		end := []rune(path.Ext(s))
		if len(end) > 20 {
			end = nil
		}
		s = string(r[:150-len(end)]) + string(end)
	}
	if s == "" || s == "." || s == "/" {
		return "file"
	}
	return s
}

func (s *Server) uploadFile(c *gin.Context) {
	ch, u := channel(c), me(c).ID
	if !s.perWriter.Allow(u.String()) {
		refuse(c, 429, "You're sending files very fast. Wait a moment.")
		return
	}
	data, err := io.ReadAll(c.Request.Body)
	var big *http.MaxBytesError
	if errors.As(err, &big) {
		refuse(c, 413, fmt.Sprintf("Files can be up to %d MB.", maxFile>>20))
		return
	}
	if err != nil {
		refuse(c, 400, "The file didn't arrive whole. Try again.")
		return
	}
	if len(data) == 0 {
		refuse(c, 400, "That file is empty.")
		return
	}
	used, err := s.Q.SumFiles(c, ch.WorkspaceID)
	if err != nil {
		fail(c, err)
		return
	}
	if used+int64(len(data)) > maxStored {
		refuse(c, 400, "Your team's file space is full. Delete files you don't need any more.")
		return
	}
	kind := http.DetectContentType(data) // what it is, not what its name says
	if !slices.Contains(pictures, kind) {
		kind = ""
	}
	var f db.File
	err = pgx.BeginFunc(c, s.Chat.Pool, func(tx pgx.Tx) (err error) {
		q := s.Q.WithTx(tx)
		f, err = q.CreateFile(c, db.CreateFileParams{
			WorkspaceID: ch.WorkspaceID, ChannelID: ch.ID, UserID: u, Name: fileName(c.Query("name")), Kind: kind, Size: int64(len(data)),
		})
		if err != nil {
			return err
		}
		return q.CreateFileData(c, db.CreateFileDataParams{FileID: f.ID, Data: data})
	})
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(201, f)
}

// myFile finds a file this person may see: in a channel they can read, and
// before it is sent only their own.
func (s *Server) myFile(c *gin.Context) (*db.File, bool) {
	id, ok := param(c, "file")
	if !ok {
		return nil, false
	}
	f, err := s.Q.GetFile(c, id)
	if err == nil {
		_, err = s.Chat.Visible(c, me(c).ID, f.ChannelID)
	}
	if err == nil && (f.Deleted || f.MessageID == nil && f.UserID != me(c).ID) {
		err = chat.ErrNotFound
	}
	if err != nil {
		fail(c, err)
		return nil, false
	}
	return &f, true
}

func (s *Server) showFile(c *gin.Context) {
	f, ok := s.myFile(c)
	if !ok {
		return
	}
	data, err := s.Q.GetFileData(c, f.ID)
	if err != nil {
		fail(c, err)
		return
	}
	kind, how := "application/octet-stream", "attachment"
	if f.Kind != "" && c.Query("download") == "" {
		kind, how = f.Kind, "inline"
	}
	c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
	c.Header("Content-Disposition", mime.FormatMediaType(how, map[string]string{"filename": f.Name}))
	c.Header("Cache-Control", "private, max-age=3600")
	c.Data(200, kind, data)
}

func (s *Server) deleteFile(c *gin.Context) {
	f, ok := s.myFile(c)
	if !ok {
		return
	}
	if f.UserID != me(c).ID {
		m, err := s.Q.GetMember(c, db.GetMemberParams{WorkspaceID: f.WorkspaceID, UserID: me(c).ID})
		if err != nil || !tools.IsAdmin(m.Role) {
			refuse(c, 403, "Only the person who sent this file, or an admin, can delete it.")
			return
		}
	}
	err := pgx.BeginFunc(c, s.Chat.Pool, func(tx pgx.Tx) error {
		q := s.Q.WithTx(tx)
		if err := q.MarkFileDeleted(c, f.ID); err != nil {
			return err
		}
		return q.DeleteFileData(c, f.ID)
	})
	if err == nil && f.MessageID != nil {
		err = s.Chat.Touch(c, f.ChannelID, *f.MessageID)
	}
	if err != nil {
		fail(c, err)
		return
	}
	c.Status(204)
}

// --- search ---

type found struct {
	ID        uuid.UUID  `json:"id"`
	ChannelID uuid.UUID  `json:"channel_id"`
	ThreadID  *uuid.UUID `json:"thread_id"`
	UserID    *uuid.UUID `json:"user_id"`
	BotID     *uuid.UUID `json:"bot_id"`
	Seq       int64      `json:"seq"`
	Text      string     `json:"text"`
	At        time.Time  `json:"at"`
	Cursor    int64      `json:"cursor"`
}

var likeSafe = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// search looks through everything this person can see for messages that have
// all the words, in any order.
func (s *Server) search(c *gin.Context) {
	words := strings.Fields(strings.ReplaceAll(c.Query("q"), "\x00", ""))
	if len(words) == 0 || utf8.RuneCountInString(c.Query("q")) > 200 {
		refuse(c, 400, "Search for a word or two.")
		return
	}
	if !s.perSearch.Allow(me(c).ID.String()) {
		refuse(c, 429, "That's a lot of searches. Wait a moment.")
		return
	}
	like, longest := make([]string, len(words)), ""
	for i, w := range words {
		like[i] = "%" + likeSafe.Replace(w) + "%"
		if len(like[i]) > len(longest) {
			longest = like[i]
		}
	}
	var only *uuid.UUID
	if v := c.Query("channel"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			fail(c, chat.ErrNotFound)
			return
		}
		only = &id
	}
	before := time.Now().Add(time.Hour)
	if n, _ := strconv.ParseInt(c.Query("before"), 10, 64); n > 0 {
		before = time.UnixMicro(n)
	}
	const size = 30
	w, u := member(c).WorkspaceID, me(c).ID
	rows, err := s.Q.SearchMessages(c, db.SearchMessagesParams{UserID: u, WorkspaceID: w, OnlyChannel: only, Longest: longest, Words: like, Before: before, MaxRows: size + 1})
	if err != nil {
		fail(c, err)
		return
	}
	more := len(rows) > size
	if more {
		rows = rows[:size]
	}
	out := make([]found, len(rows))
	for i, m := range rows {
		out[i] = found{m.ID, m.ChannelID, m.ThreadID, m.UserID, m.BotID, m.Seq, around(m.Body, words), m.CreatedAt, m.CreatedAt.UnixMicro()}
	}
	files := []db.SearchFilesRow{}
	if c.Query("before") == "" {
		if files, err = s.Q.SearchFiles(c, db.SearchFilesParams{UserID: u, WorkspaceID: w, OnlyChannel: only, Words: like}); err != nil {
			fail(c, err)
			return
		}
	}
	c.JSON(200, gin.H{"messages": out, "files": files, "more": more})
}

// around cuts a long message down to the part where the first word is.
func around(body string, words []string) string {
	low := func(s string) []rune {
		r := []rune(s)
		for i := range r {
			r[i] = unicode.ToLower(r[i])
		}
		return r
	}
	text, hay := []rune(body), low(body)
	at := len(hay)
	for _, w := range words {
		n := low(w)
		for i := 0; i+len(n) <= len(hay) && i < at; i++ {
			if slices.Equal(hay[i:i+len(n)], n) {
				at = i
			}
		}
	}
	if at == len(hay) {
		at = 0
	}
	from, to := max(at-60, 0), min(at+180, len(text))
	out := string(text[from:to])
	if from > 0 {
		out = "…" + out
	}
	if to < len(text) {
		out += "…"
	}
	return out
}
