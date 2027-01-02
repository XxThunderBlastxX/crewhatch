package api

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/crewhatch/crewhatch/internal/auth"
	"github.com/crewhatch/crewhatch/internal/chat"
	"github.com/crewhatch/crewhatch/internal/db"
	"github.com/crewhatch/crewhatch/internal/jobs"
	"github.com/crewhatch/crewhatch/internal/tools"
)

const page = 50

// listMessages has two forms. With ?since= it returns everything that changed
// after that number, for a tab that was away. Otherwise it returns a page of
// history, newest last, ending before ?before=.
func (s *Server) listMessages(c *gin.Context) {
	ch := channel(c)
	var rows []db.Message
	var err error
	more := false
	if v := c.Query("since"); v != "" {
		since, _ := strconv.ParseInt(v, 10, 64)
		rows, err = s.Q.ListMessagesSince(c, db.ListMessagesSinceParams{ChannelID: ch.ID, SinceRev: since, MaxRows: 201})
		if len(rows) > 200 {
			rows, more = rows[:200], true
		}
	} else {
		size, _ := strconv.Atoi(c.Query("limit")) // more at once, to get far back
		size = min(max(size, page), 200)
		before, _ := strconv.ParseInt(c.Query("before"), 10, 64)
		if before <= 0 {
			before = math.MaxInt64
		}
		rows, err = s.Q.ListMessages(c, db.ListMessagesParams{ChannelID: ch.ID, BeforeSeq: before, MaxRows: int32(size + 1)})
		if len(rows) > size {
			rows, more = rows[:size], true
		}
		slices.Reverse(rows)
	}
	if err != nil {
		fail(c, err)
		return
	}
	views, err := s.Chat.Views(c, rows)
	if err != nil {
		fail(c, err)
		return
	}
	// ch was read before the messages, so last_rev can only be too low, and a
	// client that starts from it can repeat a change but never miss one.
	c.JSON(200, gin.H{"messages": views, "more": more, "last_rev": ch.LastRev})
}

