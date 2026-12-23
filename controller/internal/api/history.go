package api

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"miniclimate/internal/store"
)

const (
	defaultLimit = 5000
	maxLimit     = 100000
)

// parseTime accepts Unix seconds (fractions allowed) or RFC 3339.
func parseTime(v string, def time.Time) (time.Time, error) {
	if v == "" {
		return def, nil
	}
	if f, err := strconv.ParseFloat(v, 64); err == nil {
		return time.UnixMilli(int64(f * 1000)), nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return time.Time{}, bad("Use Unix seconds or RFC 3339 for from/to")
	}
	return t, nil
}

// window reads ?from=&to=&limit= (default: the last 24 h, 5000 rows).
func window(r *http.Request) (from, to time.Time, limit int, err error) {
	q := r.URL.Query()
	// to is exclusive; the default includes rows written this millisecond.
	if to, err = parseTime(q.Get("to"), time.Now().Add(time.Millisecond)); err != nil {
		return
	}
	if from, err = parseTime(q.Get("from"), to.Add(-24*time.Hour)); err != nil {
		return
	}
	limit = defaultLimit
	if v := q.Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 || limit > maxLimit {
			return from, to, 0, bad("limit must be 1 to 100000")
		}
	}
	return
}

func (s *Server) series(pattern string, se store.Series, key func(r *http.Request) (any, error)) {
	s.handle(pattern, func(r *http.Request, _ body) (any, error) {
		var k any
		if key != nil {
			var err error
			if k, err = key(r); err != nil {
				return nil, err
			}
		}
		from, to, limit, err := window(r)
		if err != nil {
			return nil, err
		}
		rows, err := s.m.Store().History(se, k, from, to, limit)
		if err != nil {
			return nil, err
		}
		return map[string]any{"from_ms": from.UnixMilli(), "to_ms": to.UnixMilli(), "limit": limit,
			"truncated": len(rows) == limit, "rows": rows}, nil
	})
}

func intKey(r *http.Request) (any, error)   { return id(r) }
func boardKey(r *http.Request) (any, error) { return board(r) }

func (s *Server) historyRoutes() {
	s.series("GET /api/rooms/{id}/history", store.SeriesRoomSamples, intKey)
	s.series("GET /api/devices/{id}/history", store.SeriesDeviceSamples, intKey)
	s.series("GET /api/devices/{id}/transmissions", store.SeriesTransmissions, intKey)
	s.series("GET /api/transmissions", store.SeriesTransmissions, nil)
	s.series("GET /api/boards/{board}/telemetry", store.SeriesTelemetry, boardKey)
	s.series("GET /api/boards/{board}/status_history", store.SeriesBoardStatus, boardKey)
	s.series("GET /api/history/events", store.SeriesEvents, nil)
	s.handle("GET /api/history/stats", func(*http.Request, body) (any, error) { return s.m.Store().Stats() })

	// A consistent copy of the whole database, for training and inspection
	// (open it with sqlite3, pandas, DuckDB, ...).
	s.raw("GET /api/export.db", func(w http.ResponseWriter, r *http.Request) {
		db := s.m.Store()
		db.Flush()
		// Snapshot next to the database (the image may have no /tmp), and
		// lift the server's write timeout: a large history takes a while.
		http.NewResponseController(w).SetWriteDeadline(time.Time{})
		dir, err := os.MkdirTemp(s.m.Dir(), ".export-")
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			return
		}
		defer os.RemoveAll(dir)
		path := filepath.Join(dir, "miniclimate.db")
		if err := db.Snapshot(path); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			return
		}
		f, err := os.Open(path)
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			return
		}
		defer f.Close()
		st, _ := f.Stat()
		name := "miniclimate-" + time.Now().UTC().Format("20060102-150405") + ".db"
		w.Header().Set("Content-Type", "application/vnd.sqlite3")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
		io.Copy(w, f)
	})
}
