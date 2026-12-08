// Package api provides WebSocket support for real-time communication.
package api

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/websocket"
)

// Event represents a WebSocket event.
//
// Topic is the event's primary topic (for example "agent:assistant",
// "job:<id>", "workflow:<run>", "channel:orders"). A client that subscribed
// to at least one topic receives only events matching its subscriptions;
// see topicMatches.
type Event struct {
	Type      string    `json:"type"`
	Topic     string    `json:"topic,omitempty"`
	AgentID   string    `json:"agent_id,omitempty"`
	Data      any       `json:"data,omitempty"`
	Timestamp time.Time `json:"timestamp"`

	// topics lists every topic the event is published on (Topic first).
	topics []string
}

// withTopics sets the event's topics; the first is its primary Topic.
func (e Event) withTopics(topics ...string) Event {
	e.topics = topics
	if len(topics) > 0 {
		e.Topic = topics[0]
	}
	return e
}

// WebSocketHub manages WebSocket connections.
type WebSocketHub struct {
	clients    map[*WebSocketClient]bool
	broadcast  chan Event
	register   chan *WebSocketClient
	unregister chan *WebSocketClient
	quit       chan struct{}
	closeOnce  sync.Once
	mu         sync.RWMutex
}

// WebSocketClient represents a connected client.
type WebSocketClient struct {
	hub           *WebSocketHub
	conn          *websocket.Conn
	send          chan Event
	subscriptions map[string]bool // topic -> subscribed
	closed        bool            // send was closed (guarded by hub.mu)
	mu            sync.RWMutex
}

// NewWebSocketHub creates a new WebSocket hub.
func NewWebSocketHub() *WebSocketHub {
	return &WebSocketHub{
		clients:    make(map[*WebSocketClient]bool),
		broadcast:  make(chan Event, 256),
		register:   make(chan *WebSocketClient),
		unregister: make(chan *WebSocketClient),
		quit:       make(chan struct{}),
	}
}

// Run starts the hub's event loop. It returns after Close.
func (h *WebSocketHub) Run() {
	for {
		select {
		case <-h.quit:
			h.mu.Lock()
			for client := range h.clients {
				delete(h.clients, client)
				client.closed = true
				close(client.send)
			}
			h.mu.Unlock()
			return

		case client := <-h.register:
			h.mu.Lock()
			h.clients[client] = true
			h.mu.Unlock()

		case client := <-h.unregister:
			h.mu.Lock()
			if _, ok := h.clients[client]; ok {
				delete(h.clients, client)
				client.closed = true
				close(client.send)
			}
			h.mu.Unlock()

		case event := <-h.broadcast:
			h.deliver(event)
		}
	}
}

// Close stops the hub and disconnects every client.
func (h *WebSocketHub) Close() {
	h.closeOnce.Do(func() { close(h.quit) })
}

// deliver sends event to every client whose subscriptions match it.
func (h *WebSocketHub) deliver(event Event) {
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for client := range h.clients {
		if !client.wants(event) {
			continue
		}
		select {
		case client.send <- event:
		default:
			// Client buffer full, skip
		}
	}
}

// Broadcast publishes an event to every client subscribed to one of its
// topics (and to clients without subscriptions).
func (h *WebSocketHub) Broadcast(event Event) {
	select {
	case h.broadcast <- event:
	default:
		log.Println("broadcast channel full, dropping event")
	}
}

// BroadcastToAgent publishes an agent event on "agent:<id>" (and "agents").
func (h *WebSocketHub) BroadcastToAgent(agentID string, event Event) {
	event.AgentID = agentID
	h.Broadcast(event.withTopics("agent:"+agentID, "agents"))
}

// topicMatches reports whether subscription sub matches topic: "*" matches
// everything, "prefix:*" matches topics starting with "prefix:", anything
// else must be equal.
func topicMatches(sub, topic string) bool {
	if sub == "*" || sub == topic {
		return true
	}
	if prefix, ok := strings.CutSuffix(sub, "*"); ok && strings.HasSuffix(prefix, ":") {
		return strings.HasPrefix(topic, prefix)
	}
	return false
}

// wants reports whether the client should receive event. Clients that have
// not subscribed to anything receive every event; once a client subscribes,
// only events on a matching topic are delivered.
func (c *WebSocketClient) wants(event Event) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.subscriptions) == 0 {
		return true
	}
	for sub := range c.subscriptions {
		for _, t := range event.topics {
			if topicMatches(sub, t) {
				return true
			}
		}
	}
	return false
}

// reply sends a direct response to this client without blocking.
func (c *WebSocketClient) reply(event Event) {
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}
	c.hub.mu.RLock()
	defer c.hub.mu.RUnlock()
	if c.closed {
		return
	}
	select {
	case c.send <- event:
	default:
	}
}

