package api

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/crewhatch/crewhatch/internal/auth"
	"github.com/crewhatch/crewhatch/internal/chat"
	"github.com/crewhatch/crewhatch/internal/db"
	"github.com/crewhatch/crewhatch/internal/hub"
	"github.com/crewhatch/crewhatch/internal/jobs"
	"github.com/crewhatch/crewhatch/internal/model"
	"github.com/crewhatch/crewhatch/internal/tools"
)

func (s *Server) createWorkspace(c *gin.Context) {
	var in struct {
		Name  string
		Roles []string
	}
	if !read(c, &in) {
		return
	}
	var ok bool
	if in.Name, ok = name(in.Name, 60); !ok {
		refuse(c, 400, "Give your team a name, up to 60 characters.")
		return
	}
	if len(in.Roles) == 0 {
		refuse(c, 400, "Pick at least one teammate.")
		return
	}
	seen := map[string]bool{}
	for _, id := range in.Roles {
		if s.Catalog.Role(id) == nil || seen[id] {
			refuse(c, 400, "One of those roles doesn't exist, or was picked twice.")
			return
		}
		seen[id] = true
	}
	var w db.Workspace
	var general db.Channel
	var crew []db.Bot
	err := pgx.BeginFunc(c, s.Chat.Pool, func(tx pgx.Tx) error {
		q := s.Q.WithTx(tx)
		var err error
		if w, err = q.CreateWorkspace(c, db.CreateWorkspaceParams{Name: in.Name, CreatedBy: me(c).ID}); err != nil {
			return err
		}
		if err = q.AddMember(c, db.AddMemberParams{WorkspaceID: w.ID, UserID: me(c).ID, Role: "owner"}); err != nil {
			return err
		}
		for _, r := range s.Catalog.Roles { // in the catalog's order, not the click order
			if !seen[r.ID] {
				continue
			}
			b, err := q.CreateBot(c, db.CreateBotParams{WorkspaceID: w.ID, RoleID: r.ID, Name: r.Name, Handle: r.Handle})
			if err != nil {
				return err
			}
			crew = append(crew, b)
		}
		general, err = q.CreateChannel(c, db.CreateChannelParams{WorkspaceID: w.ID, Name: "general", Topic: "For everyone on the team", CreatedBy: &w.CreatedBy})
		return err
	})
	if err != nil {
		fail(c, err)
		return
	}
	for _, b := range crew {
		r := s.Catalog.Role(b.RoleID)
		hello := fmt.Sprintf("Hi, I'm %s. Come to me for %s.", r.Name, listOf(r.Handles))
		if _, err := s.Chat.Post(c, chat.Draft{Channel: general.ID, Bot: &b.ID, Body: hello}); err != nil {
			fail(c, err)
			return
		}
	}
	c.JSON(201, gin.H{"id": w.ID, "channel_id": general.ID})
}

func listOf(items []string) string {
	low := make([]string, len(items))
	for i, it := range items {
		r, n := utf8.DecodeRuneInString(it)
		low[i] = strings.ToLower(string(r)) + it[n:]
	}
	if len(low) < 2 {
		return strings.Join(low, "")
	}
	return strings.Join(low[:len(low)-1], ", ") + " and " + low[len(low)-1]
}

type botView struct {
	db.Bot
	Tools []toolView `json:"tools"`
	State string     `json:"state"` // ready, needs_setup or limited
}

type toolView struct {
	Category string `json:"category"`
	Required bool   `json:"required"`
	Option   string `json:"option"`
	Status   string `json:"status"` // connected, broken, chosen or empty
	Source   string `json:"source"` // the connection's name
	Problem  string `json:"problem"`
}