func (s *Server) postMessage(c *gin.Context) {
	var in struct {
		Body     string      `json:"body"`
		ClientID string      `json:"client_id"`
		ThreadID *uuid.UUID  `json:"thread_id"`
		Files    []uuid.UUID `json:"files"`
	}
	if !read(c, &in) {
		return
	}
	in.Body = strings.TrimSpace(strings.ReplaceAll(in.Body, "\x00", ""))
	if in.Body == "" && len(in.Files) == 0 || utf8.RuneCountInString(in.Body) > 20000 {
		refuse(c, 400, "Write a message of up to 20,000 characters.")
		return
	}
	if _, err := uuid.Parse(in.ClientID); err != nil {
		refuse(c, 400, "The request wasn't in the expected form.")
		return
	}
	u, ch := me(c).ID, channel(c)
	if !s.perWriter.Allow(u.String()) {
		refuse(c, 429, "You're sending messages very fast. Wait a moment.")
		return
	}
	if len(in.Files) > maxFiles {
		refuse(c, 400, fmt.Sprintf("Send up to %d files at once.", maxFiles))
		return
	}
	if in.ThreadID != nil {
		if _, ok := s.threadStart(c, *in.ThreadID); !ok {
			return
		}
	}
	m, err := s.Chat.Post(c, chat.Draft{
		Channel: ch.ID, User: &u, Body: in.Body, ClientID: &in.ClientID, Thread: in.ThreadID,
		With: func(_ pgx.Tx, q *db.Queries, m db.Message) error {
			for i, id := range in.Files {
				n, err := q.AttachFile(c, db.AttachFileParams{ID: id, MessageID: &m.ID, N: int32(i), UserID: u, ChannelID: ch.ID})
				if err != nil {
					return err
				}
				if n == 0 {
					return errNoFile
				}
			}
			return nil
		},
	})
	if errors.Is(err, errNoFile) {
		refuse(c, 400, "One of the files is gone. Add it again.")
		return
	}
	if taken(err) {
		// The browser sent it again after a lost answer. It is already here.
		old, err := s.Q.GetMessageByClientID(c, db.GetMessageByClientIDParams{ChannelID: ch.ID, UserID: &u, ClientID: &in.ClientID})
		if err != nil {
			fail(c, err)
			return
		}
		views, err := s.Chat.Views(c, []db.Message{old})
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(200, views[0])
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	s.tell(c, ch, m)
	if err := s.Bots.Wake(c, ch, m); err != nil {
		fail(c, err)
		return
	}
	c.JSON(201, m)
}

func (s *Server) markRead(c *gin.Context) {
	var in struct {
		Seq      int64      `json:"seq"`
		ThreadID *uuid.UUID `json:"thread_id"` // set when a thread was read, not the channel
	}
	if !read(c, &in) {
		return
	}
	var err error
	if in.ThreadID == nil {
		err = s.Q.MarkRead(c, db.MarkReadParams{ChannelID: channel(c).ID, UserID: me(c).ID, LastSeq: max(in.Seq, 0)})
	}
	if err == nil {
		_, err = s.Q.ReadNotices(c, db.ReadNoticesParams{UserID: me(c).ID, ChannelID: channel(c).ID, Seq: in.Seq, ThreadID: in.ThreadID})
	}
	if err != nil {
		fail(c, err)
		return
	}
	c.Status(204)
}

// socket carries live events to one browser tab. Everything the tab sends goes
// over ordinary requests, so there is one place that checks permissions.
func (s *Server) socket(c *gin.Context) {
	ws, err := websocket.Accept(c.Writer, c.Request, nil) // refuses other origins
	if err != nil {
		return
	}
	defer ws.CloseNow()
	client := s.Hub.Join(member(c).WorkspaceID, me(c).ID)
	defer s.Hub.Leave(client)
	ctx := ws.CloseRead(c.Request.Context())
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	token, _ := c.Cookie(s.cookieName())
	for {
		select {
		case <-ctx.Done():
			return
		case <-client.Gone:
			ws.Close(websocket.StatusTryAgainLater, "reconnect")
			return
		case data := <-client.Send:
			if ws.Write(ctx, websocket.MessageText, data) != nil {
				return
			}
		case <-ping.C:
			// Also ends the feed soon after someone signs out elsewhere.
			if _, err := s.Q.GetSessionUser(ctx, auth.Hash(token)); errors.Is(err, pgx.ErrNoRows) {
				ws.Close(websocket.StatusPolicyViolation, "signed out")
				return
			}
			if ws.Ping(ctx) != nil {
				return
			}
		}
	}
}

func (s *Server) startPairing(c *gin.Context) {
	code, hash := auth.NewCode()
	ends := time.Now().Add(10 * time.Minute)
	if err := s.Q.CreatePairing(c, db.CreatePairingParams{CodeHash: hash, WorkspaceID: member(c).WorkspaceID, UserID: me(c).ID, ExpiresAt: ends}); err != nil {
		fail(c, err)
		return
	}
	c.JSON(201, gin.H{"code": code, "expires_at": ends, "server": s.Config.PublicURL})
}

func (s *Server) pairRunner(c *gin.Context) {
	var in struct{ Code, Name string }
	if !read(c, &in) || s.slowDown(c, "") {
		return
	}
	var ok bool
	if in.Name, ok = name(in.Name, 60); !ok {
		refuse(c, 400, "Give this computer a name, up to 60 characters.")
		return
	}
	p, err := s.Q.TakePairing(c, auth.Hash(auth.NormalCode(in.Code)))
	if errors.Is(err, pgx.ErrNoRows) {
		refuse(c, 404, "That code is wrong or has expired. Get a new one in Crewhatch.")
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	token, hash := auth.NewToken()
	r, err := s.Q.CreateRunner(c, db.CreateRunnerParams{WorkspaceID: p.WorkspaceID, UserID: p.UserID, Name: in.Name, TokenHash: hash})
	if err != nil {
		fail(c, err)
		return
	}
	w, err := s.Q.GetWorkspace(c, p.WorkspaceID)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(201, gin.H{"id": r.ID, "token": token, "workspace": w.Name})
}

func (s *Server) runnerSocket(c *gin.Context) {
	token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
	if !ok {
		refuse(c, 401, "This runner isn't paired.")
		return
	}
	r, err := s.Q.GetRunnerByToken(c, auth.Hash(token))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			refuse(c, 401, "This computer was removed from Crewhatch. Pair it again.")
			return
		}
		fail(c, err)
		return
	}
	ws, err := websocket.Accept(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	s.Jobs.Serve(c.Request.Context(), ws, r)
}

func (s *Server) removeRunner(c *gin.Context) {
	id, ok := param(c, "runner")
	if !ok {
		return
	}
	n, err := s.Q.DeleteRunner(c, db.DeleteRunnerParams{ID: id, UserID: me(c).ID})
	if err != nil {
		fail(c, err)
		return
	}
	if n == 0 {
		fail(c, chat.ErrNotFound)
		return
	}
	s.Jobs.Disconnect(id)
	c.Status(204)
}

func (s *Server) startJob(c *gin.Context) {
	var in struct {
		RunnerID uuid.UUID `json:"runner_id"`
		Repo     string    `json:"repo"`
		Task     string    `json:"task"`
		jobs.Choice
	}
	if !read(c, &in) {
		return
	}
	ch := channel(c)
	if m, ok := s.channelMember(c); !ok {
		return
	} else if m.Role == tools.Guest {
		refuse(c, 403, "Guests can't start coding jobs.")
		return
	}
	list, err := s.Q.ListBots(c, ch.WorkspaceID)
	if err != nil {
		fail(c, err)
		return
	}
	var bot *db.Bot
	for i, b := range list {
		if r := s.Catalog.Role(b.RoleID); r != nil && slices.Contains(r.Needs, "coding_agent") {
			bot = &list[i]
			break
		}
	}
	if bot == nil {
		refuse(c, 400, "Add an Engineer to your team first.")
		return
	}
	m, err := s.Jobs.Start(c, jobs.Ask{Channel: ch, Bot: bot.ID, User: me(c).ID, Runner: in.RunnerID, Repo: in.Repo, Choice: in.Choice, Task: in.Task})
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, m)
}

func (s *Server) jobEvents(c *gin.Context) {
	list, err := s.Q.ListJobEvents(c, c.MustGet("job").(*db.Job).ID)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"events": list})
}

func (s *Server) approveJob(c *gin.Context) {
	var choice *jobs.Choice // without one, the job starts as it was proposed
	if c.Request.ContentLength != 0 {
		choice = &jobs.Choice{}
		if !read(c, choice) {
			return
		}
	}
	if err := s.Jobs.Approve(c, *c.MustGet("job").(*db.Job), me(c).ID, choice); err != nil {
		fail(c, err)
		return
	}
	c.Status(204)
}

func (s *Server) stopJob(c *gin.Context) {
	j := c.MustGet("job").(*db.Job)
	if j.RequestedBy != me(c).ID {
		m, err := s.Q.GetMember(c, db.GetMemberParams{WorkspaceID: j.WorkspaceID, UserID: me(c).ID})
		if err != nil || !tools.IsAdmin(m.Role) {
			refuse(c, 403, "Only the person who asked, or an admin, can stop this job.")
			return
		}
	}
	if err := s.Jobs.Stop(c, *j); err != nil {
		fail(c, err)
		return
	}
	c.Status(204)
}
