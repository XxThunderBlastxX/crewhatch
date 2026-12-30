// Package api is the server's HTTP and WebSocket surface.
package api

import (
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/crewhatch/crewhatch/internal/auth"
	"github.com/crewhatch/crewhatch/internal/bots"
	"github.com/crewhatch/crewhatch/internal/chat"
	"github.com/crewhatch/crewhatch/internal/config"
	"github.com/crewhatch/crewhatch/internal/db"
	"github.com/crewhatch/crewhatch/internal/hub"
	"github.com/crewhatch/crewhatch/internal/jobs"
	"github.com/crewhatch/crewhatch/internal/model"
	"github.com/crewhatch/crewhatch/internal/providers"
	"github.com/crewhatch/crewhatch/internal/roles"
	"github.com/crewhatch/crewhatch/internal/tools"
)

type Server struct {
	Config    *config.Config
	Q         *db.Queries
	Chat      *chat.Service
	Hub       *hub.Hub
	Bots      *bots.Engine
	Jobs      *jobs.Service
	Tools     *tools.Service
	Catalog   *roles.Catalog
	Providers *providers.Service
	Web       fs.FS // the built web app, or nil

	perAddress *auth.Limiter
	perAccount *auth.Limiter
	perWriter  *auth.Limiter
	perConnect *auth.Limiter
	perSearch  *auth.Limiter
	perReset   *auth.Limiter
	google     google
}