// botViews says what each bot has and still needs, for the person looking. The
// coding agent is personal: it counts as connected when their computer has one.
func (s *Server) botViews(c *gin.Context, workspace uuid.UUID) ([]botView, error) {
	list, err := s.Q.ListBots(c, workspace)
	if err != nil {
		return nil, err
	}
	rows, err := s.Q.ListBotTools(c, workspace)
	if err != nil {
		return nil, err
	}
	conns, err := s.Q.ListConnections(c, workspace)
	if err != nil {
		return nil, err
	}
	chosen := map[uuid.UUID]map[string]db.BotTool{}
	for _, t := range rows {
		if chosen[t.BotID] == nil {
			chosen[t.BotID] = map[string]db.BotTool{}
		}
		chosen[t.BotID][t.Category] = t
	}
	mine, err := s.Q.ListRunnersForUser(c, db.ListRunnersForUserParams{WorkspaceID: workspace, UserID: me(c).ID})
	if err != nil {
		return nil, err
	}
	agent := ""
	for _, r := range mine {
		if agents, _ := jobs.Offers(r); len(agents) > 0 && s.Jobs.Online(r.ID) && agent == "" {
			agent = agents[0].ID
		}
	}
	out := make([]botView, 0, len(list))
	for _, b := range list {
		v := botView{Bot: b, Tools: []toolView{}, State: "ready"}
		if r := s.Catalog.Role(b.RoleID); r != nil {
			add := func(category string, required bool) {
				t := toolView{Category: category, Required: required, Option: chosen[b.ID][category].OptionID, Status: "empty"}
				if o := s.Catalog.Option(category, t.Option); o != nil {
					t.Status = "chosen"
					if o.BuiltIn {
						t.Status = "connected"
					}
				}
				for _, conn := range conns {
					if id := chosen[b.ID][category].ConnectionID; id != nil && *id == conn.ID {
						t.Status, t.Source, t.Problem = "connected", conn.Name, conn.Problem
						if conn.Problem != "" {
							t.Status = "broken"
						}
					}
				}
				if category == "coding_agent" {
					t.Option, t.Status = agent, "empty"
					if agent != "" {
						t.Status = "connected"
					}
				}
				switch {
				case required && t.Status != "connected" && t.Status != "broken":
					v.State = "needs_setup"
				case t.Status == "broken" && v.State == "ready":
					v.State = "limited"
				}
				v.Tools = append(v.Tools, t)
			}
			for _, id := range r.Needs {
				add(id, true)
			}
			for _, id := range r.Extras {
				add(id, false)
			}
		}
		out = append(out, v)
	}
	return out, nil
}

type runnerView struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Online bool      `json:"online"`
	Agents any       `json:"agents"`
	Repos  any       `json:"repos"`
}

func (s *Server) showWorkspace(c *gin.Context) {
	id := member(c).WorkspaceID
	w, err := s.Q.GetWorkspace(c, id)
	if err != nil {
		fail(c, err)
		return
	}
	guest := member(c).Role == tools.Guest
	people, err := s.Q.ListMembers(c, id)
	if guest {
		var near []db.ListMembersForGuestRow
		near, err = s.Q.ListMembersForGuest(c, db.ListMembersForGuestParams{WorkspaceID: id, GuestID: me(c).ID})
		people = nil
		for _, p := range near {
			people = append(people, db.ListMembersRow(p))
		}
	}
	if err != nil {
		fail(c, err)
		return
	}
	online := s.Hub.Online(id)
	members := make([]gin.H, len(people))
	for i, p := range people {
		members[i] = gin.H{"id": p.ID, "name": p.Name, "role": p.Role, "online": online[p.ID]}
	}
	crew, err := s.botViews(c, id)
	if err != nil {
		fail(c, err)
		return
	}
	if guest { // what the team connected isn't theirs to know
		for i := range crew {
			crew[i].Tools, crew[i].State = []toolView{}, "ready"
		}
	}
	channels, err := s.Q.ListVisibleChannels(c, db.ListVisibleChannelsParams{WorkspaceID: id, UserID: me(c).ID})
	if err != nil {
		fail(c, err)
		return
	}
	mine, err := s.Q.ListRunnersForUser(c, db.ListRunnersForUserParams{WorkspaceID: id, UserID: me(c).ID})
	if err != nil {
		fail(c, err)
		return
	}
	computers := make([]runnerView, len(mine))
	for i, r := range mine {
		_, repos := jobs.Offers(r)
		computers[i] = runnerView{r.ID, r.Name, s.Jobs.Online(r.ID), jobs.Agents(r), repos}
	}
	warnings := []string{}
	if tools.IsAdmin(member(c).Role) {
		m, err := s.Bots.Meter(c, id)
		if err != nil {
			fail(c, err)
			return
		}
		list := make([]db.Bot, len(crew))
		for i, b := range crew {
			list[i] = b.Bot
		}
		warnings = m.Warnings(list)
	}
	brain, err := s.Bots.ModelFor(c, id)
	var broken *model.Problem
	if err != nil && !errors.As(err, &broken) {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{
		"id": w.ID, "name": w.Name, "role": member(c).Role, "warnings": warnings,
		"members": members, "bots": crew, "channels": channels, "runners": computers,
		"model":     gin.H{"real": broken != nil || brain.Real()},
		"downloads": s.runners(),
	})
}

// changed asks every open tab to load the workspace again.
func (s *Server) changed(workspace uuid.UUID) {
	s.Hub.Publish(workspace, nil, hub.Event{Type: "workspace", Data: gin.H{}})
}

