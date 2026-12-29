package api

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/crewhatch/crewhatch/internal/chat"
	"github.com/crewhatch/crewhatch/internal/db"
	"github.com/crewhatch/crewhatch/internal/roles"
	"github.com/crewhatch/crewhatch/internal/tools"
)

// connectionView is a connection as admins see it. The key never leaves the server.
type connectionView struct {
	ID        uuid.UUID      `json:"id"`
	Name      string         `json:"name"`
	URL       string         `json:"url"`
	HasKey    bool           `json:"has_key"`
	Problem   string         `json:"problem"`
	CheckedAt time.Time      `json:"checked_at"`
	Actions   []tools.Action `json:"actions"`
}

func viewConnection(c *db.Connection) connectionView {
	v := connectionView{c.ID, c.Name, c.Url, len(c.Secret) > 0, c.Problem, c.CheckedAt, withoutSchema(tools.Actions(c))}
	return v
}

func withoutSchema(list []tools.Action) []tools.Action {
	out := slices.Clone(list)
	for i := range out {
		out[i].Schema = nil
	}
	return out
}

func (s *Server) listConnections(c *gin.Context) {
	list, err := s.Q.ListConnections(c, member(c).WorkspaceID)
	if err != nil {
		fail(c, err)
		return
	}
	out := make([]connectionView, len(list))
	for i := range list {
		out[i] = viewConnection(&list[i])
	}
	c.JSON(200, gin.H{"connections": out})
}

func (s *Server) connect(c *gin.Context) {
	var in struct{ Name, URL, Header, Key string }
	if !read(c, &in) {
		return
	}
	// Each try reaches out to another machine, so there is a limit.
	if !s.perConnect.Allow(me(c).ID.String()) {
		refuse(c, 429, "Too many tries. Wait a few minutes.")
		return
	}
	var ok bool
	if in.Name, ok = name(in.Name, 60); !ok {
		refuse(c, 400, "Give this tool a name, up to 60 characters.")
		return
	}
	conn, err := s.Tools.Connect(c, member(c).WorkspaceID, me(c).ID, tools.Address{Name: in.Name, URL: in.URL, Header: in.Header, Key: in.Key})
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(201, viewConnection(conn))
}

func (s *Server) connection(c *gin.Context) *db.Connection {
	id, ok := param(c, "connection")
	if !ok {
		return nil
	}
	conn, err := s.Q.GetConnection(c, db.GetConnectionParams{ID: id, WorkspaceID: member(c).WorkspaceID})
	if err != nil {
		fail(c, err)
		return nil
	}
	return &conn
}

func (s *Server) checkConnection(c *gin.Context) {
	conn := s.connection(c)
	if conn == nil {
		return
	}
	if !s.perConnect.Allow(me(c).ID.String()) {
		refuse(c, 429, "Too many tries. Wait a few minutes.")
		return
	}
	err := s.Tools.Check(c, conn)
	s.changed(conn.WorkspaceID)
	if err != nil {
		fail(c, err)
		return
	}
	if conn = s.connection(c); conn != nil {
		c.JSON(200, viewConnection(conn))
	}
}

func (s *Server) removeConnection(c *gin.Context) {
	conn := s.connection(c)
	if conn == nil {
		return
	}
	if _, err := s.Q.DeleteConnection(c, db.DeleteConnectionParams{ID: conn.ID, WorkspaceID: conn.WorkspaceID}); err != nil {
		fail(c, err)
		return
	}
	s.changed(conn.WorkspaceID)
	c.Status(204)
}

// needBotTool finds the teammate and category in the address, and checks that
// they belong together.
func (s *Server) needBotTool(c *gin.Context) (*db.Bot, *roles.Category) {
	id, ok := param(c, "bot")
	if !ok {
		return nil, nil
	}
	b, err := s.Q.GetBot(c, id)
	if err != nil || b.WorkspaceID != member(c).WorkspaceID {
		fail(c, chat.ErrNotFound)
		return nil, nil
	}
	category := c.Param("category")
	r := s.Catalog.Role(b.RoleID)
	if r == nil || category == "coding_agent" || !slices.Contains(r.Needs, category) && !slices.Contains(r.Extras, category) {
		refuse(c, 400, "That tool doesn't fit this teammate.")
		return nil, nil
	}
	return &b, s.Catalog.Category(category)
}