func (s *Server) Handler() http.Handler {
	s.perAddress = auth.NewLimiter(30, 10*time.Minute)
	s.perAccount = auth.NewLimiter(10, 10*time.Minute)
	s.perWriter = auth.NewLimiter(60, time.Minute)
	s.perConnect = auth.NewLimiter(20, 10*time.Minute)
	s.perReset = auth.NewLimiter(3, time.Hour)
	s.perSearch = auth.NewLimiter(120, time.Minute)

	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	// Forwarded addresses can be made up by anyone, so they only count when a
	// known proxy sent them.
	if err := r.SetTrustedProxies(s.Config.Proxies); err != nil {
		slog.Error("CREWHATCH_PROXIES isn't a list of addresses, so no proxy is trusted", "error", err)
		r.SetTrustedProxies(nil)
	}
	r.Use(gin.CustomRecovery(func(c *gin.Context, what any) {
		slog.Error("a request crashed", "path", c.Request.URL.Path, "error", what)
		c.AbortWithStatusJSON(500, gin.H{"error": "Something went wrong on the server."})
	}), headers)

	r.GET("/healthz", func(c *gin.Context) {
		if err := s.Chat.Pool.Ping(c); err != nil {
			c.String(503, "database unavailable")
			return
		}
		c.String(200, "ok")
	})

	a := r.Group("/api", func(c *gin.Context) {
		most := int64(256 << 10)
		if c.FullPath() == workbookPath && c.Request.Method == "PUT" {
			most = tools.MaxWorkbook
		}
		if c.FullPath() == uploadPath {
			most = maxFile
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, most)
		c.Header("Cache-Control", "no-store")
	})
	a.POST("/auth/signup", s.signup)
	a.POST("/auth/login", s.login)
	a.POST("/auth/logout", s.logout)
	a.GET("/auth/options", s.signInOptions)
	a.POST("/auth/forgot", s.forgot)
	a.POST("/auth/reset", s.reset)
	a.GET("/auth/google", s.googleStart)
	a.GET("/auth/google/callback", s.googleCallback)
	a.GET("/invites/:token", s.showInvite)
	a.POST("/runner/pair", s.pairRunner)
	a.GET("/runner/ws", s.runnerSocket)

	u := a.Group("", s.needUser)
	u.GET("/me", s.me)
	u.GET("/roles", func(c *gin.Context) {
		c.JSON(200, gin.H{"roles": s.Catalog.Roles, "categories": s.Catalog.Categories})
	})
	u.POST("/invites/:token/accept", s.acceptInvite)
	u.POST("/workspaces", s.createWorkspace)

	w := u.Group("/workspaces/:workspace", s.needMember)
	w.GET("", s.showWorkspace)
	w.GET("/ws", s.socket)
	w.DELETE("/runners/:runner", s.removeRunner)
	w.GET("/search", s.search)
	w.GET("/notices", s.listNotices)
	w.POST("/notices/read", s.readNotices)
	full := w.Group("", notGuest)
	full.POST("/channels", s.createChannel)
	full.POST("/dms", s.openDM)
	full.POST("/runners/pair", s.startPairing)
	full.GET("/notes", s.listNotes)
	full.POST("/notes", s.addNote)
	full.PUT("/notes/:note", s.changeNote)
	w.DELETE("/notes/:note", s.removeNote) // guests too, for what a bot saved from their words
	admin := w.Group("", needAdmin)
	admin.POST("/invites", s.createInvite)
	admin.DELETE("/members/:user", s.removeMember)
	admin.POST("/bots", s.addBot)
	admin.PUT("/bots/:bot/tools/:category", s.chooseTool)
	admin.GET("/bots/:bot/tools/:category", s.showTool)
	admin.PUT("/bots/:bot/tools/:category/rules", s.setToolRules)
	admin.GET("/connections", s.listConnections)
	admin.POST("/connections", s.connect)
	admin.POST("/connections/:connection/check", s.checkConnection)
	admin.DELETE("/connections/:connection", s.removeConnection)
	admin.GET("/workbooks/:category", s.downloadWorkbook)
	admin.PUT("/workbooks/:category", s.uploadWorkbook)
	admin.POST("/workbooks/:category/undo", s.undoWorkbook)
	admin.GET("/providers", s.listProviders)
	admin.POST("/providers", s.connectProvider)
	admin.DELETE("/providers/:provider", s.removeProvider)
	admin.GET("/providers/:provider/models", s.providerModels)
	admin.PUT("/model", s.chooseModel)
	admin.GET("/activity", s.activity)
	admin.GET("/limits", s.showLimits)
	admin.PUT("/limits", s.setLimits)

	ch := u.Group("/channels/:channel", s.needChannel)
	ch.GET("/messages", s.listMessages)
	ch.POST("/messages", s.postMessage)
	ch.POST("/read", s.markRead)
	ch.GET("/threads/:message", s.showThread)
	ch.POST("/files", s.uploadFile)
	ch.POST("/jobs", s.startJob)
	ch.POST("/people", s.addPeople)
	ch.DELETE("/people/:user", s.removePerson)

	j := u.Group("/jobs/:job", s.needJob)
	j.GET("/events", s.jobEvents)
	j.POST("/start", s.approveJob)
	j.POST("/stop", s.stopJob)

	u.GET("/files/:file", s.showFile)
	u.DELETE("/files/:file", s.deleteFile)
	u.POST("/tasks/:task/stop", s.stopTask)
	u.POST("/actions/:action/approve", s.decideAction(true))
	u.POST("/actions/:action/decline", s.decideAction(false))

	r.GET("/downloads/:file", s.download)
	r.NoRoute(s.static)
	// Refuses changes sent from other websites, on top of the SameSite cookie.
	return http.NewCrossOriginProtection().Handler(r)
}

const (
	workbookPath = "/api/workspaces/:workspace/workbooks/:category"
	uploadPath   = "/api/channels/:channel/files"
)

// runners lists the runner programs this server can hand out.
func (s *Server) runners() []string {
	out := []string{}
	files, _ := os.ReadDir(s.Config.RunnerDir)
	for _, f := range files {
		if f.Type().IsRegular() && strings.HasPrefix(f.Name(), "crewhatch-runner-") {
			out = append(out, f.Name())
		}
	}
	return out
}

func (s *Server) download(c *gin.Context) {
	if f := c.Param("file"); slices.Contains(s.runners(), f) {
		c.FileAttachment(filepath.Join(s.Config.RunnerDir, f), f)
		return
	}
	c.String(404, "not found")
}

func headers(c *gin.Context) {
	h := c.Writer.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https:; font-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'; object-src 'none'")
}