func (s *Server) createInvite(c *gin.Context) {
	var in struct {
		Role       string      `json:"role"`
		ChannelIDs []uuid.UUID `json:"channel_ids"` // for a guest
	}
	if !read(c, &in) {
		return
	}
	uses, where := int32(25), []uuid.UUID{}
	switch in.Role {
	case "member", "admin":
	case tools.Guest:
		uses, where = 1, in.ChannelIDs
		if len(where) == 0 || len(where) > 100 {
			refuse(c, 400, "Pick at least one channel for the guest.")
			return
		}
		for _, id := range where {
			ch, err := s.Chat.Visible(c, me(c).ID, id)
			if err != nil {
				fail(c, err)
				return
			}
			if ch.WorkspaceID != member(c).WorkspaceID || ch.Kind != "channel" {
				refuse(c, 400, "Pick channels of this team.")
				return
			}
		}
	default:
		refuse(c, 400, "Invite someone as a member, an admin or a guest.")
		return
	}
	token, hash := auth.NewToken()
	i, err := s.Q.CreateInvite(c, db.CreateInviteParams{
		WorkspaceID: member(c).WorkspaceID, TokenHash: hash, Role: in.Role, CreatedBy: me(c).ID,
		MaxUses: uses, ExpiresAt: time.Now().Add(7 * 24 * time.Hour), ChannelIds: where,
	})
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(201, gin.H{"url": s.Config.PublicURL + "/join/" + token, "expires_at": i.ExpiresAt, "max_uses": i.MaxUses})
}

func (s *Server) showInvite(c *gin.Context) {
	if s.slowDown(c, "") {
		return
	}
	i, err := s.Q.GetInvite(c, auth.Hash(c.Param("token")))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			refuse(c, 404, "This invite has expired or was used up. Ask for a new one.")
			return
		}
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"workspace": i.WorkspaceName, "invited_by": i.InviterName, "role": i.Role})
}