func (s *Server) chooseTool(c *gin.Context) {
	b, cat := s.needBotTool(c)
	if b == nil {
		return
	}
	var in struct {
		OptionID     string     `json:"option_id"`
		ConnectionID *uuid.UUID `json:"connection_id"`
	}
	if !read(c, &in) {
		return
	}
	o := s.Catalog.Option(cat.ID, in.OptionID)
	if o == nil || o.Later || o.BuiltIn && in.ConnectionID != nil {
		refuse(c, 400, "That tool can't be used here.")
		return
	}
	rules := map[string]string{}
	if o.BuiltIn {
		rules = tools.Rules(tools.Actions(nil))
	} else if in.ConnectionID != nil {
		conn, err := s.Q.GetConnection(c, db.GetConnectionParams{ID: *in.ConnectionID, WorkspaceID: b.WorkspaceID})
		if err != nil {
			fail(c, err)
			return
		}
		rules = tools.Rules(tools.Actions(&conn))
	}
	saved, _ := json.Marshal(rules)
	err := pgx.BeginFunc(c, s.Chat.Pool, func(tx pgx.Tx) error {
		q := s.Q.WithTx(tx)
		if o.BuiltIn {
			if err := s.Tools.EnsureWorkbook(c, q, b.WorkspaceID, cat); err != nil {
				return err
			}
		}
		return q.SetBotTool(c, db.SetBotToolParams{BotID: b.ID, Category: cat.ID, OptionID: o.ID, ConnectionID: in.ConnectionID, Rules: saved})
	})
	if err != nil {
		fail(c, err)
		return
	}
	s.changed(b.WorkspaceID)
	c.Status(204)
}

type actionView struct {
	tools.Action
	Rule string `json:"rule"`
}

// showTool is what an admin needs to decide what a teammate may do.
func (s *Server) showTool(c *gin.Context) {
	b, cat := s.needBotTool(c)
	if b == nil {
		return
	}
	bt, err := s.Q.GetBotTool(c, db.GetBotToolParams{BotID: b.ID, Category: cat.ID})
	if err != nil {
		fail(c, err)
		return
	}
	var conn *db.Connection
	out := gin.H{"shared": bt.Shared, "private": cat.Private, "actions": []actionView{}}
	if bt.ConnectionID != nil {
		got, err := s.Q.GetConnection(c, db.GetConnectionParams{ID: *bt.ConnectionID, WorkspaceID: b.WorkspaceID})
		if err != nil {
			fail(c, err)
			return
		}
		conn = &got
		out["connection"] = viewConnection(conn)
	}
	o := s.Catalog.Option(cat.ID, bt.OptionID)
	if builtIn := o != nil && o.BuiltIn; builtIn || conn != nil {
		rules := map[string]string{}
		json.Unmarshal(bt.Rules, &rules)
		list := []actionView{}
		for _, a := range withoutSchema(tools.Actions(conn)) {
			v := actionView{a, rules[a.Name]}
			if v.Rule == "" {
				v.Rule = tools.Off
			}
			list = append(list, v)
		}
		out["actions"] = list
		if builtIn {
			w, err := s.Q.GetWorkbook(c, db.GetWorkbookParams{WorkspaceID: b.WorkspaceID, Category: cat.ID})
			if err != nil {
				fail(c, err)
				return
			}
			out["workbook"] = gin.H{"size": len(w.Data), "updated_at": w.UpdatedAt, "can_undo": w.Previous != nil}
		}
	}
	c.JSON(200, out)
}