func (s *Server) static(c *gin.Context) {
	p := strings.TrimPrefix(path.Clean(c.Request.URL.Path), "/")
	if strings.HasPrefix(p, "api/") || c.Request.Method != "GET" && c.Request.Method != "HEAD" {
		c.JSON(404, gin.H{"error": "Not found."})
		return
	}
	if s.Web == nil {
		c.String(404, "The web app isn't built into this server. See README.md.")
		return
	}
	if info, err := fs.Stat(s.Web, p); p == "" || err != nil || info.IsDir() {
		if strings.HasPrefix(p, "assets/") {
			c.String(404, "not found")
			return
		}
		p = "index.html" // the web app reads the address itself
	}
	if strings.HasPrefix(p, "assets/") {
		c.Header("Cache-Control", "public, max-age=31536000, immutable") // names change with content
	} else {
		c.Header("Cache-Control", "no-cache")
	}
	if p == "index.html" {
		page, err := fs.ReadFile(s.Web, p)
		if err != nil {
			c.String(404, "The web app isn't built into this server. See README.md.")
			return
		}
		c.Data(200, "text/html; charset=utf-8", page)
		return
	}
	c.FileFromFS(p, http.FS(s.Web))
}

// fail answers with words for the person and keeps the cause for the log.
func fail(c *gin.Context, err error) {
	var m *jobs.Mistake
	var t *tools.Mistake
	var p *model.Problem
	var big *http.MaxBytesError
	switch {
	case errors.As(err, &t):
		c.AbortWithStatusJSON(400, gin.H{"error": t.Message})
	case errors.As(err, &p):
		c.AbortWithStatusJSON(400, gin.H{"error": p.Message})
	case errors.As(err, &m):
		c.AbortWithStatusJSON(400, gin.H{"error": m.Message})
	case errors.As(err, &big):
		c.AbortWithStatusJSON(413, gin.H{"error": "That is too large."})
	case errors.Is(err, chat.ErrNotFound), errors.Is(err, pgx.ErrNoRows):
		c.AbortWithStatusJSON(404, gin.H{"error": "Not found."})
	default:
		slog.Error("request failed", "path", c.FullPath(), "error", err)
		c.AbortWithStatusJSON(500, gin.H{"error": "Something went wrong on the server."})
	}
}

func refuse(c *gin.Context, status int, message string) {
	c.AbortWithStatusJSON(status, gin.H{"error": message})
}

func read(c *gin.Context, into any) bool {
	if err := c.ShouldBindJSON(into); err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			fail(c, err)
		} else {
			refuse(c, 400, "The request wasn't in the expected form.")
		}
		return false
	}
	return true
}

func param(c *gin.Context, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param(name))
	if err != nil {
		refuse(c, 404, "Not found.")
		return id, false
	}
	return id, true
}

func taken(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

func me(c *gin.Context) *db.User         { return c.MustGet("user").(*db.User) }
func member(c *gin.Context) *db.Member   { return c.MustGet("member").(*db.Member) }
func channel(c *gin.Context) *db.Channel { return c.MustGet("channel").(*db.Channel) }

func (s *Server) needMember(c *gin.Context) {
	id, ok := param(c, "workspace")
	if !ok {
		return
	}
	m, err := s.Q.GetMember(c, db.GetMemberParams{WorkspaceID: id, UserID: me(c).ID})
	if err != nil {
		fail(c, err) // the same answer whether the workspace exists or not
		return
	}
	c.Set("member", &m)
}

func needAdmin(c *gin.Context) {
	if r := member(c).Role; r != "owner" && r != "admin" {
		refuse(c, 403, "Only an owner or admin can do that.")
	}
}

func (s *Server) needChannel(c *gin.Context) {
	id, ok := param(c, "channel")
	if !ok {
		return
	}
	ch, err := s.Chat.Visible(c, me(c).ID, id)
	if err != nil {
		fail(c, err)
		return
	}
	c.Set("channel", ch)
}

func (s *Server) needJob(c *gin.Context) {
	id, ok := param(c, "job")
	if !ok {
		return
	}
	j, err := s.Q.GetJob(c, id)
	if err == nil {
		_, err = s.Chat.Visible(c, me(c).ID, j.ChannelID)
	}
	if err != nil {
		fail(c, err)
		return
	}
	c.Set("job", &j)
}
