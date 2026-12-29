package api

import (
	"errors"
	"slices"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/crewhatch/crewhatch/internal/chat"
	"github.com/crewhatch/crewhatch/internal/db"
	"github.com/crewhatch/crewhatch/internal/tools"
)

func notGuest(c *gin.Context) {
	if member(c).Role == tools.Guest {
		refuse(c, 403, "Guests can only take part in the channels they were added to.")
	}
}

// channelMember is the person's place on the channel's team.
func (s *Server) channelMember(c *gin.Context) (*db.Member, bool) {
	m, err := s.Q.GetMember(c, db.GetMemberParams{WorkspaceID: channel(c).WorkspaceID, UserID: me(c).ID})
	if err != nil {
		fail(c, err)
		return nil, false
	}
	return &m, true
}

// mayAdd checks that these people can be put in a channel. Guests see it from
// then on, with its history, so letting one in is an admin's choice.
func (s *Server) mayAdd(c *gin.Context, m *db.Member, private bool, users []uuid.UUID) bool {
	if len(users) > 200 {
		refuse(c, 400, "Add up to 200 people at once.")
		return false
	}
	for _, u := range users {
		p, err := s.Q.GetMember(c, db.GetMemberParams{WorkspaceID: m.WorkspaceID, UserID: u})
		if errors.Is(err, pgx.ErrNoRows) {
			refuse(c, 400, "One of those people isn't on this team.")
			return false
		}
		if err != nil {
			fail(c, err)
			return false
		}
		if p.Role == tools.Guest && !tools.IsAdmin(m.Role) {
			refuse(c, 403, "Only an owner or admin can add a guest.")
			return false
		}
		if p.Role != tools.Guest && !private {
			refuse(c, 400, "Everyone on the team is already in this channel. Only guests need adding.")
			return false
		}
	}
	return true
}

func (s *Server) addPeople(c *gin.Context) {
	var in struct {
		UserIDs []uuid.UUID `json:"user_ids"`
	}
	if !read(c, &in) {
		return
	}
	ch := channel(c)
	m, ok := s.channelMember(c)
	if !ok {
		return
	}
	switch {
	case m.Role == tools.Guest:
		refuse(c, 403, "Guests can't add people.")
		return
	case ch.Kind != "channel":
		refuse(c, 400, "You can't add people to a private chat. Make a private channel instead.")
		return
	case len(in.UserIDs) == 0:
		refuse(c, 400, "Pick at least one person.")
		return
	}
	if !s.mayAdd(c, m, ch.Private, in.UserIDs) {
		return
	}
	err := pgx.BeginFunc(c, s.Chat.Pool, func(tx pgx.Tx) error {
		for _, u := range in.UserIDs {
			if err := s.Q.WithTx(tx).AddChannelUser(c, db.AddChannelUserParams{ChannelID: ch.ID, UserID: u}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		fail(c, err)
		return
	}
	s.changed(ch.WorkspaceID)
	c.Status(204)
}

var errLastOne = errors.New("nobody would be left")

func (s *Server) removePerson(c *gin.Context) {
	user, ok := param(c, "user")
	if !ok {
		return
	}
	ch := channel(c)
	m, ok := s.channelMember(c)
	if !ok {
		return
	}
	if ch.Kind != "channel" {
		refuse(c, 400, "People can't be removed from a private chat.")
		return
	}
	made := ch.Private && ch.CreatedBy != nil && *ch.CreatedBy == m.UserID && m.Role != tools.Guest
	if user != m.UserID && !made && !tools.IsAdmin(m.Role) {
		refuse(c, 403, "Only an admin, or the person who made this private channel, can remove someone.")
		return
	}
	err := pgx.BeginFunc(c, s.Chat.Pool, func(tx pgx.Tx) error {
		q := s.Q.WithTx(tx)
		if _, err := q.LockChannel(c, ch.ID); err != nil { // two people may leave at once
			return err
		}
		n, err := q.RemoveChannelUser(c, db.RemoveChannelUserParams{ChannelID: ch.ID, UserID: user})
		if err != nil {
			return err
		}
		if n == 0 {
			return chat.ErrNotFound
		}
		left, err := q.CountHosts(c, ch.ID)
		if err == nil && left == 0 {
			err = errLastOne
		}
		return err
	})
	if errors.Is(err, errLastOne) {
		refuse(c, 409, "This is the last team member here, and nobody could open the channel any more. Add someone else first.")
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	s.changed(ch.WorkspaceID)
	c.Status(204)
}

// nameInUse looks only at channels this person can see, so the answer never
// gives a private one away.
func (s *Server) nameInUse(c *gin.Context, workspace uuid.UUID, name string) (bool, error) {
	list, err := s.Q.ListVisibleChannels(c, db.ListVisibleChannelsParams{WorkspaceID: workspace, UserID: me(c).ID})
	return slices.ContainsFunc(list, func(ch db.ListVisibleChannelsRow) bool { return ch.Kind == "channel" && ch.Name == name }), err
}