func (s *Server) setToolRules(c *gin.Context) {
	b, cat := s.needBotTool(c)
	if b == nil {
		return
	}
	var in struct {
		Rules  map[string]string `json:"rules"`
		Shared bool              `json:"shared"`
	}
	if !read(c, &in) {
		return
	}
	for n, r := range in.Rules {
		if len(n) > 128 || len(in.Rules) > 200 || r != tools.Allow && r != tools.Ask && r != tools.Off {
			refuse(c, 400, "The request wasn't in the expected form.")
			return
		}
	}
	saved, _ := json.Marshal(in.Rules)
	if in.Rules == nil {
		saved = []byte("{}")
	}
	n, err := s.Q.SetToolRules(c, db.SetToolRulesParams{BotID: b.ID, Category: cat.ID, Rules: saved, Shared: in.Shared})
	if err == nil && n == 0 {
		err = chat.ErrNotFound
	}
	if err != nil {
		fail(c, err)
		return
	}
	s.changed(b.WorkspaceID)
	c.Status(204)
}

func (s *Server) downloadWorkbook(c *gin.Context) {
	w, err := s.Q.GetWorkbook(c, db.GetWorkbookParams{WorkspaceID: member(c).WorkspaceID, Category: c.Param("category")})
	if err != nil {
		fail(c, err)
		return
	}
	c.Header("Content-Disposition", `attachment; filename="`+w.Category+`.xlsx"`)
	c.Data(200, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", w.Data)
}

func (s *Server) uploadWorkbook(c *gin.Context) {
	data, err := io.ReadAll(c.Request.Body)
	if err != nil {
		fail(c, err)
		return
	}
	if err := tools.CheckWorkbook(data); err != nil {
		fail(c, err)
		return
	}
	key := db.LockWorkbookParams{WorkspaceID: member(c).WorkspaceID, Category: c.Param("category")}
	err = pgx.BeginFunc(c, s.Chat.Pool, func(tx pgx.Tx) error {
		q := s.Q.WithTx(tx)
		if _, err := q.LockWorkbook(c, key); err != nil {
			return err
		}
		return q.SaveWorkbook(c, db.SaveWorkbookParams{WorkspaceID: key.WorkspaceID, Category: key.Category, Data: data})
	})
	if err != nil {
		fail(c, err)
		return
	}
	c.Status(204)
}

func (s *Server) undoWorkbook(c *gin.Context) {
	n, err := s.Q.UndoWorkbook(c, db.UndoWorkbookParams{WorkspaceID: member(c).WorkspaceID, Category: c.Param("category")})
	if err != nil {
		fail(c, err)
		return
	}
	if n == 0 {
		refuse(c, 409, "There is no change to undo.")
		return
	}
	c.Status(204)
}

func (s *Server) decideAction(yes bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := param(c, "action")
		if !ok {
			return
		}
		if err := s.Tools.Decide(c, id, me(c).ID, yes); err != nil {
			fail(c, err)
			return
		}
		c.Status(204)
	}
}

const logPage = 50

// activity is the log for admins. What was asked in someone else's private chat
// stays private: only that a tool was used is shown.
func (s *Server) activity(c *gin.Context) {
	before := time.Now().Add(time.Hour)
	if v := c.Query("before"); v != "" {
		t, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			refuse(c, 400, "The request wasn't in the expected form.")
			return
		}
		before = time.UnixMicro(t)
	}
	rows, err := s.Q.ListActivity(c, db.ListActivityParams{WorkspaceID: member(c).WorkspaceID, Viewer: me(c).ID, Before: before, MaxRows: logPage + 1})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		fail(c, err)
		return
	}
	more := len(rows) > logPage
	if more {
		rows = rows[:logPage]
	}
	out := make([]gin.H, len(rows))
	for i, r := range rows {
		title, input, result := r.Title, r.Input, r.Result
		if r.Private {
			title, input, result = "", nil, ""
		}
		out[i] = gin.H{
			"id": r.ID, "at": r.CreatedAt, "cursor": r.CreatedAt.UnixMicro(), "bot": r.BotName, "asked_by": r.RequesterName, "decided_by": r.DeciderName,
			"category": r.Category, "source": r.Source, "tool": r.Tool, "title": title, "input": input, "result": result,
			"changes": r.Changes, "status": r.Status, "private": r.Private,
		}
	}
	c.JSON(200, gin.H{"activity": out, "more": more})
}
