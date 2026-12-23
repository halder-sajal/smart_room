// Package api is the JSON HTTP API under /api/ that the frontend talks to.
// Errors are {"error": "..."}: 400 for a rejected request, 503 when a board
// or storage failed, 404 for an unknown route.
package api

import (
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"miniclimate/internal/bridge"
	"miniclimate/internal/home"
	"miniclimate/internal/model"
)

const maxBody = 4096

var boardID = regexp.MustCompile(`^[0-9a-f]{12}$`)

//go:embed openapi.yaml
var OpenAPI []byte

type Server struct {
	m           *model.Model
	patterns    []string // every registered pattern, checked against openapi.yaml
	corsOrigins map[string]bool
	mux         *http.ServeMux
}

// New builds the handler. corsOrigins lists browser origins allowed to call
// the API directly (e.g. http://localhost:3000 for a Next.js dev server).
func New(m *model.Model, corsOrigins []string) *Server {
	s := &Server{m: m, corsOrigins: map[string]bool{}, mux: http.NewServeMux()}
	for _, o := range corsOrigins {
		if o = strings.TrimSpace(o); o != "" {
			s.corsOrigins[o] = true
		}
	}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if origin := r.Header.Get("Origin"); origin != "" && (s.corsOrigins[origin] || s.corsOrigins["*"]) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Vary", "Origin")
		h.Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "Content-Type")
		h.Set("Access-Control-Max-Age", "600")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

type badRequest struct{ msg string }

func (e badRequest) Error() string { return e.msg }

func bad(msg string) error { return badRequest{msg} }

type body map[string]json.RawMessage

func (b body) flag(k string) (bool, error) {
	var v bool
	if raw, ok := b[k]; !ok || json.Unmarshal(raw, &v) != nil {
		return false, bad("Expected boolean")
	}
	return v, nil
}

func (b body) str(k string) string {
	raw, ok := b[k]
	if !ok {
		return ""
	}
	var v any
	json.Unmarshal(raw, &v)
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	default:
		return string(raw)
	}
}

// board is an optional board id: missing, null or "" mean none.
func (b body) board(k string) (*string, error) {
	v := b.str(k)
	if v == "" {
		return nil, nil
	}
	if !boardID.MatchString(v) {
		return nil, bad("Add the board first")
	}
	return &v, nil
}

func (b body) number(k string) (float64, error) {
	var v float64
	if raw, ok := b[k]; !ok || json.Unmarshal(raw, &v) != nil {
		return 0, bad("Expected a number")
	}
	return v, nil
}

func readBody(r *http.Request) (body, error) {
	if r.ContentLength > maxBody {
		return nil, bad("Invalid request")
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil || len(raw) > maxBody {
		return nil, bad("Invalid request")
	}
	b := body{}
	if len(raw) == 0 {
		return b, nil
	}
	if r.Method == http.MethodPost {
		if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
			return nil, bad("Expected JSON")
		}
	}
	if err := json.Unmarshal(raw, &b); err != nil || b == nil {
		return nil, bad("Expected a JSON object")
	}
	return b, nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

type handler func(r *http.Request, b body) (any, error)

// raw registers a handler that writes its own response.
func (s *Server) raw(pattern string, h http.HandlerFunc) {
	s.patterns = append(s.patterns, pattern)
	s.mux.HandleFunc(pattern, h)
}

// Routes lists the registered "METHOD /path" patterns.
func (s *Server) Routes() []string { return append([]string(nil), s.patterns...) }

func (s *Server) handle(pattern string, h handler) {
	s.raw(pattern, func(w http.ResponseWriter, r *http.Request) {
		b, err := readBody(r)
		var result any
		if err == nil {
			result, err = h(r, b)
		}
		if err == nil {
			writeJSON(w, http.StatusOK, result)
			return
		}
		if r.Context().Err() != nil {
			return // the client went away
		}
		var ue *model.UserError
		var br badRequest
		var be *bridge.BoardError
		switch {
		case errors.As(err, &ue), errors.As(err, &br):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		case errors.As(err, &be), errors.Is(err, bridge.ErrTimeout), errors.Is(err, bridge.ErrNotConnected):
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		default:
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Board or storage error: " + err.Error()})
		}
	})
}

func id(r *http.Request) (int, error) {
	n, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		return 0, bad("Invalid id")
	}
	return n, nil
}

func board(r *http.Request) (string, error) {
	v := r.PathValue("board")
	if !boardID.MatchString(v) {
		return "", bad("Unknown board")
	}
	return v, nil
}

var ok = map[string]bool{"ok": true}

