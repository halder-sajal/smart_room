package api

import (
	"fmt"
	"net/http"
	"time"
)

const heartbeat = 15 * time.Second

// stream is GET /api/stream: Server-Sent Events for browsers (EventSource).
//
// Event types: hello (on connect), status (after every control pass and
// manual change; same body as GET /api/control/status), activity, changed
// (a resource was modified: refetch it), telemetry, board (online/offline).
// The connection is closed if the client falls behind; on reconnect the
// client should refetch what it shows.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	sub, err := s.m.Live().Subscribe()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	}
	defer sub.Close()
	rc := http.NewResponseController(w)
	rc.SetWriteDeadline(time.Time{}) // a stream outlives the server's write timeout
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no") // nginx: do not buffer
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "retry: 3000\nevent: hello\ndata: {\"interval_s\":30}\n\n")
	if rc.Flush() != nil {
		return
	}
	tick := time.NewTicker(heartbeat)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			fmt.Fprint(w, ": ping\n\n") // keeps proxies and idle timeouts away
		case ev, open := <-sub.C:
			if !open {
				return // fell behind: the browser reconnects and refetches
			}
			fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", ev.ID, ev.Type, ev.Data)
		}
		if rc.Flush() != nil {
			return
		}
	}
}
