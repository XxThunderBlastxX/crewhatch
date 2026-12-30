// Package hub sends live events to the browsers that may see them.
package hub

import (
	"encoding/json"
	"log/slog"
	"sync"

	"github.com/google/uuid"
)

type Event struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

// Client is one open browser tab.
type Client struct {
	Workspace uuid.UUID
	User      uuid.UUID
	Send      chan []byte
	Gone      chan struct{} // closed when the server drops the client
	once      sync.Once
}

func (c *Client) drop() { c.once.Do(func() { close(c.Gone) }) }

type Hub struct {
	mu      sync.RWMutex
	clients map[uuid.UUID]map[*Client]bool // by workspace
}

func New() *Hub { return &Hub{clients: map[uuid.UUID]map[*Client]bool{}} }

func (h *Hub) Join(workspace, user uuid.UUID) *Client {
	c := &Client{Workspace: workspace, User: user, Send: make(chan []byte, 256), Gone: make(chan struct{})}
	h.mu.Lock()
	first := !h.onlineLocked(workspace, user)
	if h.clients[workspace] == nil {
		h.clients[workspace] = map[*Client]bool{}
	}
	h.clients[workspace][c] = true
	h.mu.Unlock()
	if first {
		h.Publish(workspace, nil, Event{"presence", map[string]any{"user_id": user, "online": true}})
	}
	return c
}

func (h *Hub) Leave(c *Client) {
	c.drop()
	h.mu.Lock()
	delete(h.clients[c.Workspace], c)
	if len(h.clients[c.Workspace]) == 0 {
		delete(h.clients, c.Workspace)
	}
	last := !h.onlineLocked(c.Workspace, c.User)
	h.mu.Unlock()
	if last {
		h.Publish(c.Workspace, nil, Event{"presence", map[string]any{"user_id": c.User, "online": false}})
	}
}

func (h *Hub) onlineLocked(workspace, user uuid.UUID) bool {
	for c := range h.clients[workspace] {
		if c.User == user {
			return true
		}
	}
	return false
}

// Online returns who has the workspace open.
func (h *Hub) Online(workspace uuid.UUID) map[uuid.UUID]bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := map[uuid.UUID]bool{}
	for c := range h.clients[workspace] {
		out[c.User] = true
	}
	return out
}

// Kick closes every tab a person has open in a workspace.
func (h *Hub) Kick(workspace, user uuid.UUID) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.clients[workspace] {
		if c.User == user {
			c.drop()
		}
	}
}

// KickEverywhere closes every tab a person has open in any workspace.
func (h *Hub) KickEverywhere(user uuid.UUID) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, clients := range h.clients {
		for c := range clients {
			if c.User == user {
				c.drop()
			}
		}
	}
}

// Publish sends an event to a workspace, or only to the listed people when
// users isn't nil. A tab that can't keep up is dropped. It reconnects and asks
// for what it missed, so nothing is lost and nobody else waits for it.
func (h *Hub) Publish(workspace uuid.UUID, users []uuid.UUID, e Event) {
	data, err := json.Marshal(e)
	if err != nil {
		slog.Error("event not sent", "type", e.Type, "error", err)
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.clients[workspace] {
		if users != nil && !contains(users, c.User) {
			continue
		}
		select {
		case c.Send <- data:
		default:
			c.drop()
		}
	}
}

func contains(list []uuid.UUID, id uuid.UUID) bool {
	for _, v := range list {
		if v == id {
			return true
		}
	}
	return false
}