func (s *Server) acceptInvite(c *gin.Context) {
	hash := auth.Hash(c.Param("token"))
	i, err := s.Q.GetInvite(c, hash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			refuse(c, 404, "This invite has expired or was used up. Ask for a new one.")
			return
		}
		fail(c, err)
		return
	}
	m, err := s.Q.GetMember(c, db.GetMemberParams{WorkspaceID: i.WorkspaceID, UserID: me(c).ID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		fail(c, err)
		return
	}
	// A guest can use another invite, for more channels or to join the team.
	if err == nil && m.Role != tools.Guest {
		c.JSON(200, gin.H{"id": i.WorkspaceID}) // already in, so don't use up a place
		return
	}
	err = pgx.BeginFunc(c, s.Chat.Pool, func(tx pgx.Tx) error {
		q := s.Q.WithTx(tx)
		used, err := q.UseInvite(c, hash)
		if err != nil {
			return err
		}
		if err := q.AddMember(c, db.AddMemberParams{WorkspaceID: used.WorkspaceID, UserID: me(c).ID, Role: used.Role}); err != nil {
			return err
		}
		if used.Role != tools.Guest {
			return q.PromoteGuest(c, db.PromoteGuestParams{WorkspaceID: used.WorkspaceID, UserID: me(c).ID, Role: used.Role})
		}
		n, err := q.AddInvitedGuest(c, db.AddInvitedGuestParams{InviteID: used.ID, GuestID: me(c).ID})
		if err == nil && n == 0 { // whoever sent it has left those channels since
			err = pgx.ErrNoRows
		}
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		refuse(c, 404, "This invite has expired or was used up. Ask for a new one.")
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	s.changed(i.WorkspaceID)
	c.JSON(200, gin.H{"id": i.WorkspaceID})
}

func (s *Server) removeMember(c *gin.Context) {
	id, ok := param(c, "user")
	if !ok {
		return
	}
	w := member(c).WorkspaceID
	other, err := s.Q.GetMember(c, db.GetMemberParams{WorkspaceID: w, UserID: id})
	if err != nil {
		fail(c, err)
		return
	}
	if other.Role == "owner" || other.Role == "admin" && member(c).Role != "owner" {
		refuse(c, 403, "Only the owner can remove an admin, and the owner can't be removed.")
		return
	}
	err = pgx.BeginFunc(c, s.Chat.Pool, func(tx pgx.Tx) error {
		q := s.Q.WithTx(tx)
		if err := q.LeaveChannels(c, db.LeaveChannelsParams{WorkspaceID: w, UserID: id}); err != nil {
			return err
		}
		if _, err := q.RemoveMember(c, db.RemoveMemberParams{WorkspaceID: w, UserID: id}); err != nil {
			return err
		}
		return q.CloseHostless(c, w)
	})
	if err != nil {
		fail(c, err)
		return
	}
	s.Hub.Kick(w, id)
	s.Jobs.DisconnectUser(w, id)
	s.changed(w)
	c.Status(204)
}

func (s *Server) addBot(c *gin.Context) {
	var in struct {
		RoleID string `json:"role_id"`
	}
	if !read(c, &in) {
		return
	}
	r := s.Catalog.Role(in.RoleID)
	if r == nil {
		refuse(c, 400, "That role doesn't exist.")
		return
	}
	b, err := s.Q.CreateBot(c, db.CreateBotParams{WorkspaceID: member(c).WorkspaceID, RoleID: r.ID, Name: r.Name, Handle: r.Handle})
	if taken(err) {
		refuse(c, 409, r.Name+" is already on your team.")
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	s.changed(b.WorkspaceID)
	c.JSON(201, b)
}

var channelName = regexp.MustCompile(`^[\p{L}\p{M}\p{N}][\p{L}\p{M}\p{N}_-]{0,39}$`)

func (s *Server) createChannel(c *gin.Context) {
	var in struct {
		Name    string      `json:"name"`
		Topic   string      `json:"topic"`
		Private bool        `json:"private"`
		UserIDs []uuid.UUID `json:"user_ids"` // who to bring in, besides yourself
	}
	if !read(c, &in) {
		return
	}
	in.Name = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(strings.TrimPrefix(in.Name, "#"))), " ", "-")
	if !channelName.MatchString(in.Name) {
		refuse(c, 400, "Use letters, numbers and dashes, up to 40 characters.")
		return
	}
	if in.Topic, _ = name(in.Topic, 200); utf8.RuneCountInString(in.Topic) > 200 {
		refuse(c, 400, "Keep the description under 200 characters.")
		return
	}
	id := me(c).ID
	if !s.mayAdd(c, member(c), in.Private, in.UserIDs) {
		return
	}
	used, err := s.nameInUse(c, member(c).WorkspaceID, in.Name)
	if err != nil {
		fail(c, err)
		return
	}
	var ch db.Channel
	if !used {
		err = pgx.BeginFunc(c, s.Chat.Pool, func(tx pgx.Tx) error {
			q := s.Q.WithTx(tx)
			var err error
			if ch, err = q.CreateChannel(c, db.CreateChannelParams{
				WorkspaceID: member(c).WorkspaceID, Name: in.Name, Topic: in.Topic, CreatedBy: &id, Private: in.Private,
			}); err != nil {
				return err
			}
			users := in.UserIDs
			if in.Private {
				users = append(users, id)
			}
			for _, u := range users {
				if err := q.AddChannelUser(c, db.AddChannelUserParams{ChannelID: ch.ID, UserID: u}); err != nil {
					return err
				}
			}
			return nil
		})
	}
	if used || taken(err) {
		refuse(c, 409, "There is already a channel with that name.")
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	s.changed(ch.WorkspaceID)
	c.JSON(201, ch)
}

func (s *Server) openDM(c *gin.Context) {
	var in struct {
		BotID  *uuid.UUID `json:"bot_id"`
		UserID *uuid.UUID `json:"user_id"`
	}
	if !read(c, &in) {
		return
	}
	w, my := member(c).WorkspaceID, me(c).ID
	var key string
	users := []uuid.UUID{my}
	switch {
	case in.BotID != nil && in.UserID == nil:
		b, err := s.Q.GetBot(c, *in.BotID)
		if err != nil || b.WorkspaceID != w {
			fail(c, chat.ErrNotFound)
			return
		}
		key = "bot:" + b.ID.String() + ":" + my.String()
	case in.UserID != nil && in.BotID == nil && *in.UserID != my:
		if other, err := s.Q.GetMember(c, db.GetMemberParams{WorkspaceID: w, UserID: *in.UserID}); err != nil {
			fail(c, err)
			return
		} else if other.Role == tools.Guest {
			refuse(c, 400, "Guests have no private chats. Make a private channel with them instead.")
			return
		}
		users = append(users, *in.UserID)
		a, b := my.String(), in.UserID.String()
		if a > b {
			a, b = b, a
		}
		key = "people:" + a + ":" + b
	default:
		refuse(c, 400, "Pick one teammate to message.")
		return
	}
	var ch db.Channel
	err := pgx.BeginFunc(c, s.Chat.Pool, func(tx pgx.Tx) error {
		q := s.Q.WithTx(tx)
		var err error
		if ch, err = q.EnsureDM(c, db.EnsureDMParams{WorkspaceID: w, DmKey: key, CreatedBy: &my}); err != nil {
			return err
		}
		for _, u := range users {
			if err := q.AddChannelUser(c, db.AddChannelUserParams{ChannelID: ch.ID, UserID: u}); err != nil {
				return err
			}
		}
		if in.BotID != nil {
			return q.AddChannelBot(c, db.AddChannelBotParams{ChannelID: ch.ID, BotID: *in.BotID})
		}
		return nil
	})
	if err != nil {
		fail(c, err)
		return
	}
	s.Hub.Publish(w, users, hub.Event{Type: "workspace", Data: gin.H{}})
	c.JSON(200, ch)
}
