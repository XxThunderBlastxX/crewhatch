package api

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/crewhatch/crewhatch/internal/db"
	"github.com/crewhatch/crewhatch/internal/providers"
)

// providerView never holds the key, only whether there is one.
func providerView(p *db.Provider) gin.H {
	return gin.H{"id": p.ID, "kind": p.Kind, "format": p.Format, "url": p.Url, "has_key": len(p.Secret) > 0}
}

func (s *Server) listProviders(c *gin.Context) {
	w := member(c).WorkspaceID
	list, err := s.Providers.List(c, w)
	if err != nil {
		fail(c, err)
		return
	}
	id, name, err := s.Providers.Chosen(c, w)
	if err != nil {
		fail(c, err)
		return
	}
	out := make([]gin.H, len(list))
	for i := range list {
		out[i] = providerView(&list[i])
	}
	c.JSON(200, gin.H{"providers": out, "provider_id": id, "model": name, "can_keep_keys": s.Providers.CanKeepKeys()})
}

func (s *Server) busyConnecting(c *gin.Context) bool {
	if s.perConnect.Allow(me(c).ID.String()) {
		return false
	}
	refuse(c, 429, "Too many tries. Wait ten minutes and try again.")
	return true
}

func (s *Server) connectProvider(c *gin.Context) {
	var in providers.Entry
	if !read(c, &in) || s.busyConnecting(c) {
		return
	}
	p, models, err := s.Providers.Connect(c, member(c).WorkspaceID, me(c).ID, in)
	if err != nil {
		fail(c, err)
		return
	}
	s.changed(member(c).WorkspaceID)
	c.JSON(201, gin.H{"provider": providerView(p), "models": models})
}

func (s *Server) providerModels(c *gin.Context) {
	id, ok := param(c, "provider")
	if !ok || s.busyConnecting(c) {
		return
	}
	models, err := s.Providers.Models(c, member(c).WorkspaceID, id)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"models": models})
}

func (s *Server) chooseModel(c *gin.Context) {
	var in struct {
		ProviderID uuid.UUID `json:"provider_id"`
		Model      string    `json:"model"`
	}
	if !read(c, &in) || s.busyConnecting(c) {
		return
	}
	if err := s.Providers.Choose(c, member(c).WorkspaceID, in.ProviderID, in.Model); err != nil {
		fail(c, err)
		return
	}
	s.changed(member(c).WorkspaceID)
	c.Status(204)
}

func (s *Server) removeProvider(c *gin.Context) {
	id, ok := param(c, "provider")
	if !ok {
		return
	}
	if err := s.Providers.Remove(c, member(c).WorkspaceID, id); err != nil {
		fail(c, err)
		return
	}
	s.changed(member(c).WorkspaceID)
	c.Status(204)
}
