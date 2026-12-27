package ws

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
)

type Event struct {
	Type      string    `json:"type"`
	Payload   any       `json:"payload"`
	Timestamp time.Time `json:"timestamp"`
}

type Client struct {
	UserID uuid.UUID
	Role   string
	conn   *websocket.Conn
	send   chan []byte
	closed bool
	mu     sync.Mutex
}

func (c *Client) close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	close(c.send)
	c.mu.Unlock()
	_ = c.conn.Close(websocket.StatusNormalClosure, "session closed")
}

// Hub manages authenticated, role-scoped WebSocket connections and supports immediate revocation.
type Hub struct {
	mu      sync.RWMutex
	clients map[*Client]struct{}
	byUser  map[uuid.UUID]map[*Client]struct{}
}

func NewHub() *Hub {
	return &Hub{
		clients: make(map[*Client]struct{}),
		byUser:  make(map[uuid.UUID]map[*Client]struct{}),
	}
}

func (h *Hub) Register(ctx context.Context, userID uuid.UUID, role string, conn *websocket.Conn) {
	c := &Client{
		UserID: userID,
		Role:   role,
		conn:   conn,
		send:   make(chan []byte, 32),
	}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	if h.byUser[userID] == nil {
		h.byUser[userID] = make(map[*Client]struct{})
	}
	h.byUser[userID][c] = struct{}{}
	h.mu.Unlock()

	defer h.unregister(c)

	// Send initial connection ack
	h.sendToClient(c, Event{
		Type:      "connected",
		Payload:   map[string]any{"role": role},
		Timestamp: time.Now().UTC(),
	})

	go h.writePump(ctx, c)
	for {
		if _, _, err := conn.Read(ctx); err != nil {
			return
		}
	}
}

func (h *Hub) unregister(c *Client) {
	h.mu.Lock()
	delete(h.clients, c)
	if set, ok := h.byUser[c.UserID]; ok {
		delete(set, c)
		if len(set) == 0 {
			delete(h.byUser, c.UserID)
		}
	}
	h.mu.Unlock()
	c.close()
}

func (h *Hub) writePump(ctx context.Context, c *Client) {
	for {
		select {
		case <-ctx.Done():
			c.close()
			return
		case msg, ok := <-c.send:
			if !ok {
				return
			}
			wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := c.conn.Write(wctx, websocket.MessageText, msg)
			cancel()
			if err != nil {
				c.close()
				return
			}
		}
	}
}

func (h *Hub) sendToClient(c *Client, evt Event) {
	b, err := json.Marshal(evt)
	if err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	select {
	case c.send <- b:
	default:
		slog.Warn("ws client send buffer full; dropping event", "user_id", c.UserID, "type", evt.Type)
	}
}

// BroadcastToRoles sends an event only to authenticated clients with one of the allowed roles.
func (h *Hub) BroadcastToRoles(evt Event, roles ...string) {
	if evt.Timestamp.IsZero() {
		evt.Timestamp = time.Now().UTC()
	}
	roleSet := make(map[string]struct{}, len(roles))
	for _, r := range roles {
		roleSet[r] = struct{}{}
	}
	h.mu.RLock()
	targets := make([]*Client, 0, len(h.clients))
	for c := range h.clients {
		if len(roleSet) == 0 {
			targets = append(targets, c)
			continue
		}
		if _, ok := roleSet[c.Role]; ok {
			targets = append(targets, c)
		}
	}
	h.mu.RUnlock()
	for _, c := range targets {
		h.sendToClient(c, evt)
	}
}

// SendToUser sends an event only to connections belonging to userID.
func (h *Hub) SendToUser(userID uuid.UUID, evt Event) {
	if evt.Timestamp.IsZero() {
		evt.Timestamp = time.Now().UTC()
	}
	h.mu.RLock()
	set := h.byUser[userID]
	targets := make([]*Client, 0, len(set))
	for c := range set {
		targets = append(targets, c)
	}
	h.mu.RUnlock()
	for _, c := range targets {
		h.sendToClient(c, evt)
	}
}

// DisconnectUser immediately closes all active WebSocket connections for a user (used on logout/disable).
func (h *Hub) DisconnectUser(userID uuid.UUID) {
	h.mu.RLock()
	set := h.byUser[userID]
	targets := make([]*Client, 0, len(set))
	for c := range set {
		targets = append(targets, c)
	}
	h.mu.RUnlock()
	for _, c := range targets {
		c.close()
	}
}

// ConnectedCount returns active socket count (for tests and metrics).
func (h *Hub) ConnectedCount(userID uuid.UUID) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.byUser[userID])
}