// channelEvent builds a channel.message event, published on
// "channel:<name>", "channel:<name>:<topic>" and "channels".
func channelEvent(p ChannelPayload) Event {
	topics := []string{"channel:" + p.Channel}
	if p.Topic != "" {
		topics = append(topics, "channel:"+p.Channel+":"+p.Topic)
	}
	topics = append(topics, "channels")
	return Event{
		Type: "channel.message",
		Data: map[string]any{
			"channel": p.Channel,
			"topic":   p.Topic,
			"data":    p.Data,
		},
	}.withTopics(topics...)
}

// recordTopicsEvent wraps an EventRecord for the hub: workflow.* events are
// published on "workflow:<run id>" and "workflows", everything else on
// "job:<job id>" and "jobs".
func recordTopicsEvent(ev EventRecord) Event {
	out := Event{Type: ev.Type, Data: ev, Timestamp: ev.Timestamp}
	if strings.HasPrefix(ev.Type, "workflow.") {
		return out.withTopics("workflow:"+ev.JobID, "workflows")
	}
	return out.withTopics("job:"+ev.JobID, "jobs")
}

// handleWebSocket handles WebSocket connections.
//
// Clients without an Origin header (Node, CLIs) are accepted. When Origin is
// present it must be allowed by settings.allowed_origins, or the handshake
// fails with 403. Authentication is handled by authMiddleware (the token
// query parameter is accepted on /ws).
func (s *Server) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	s.startHub()
	srv := websocket.Server{
		Handshake: func(cfg *websocket.Config, req *http.Request) error {
			origin := req.Header.Get("Origin")
			if origin == "" {
				return nil
			}
			if !s.originAllowed(origin) {
				return fmt.Errorf("origin %q not allowed", origin)
			}
			u, err := websocket.Origin(cfg, req)
			if err == nil {
				cfg.Origin = u
			}
			return nil
		},
		Handler: func(conn *websocket.Conn) {
			client := &WebSocketClient{
				hub:           s.hub,
				conn:          conn,
				send:          make(chan Event, 256),
				subscriptions: make(map[string]bool),
			}

			select {
			case s.hub.register <- client:
			case <-s.hub.quit:
				conn.Close()
				return
			}

			// Send welcome message
			client.reply(Event{
				Type: "connected",
				Data: map[string]string{"message": "Connected to GoFlow"},
			})

			go client.writePump()
			client.readPump(s)
		},
	}
	srv.ServeHTTP(w, r)
}

// writePump sends events to the client.
func (c *WebSocketClient) writePump() {
	defer c.conn.Close()

	for event := range c.send {
		data, err := json.Marshal(event)
		if err != nil {
			continue
		}

		if _, err := c.conn.Write(data); err != nil {
			return
		}
	}
}

// SubscribePayload is the payload for subscribe/unsubscribe.
type SubscribePayload struct {
	Topics []string `json:"topics"`
}

// ChannelPayload is the payload for channel messages.
type ChannelPayload struct {
	Channel string `json:"channel"`
	Topic   string `json:"topic"`
	Data    any    `json:"data"`
}

// ClientMessage is a message from the client.
type ClientMessage struct {
	Type    string          `json:"type"`
	Topic   string          `json:"topic,omitempty"`
	Payload json.RawMessage `json:"payload"`
}

// topics returns the topics of a subscribe/unsubscribe message: the
// payload's topics plus the top-level topic.
func (m ClientMessage) topics() []string {
	var payload SubscribePayload
	if len(m.Payload) > 0 {
		_ = json.Unmarshal(m.Payload, &payload)
	}
	out := make([]string, 0, len(payload.Topics)+1)
	for _, t := range payload.Topics {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	if t := strings.TrimSpace(m.Topic); t != "" {
		out = append(out, t)
	}
	return out
}

// readPump reads messages from the client.
func (c *WebSocketClient) readPump(s *Server) {
	defer func() {
		select {
		case c.hub.unregister <- c:
		case <-c.hub.quit:
		}
		c.conn.Close()
	}()

	for {
		var msg ClientMessage
		if err := websocket.JSON.Receive(c.conn, &msg); err != nil {
			return
		}

		switch msg.Type {
		case "subscribe":
			topics := msg.topics()
			if len(topics) == 0 {
				continue
			}
			c.mu.Lock()
			for _, topic := range topics {
				c.subscriptions[topic] = true
			}
			c.mu.Unlock()
			c.reply(Event{Type: "subscribed", Data: map[string]any{"topics": topics}})

		case "unsubscribe":
			topics := msg.topics()
			if len(topics) == 0 {
				continue
			}
			c.mu.Lock()
			for _, topic := range topics {
				delete(c.subscriptions, topic)
			}
			c.mu.Unlock()
			c.reply(Event{Type: "unsubscribed", Data: map[string]any{"topics": topics}})

		case "publish":
			var payload ChannelPayload
			if err := json.Unmarshal(msg.Payload, &payload); err != nil || payload.Channel == "" {
				c.reply(Event{Type: "error", Data: map[string]string{"error": "publish requires payload.channel"}})
				continue
			}
			s.hub.Broadcast(channelEvent(payload))

		case "ping":
			c.reply(Event{Type: "pong"})
		}
	}
}

// ConnectionCount returns the number of connected clients.
func (h *WebSocketHub) ConnectionCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}
