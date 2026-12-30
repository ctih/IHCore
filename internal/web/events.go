package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"time"
)

// eventHub fans server-sent events out to all connected SSE clients. Each client
// has a buffered channel; a client too slow to keep up simply drops events (the
// UI reconciles on its periodic poll), so a stuck client never blocks the engine
// goroutine that publishes.
type eventHub struct {
	subscribe   chan chan []byte
	unsubscribe chan chan []byte
	broadcastCh chan []byte
}

func newEventHub() *eventHub {
	h := &eventHub{
		subscribe:   make(chan chan []byte),
		unsubscribe: make(chan chan []byte),
		broadcastCh: make(chan []byte, 64),
	}
	go h.run()
	return h
}

// run owns the subscriber set on a single goroutine, so no mutex is needed and
// a closed channel can never be sent to.
func (h *eventHub) run() {
	subs := map[chan []byte]struct{}{}
	for {
		select {
		case ch := <-h.subscribe:
			subs[ch] = struct{}{}
		case ch := <-h.unsubscribe:
			if _, ok := subs[ch]; ok {
				delete(subs, ch)
				close(ch)
			}
		case b := <-h.broadcastCh:
			for ch := range subs {
				select {
				case ch <- b:
				default: // slow client; drop this event for it
				}
			}
		}
	}
}

func (h *eventHub) broadcast(b []byte) {
	select {
	case h.broadcastCh <- b:
	default: // hub backlogged; drop
	}
}

// Publish sends a named event with a JSON payload to all connected SSE clients.
// Safe to call from any goroutine (including the engine loop); a no-op when no
// server or hub exists.
func (s *Server) Publish(event string, payload any) {
	if s == nil || s.hub == nil {
		return
	}
	data := []byte("{}")
	if payload != nil {
		if b, err := json.Marshal(payload); err == nil {
			data = b
		}
	}
	var buf bytes.Buffer
	buf.WriteString("event: ")
	buf.WriteString(event)
	buf.WriteString("\ndata: ")
	buf.Write(data)
	buf.WriteString("\n\n")
	s.hub.broadcast(buf.Bytes())
}

// startEvents begins a stream of server-sent events, nil if that is not possible.
func startEvents(w http.ResponseWriter) http.Flusher {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return nil
	}
	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream")
	hdr.Set("Cache-Control", "no-cache")
	hdr.Set("Connection", "keep-alive")
	hdr.Set("X-Accel-Buffering", "no") // don't let any proxy buffer the stream
	w.WriteHeader(http.StatusOK)
	return fl
}

// handleEvents streams server-sent events (text/event-stream) to the browser so
// button presses and output state changes reach the UI instantly, without
// polling. The connection stays open until the client disconnects.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	fl := startEvents(w)
	if fl == nil {
		return
	}

	sub := make(chan []byte, 32)
	s.hub.subscribe <- sub
	defer func() { s.hub.unsubscribe <- sub }()

	// Open the stream and set the client's auto-reconnect delay.
	_, _ = w.Write([]byte("retry: 3000\n: connected\n\n"))
	fl.Flush()

	ctx := r.Context()
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case b, open := <-sub:
			if !open {
				return
			}
			if _, err := w.Write(b); err != nil {
				return
			}
			fl.Flush()
		case <-ping.C:
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return
			}
			fl.Flush()
		}
	}
}