func (s *Server) routes() {
	m := s.m
	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Unknown resource"})
	})
	s.handle("GET /api/health", func(*http.Request, body) (any, error) { return ok, nil })
	s.handle("GET /api/config", func(*http.Request, body) (any, error) {
		st := m.Settings() // never includes the MQTT password
		return map[string]any{
			"source":     st.Source,
			"interval_s": int(model.Interval.Seconds()),
			"history":    map[string]int{"days": st.HistoryDays},
			"boards": map[string]float64{"sensor_stale_s": st.SensorStale.Seconds(),
				"send_timeout_s": st.SendTimeout.Seconds(), "learn_timeout_s": st.LearnTimeout.Seconds()},
			"control": st.Params,
		}, nil
	})
	s.historyRoutes()
	s.raw("GET /api/stream", s.stream)
	s.raw("GET /api/openapi.yaml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		w.Write(OpenAPI)
	})

	// control
	s.handle("GET /api/control/enabled", func(*http.Request, body) (any, error) {
		return map[string]bool{"enabled": m.ControlEnabled()}, nil
	})
	s.handle("POST /api/control/enabled", func(_ *http.Request, b body) (any, error) {
		on, err := b.flag("enabled")
		if err != nil {
			return nil, err
		}
		if err := m.SetControlEnabled(on); err != nil {
			return nil, err
		}
		return map[string]bool{"enabled": on}, nil
	})
	s.handle("POST /api/control/options", func(_ *http.Request, b body) (any, error) {
		if len(b) != 1 {
			return nil, bad("Choose one control option")
		}
		for k := range b {
			on, err := b.flag(k)
			if err != nil {
				return nil, err
			}
			if err := m.SetOption(k, on); err != nil {
				return nil, err
			}
			return map[string]bool{k: on}, nil
		}
		return nil, nil
	})
	s.handle("GET /api/control/status", func(*http.Request, body) (any, error) { return m.Status(), nil })
	s.handle("GET /api/events", func(*http.Request, body) (any, error) {
		return map[string]any{"events": m.Events()}, nil
	})
	s.handle("GET /api/sensor", func(r *http.Request, _ body) (any, error) {
		rid, err := strconv.Atoi(r.URL.Query().Get("room_id"))
		if err != nil {
			return nil, bad("Invalid id")
		}
		return m.Sensor(rid)
	})

	// boards
	s.handle("GET /api/boards", func(*http.Request, body) (any, error) { return m.Boards(), nil })
	s.handle("POST /api/boards/{board}/adopt", func(r *http.Request, b body) (any, error) {
		bid, err := board(r)
		if err != nil {
			return nil, err
		}
		return m.AdoptBoard(bid, b.str("name"))
	})
	s.handle("POST /api/boards/{board}/name", func(r *http.Request, b body) (any, error) {
		bid, err := board(r)
		if err != nil {
			return nil, err
		}
		return m.RenameBoard(bid, b.str("name"))
	})
	s.handle("POST /api/boards/{board}/identify", func(r *http.Request, _ body) (any, error) {
		bid, err := board(r)
		if err != nil {
			return nil, err
		}
		return ok, m.IdentifyBoard(r.Context(), bid)
	})
	s.handle("DELETE /api/boards/{board}", func(r *http.Request, _ body) (any, error) {
		bid, err := board(r)
		if err != nil {
			return nil, err
		}
		return ok, m.ForgetBoard(bid)
	})

	// rooms
	s.handle("GET /api/rooms", func(*http.Request, body) (any, error) { return m.Rooms(), nil })
	s.handle("POST /api/rooms", func(_ *http.Request, b body) (any, error) {
		sensor, err := b.board("sensor_board")
		if err != nil {
			return nil, err
		}
		return m.CreateRoom(b.str("name"), sensor)
	})
	s.handle("GET /api/rooms/{id}", func(r *http.Request, _ body) (any, error) {
		rid, err := id(r)
		if err != nil {
			return nil, err
		}
		return m.Room(rid)
	})
	s.handle("DELETE /api/rooms/{id}", func(r *http.Request, _ body) (any, error) {
		rid, err := id(r)
		if err != nil {
			return nil, err
		}
		return ok, m.DeleteRoom(rid)
	})
	roomOp := func(op string, f func(rid int, b body) (model.RoomView, error)) {
		s.handle("POST /api/rooms/{id}/"+op, func(r *http.Request, b body) (any, error) {
			rid, err := id(r)
			if err != nil {
				return nil, err
			}
			return f(rid, b)
		})
	}
	roomOp("enabled", func(rid int, b body) (model.RoomView, error) {
		on, err := b.flag("enabled")
		if err != nil {
			return model.RoomView{}, err
		}
		return m.SetRoomEnabled(rid, on)
	})
	roomOp("manual_locked", func(rid int, b body) (model.RoomView, error) {
		on, err := b.flag("locked")
		if err != nil {
			return model.RoomView{}, err
		}
		return m.SetManualLock(rid, on)
	})
	roomOp("target", func(rid int, b body) (model.RoomView, error) {
		d, err := b.number("delta")
		if err != nil {
			return model.RoomView{}, err
		}
		return m.AdjustTarget(rid, d)
	})
	roomOp("sensor", func(rid int, b body) (model.RoomView, error) {
		sensor, err := b.board("board")
		if err != nil {
			return model.RoomView{}, err
		}
		return m.SetRoomSensor(rid, sensor)
	})

	// devices
	s.handle("GET /api/devices", func(r *http.Request, _ body) (any, error) {
		q := r.URL.Query()
		if !q.Has("room_id") {
			return m.Devices(nil), nil
		}
		rid, err := strconv.Atoi(q.Get("room_id"))
		if err != nil {
			return nil, bad("Invalid id")
		}
		return m.Devices(&rid), nil
	})
	s.handle("POST /api/devices", func(_ *http.Request, b body) (any, error) {
		rid, err := b.number("room_id")
		if err != nil {
			return nil, err
		}
		irb, err := b.board("ir_board")
		if err != nil {
			return nil, err
		}
		return m.CreateDevice(int(rid), b.str("name"), b.str("type"), irb, b.str("thermal_effect"))
	})
	s.handle("GET /api/devices/{id}", func(r *http.Request, _ body) (any, error) {
		did, err := id(r)
		if err != nil {
			return nil, err
		}
		return m.Device(did)
	})
	s.handle("DELETE /api/devices/{id}", func(r *http.Request, _ body) (any, error) {
		did, err := id(r)
		if err != nil {
			return nil, err
		}
		return ok, m.DeleteDevice(did)
	})
	deviceOp := func(op string, f func(r *http.Request, did int, b body) (any, error)) {
		s.handle("POST /api/devices/{id}/"+op, func(r *http.Request, b body) (any, error) {
			did, err := id(r)
			if err != nil {
				return nil, err
			}
			return f(r, did, b)
		})
	}
	deviceOp("enabled", func(_ *http.Request, did int, b body) (any, error) {
		on, err := b.flag("enabled")
		if err != nil {
			return nil, err
		}
		return m.SetDeviceEnabled(did, on)
	})
	deviceOp("ir_board", func(_ *http.Request, did int, b body) (any, error) {
		irb, err := b.board("board")
		if err != nil {
			return nil, err
		}
		return m.SetIRBoard(did, irb)
	})
	deviceOp("thermal_effect", func(_ *http.Request, did int, b body) (any, error) {
		return m.SetThermalEffect(did, b.str("effect"))
	})
	deviceOp("reset_learning", func(_ *http.Request, did int, _ body) (any, error) {
		return m.ResetLearning(did)
	})
	deviceOp("state", func(_ *http.Request, did int, b body) (any, error) {
		on, err := b.flag("on")
		if err != nil {
			return nil, err
		}
		return ok, m.CorrectState(did, on)
	})
	deviceOp("fire", func(_ *http.Request, did int, b body) (any, error) {
		return ok, m.Fire(did, b.str("label"))
	})
	// Blocks until the remote button is pressed (up to 15 s). Closing the
	// request cancels it and the capture is discarded.
	deviceOp("learn", func(r *http.Request, did int, b body) (any, error) {
		_, err := m.Learn(r.Context(), did, b.str("label"))
		return ok, err
	})
	s.handle("DELETE /api/devices/{id}/commands/{label}", func(r *http.Request, _ body) (any, error) {
		did, err := id(r)
		if err != nil {
			return nil, err
		}
		return m.DeleteCommand(did, strings.TrimSpace(r.PathValue("label")))
	})
	s.handle("POST /api/devices/{id}/commands/{label}/role", func(r *http.Request, b body) (any, error) {
		did, err := id(r)
		if err != nil {
			return nil, err
		}
		role := b.str("role")
		level := 0
		if role == home.RoleSpeed {
			l, err := b.number("level")
			if err != nil || l != float64(int(l)) {
				return nil, bad("Choose speed 1, 2 or 3")
			}
			level = int(l)
		}
		return m.SetCommandRole(did, strings.TrimSpace(r.PathValue("label")), role, level)
	})
}
