package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

func sha256Sum(b []byte) []byte { s := sha256.Sum256(b); return s[:] }
func itoa(n int64) string       { return strconv.FormatInt(n, 10) }

type row struct {
	query string
	args  []any
	done  chan struct{} // a flush marker: closed once everything before it is written
}

const (
	batchMax   = 2000
	batchDelay = time.Second
)

// enqueue never blocks: if the disk cannot keep up, history is dropped (and
// counted) rather than stalling the control loop.
func (s *Store) enqueue(r row) {
	defer func() { recover() }() // queue closed during shutdown
	select {
	case s.queue <- r:
	default:
		s.dropped.Add(1)
	}
}

func (s *Store) writer() {
	defer close(s.done)
	batch := make([]row, 0, batchMax)
	lastWarn := time.Time{}
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if err := s.write(batch); err != nil && time.Since(lastWarn) > time.Minute {
			lastWarn = time.Now()
			s.log(fmt.Sprintf("Could not save history (%d rows): %v", len(batch), err))
		}
		if n := s.dropped.Swap(0); n > 0 && time.Since(lastWarn) > time.Minute {
			lastWarn = time.Now()
			s.log(fmt.Sprintf("History queue full · %d rows dropped", n))
		}
		batch = batch[:0]
	}
	for {
		r, ok := <-s.queue
		if !ok {
			return
		}
		var markers []chan struct{}
		add := func(r row) {
			if r.done != nil {
				markers = append(markers, r.done)
			} else {
				batch = append(batch, r)
			}
		}
		add(r)
		timer := time.NewTimer(batchDelay)
	collect:
		for len(batch) < batchMax && markers == nil {
			select {
			case r, ok := <-s.queue:
				if !ok {
					timer.Stop()
					flush()
					return
				}
				add(r)
			case <-timer.C:
				break collect
			}
		}
		timer.Stop()
		flush()
		for _, m := range markers {
			close(m)
		}
	}
}

func (s *Store) write(batch []row) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmts := map[string]*sql.Stmt{}
	for _, r := range batch {
		st := stmts[r.query]
		if st == nil {
			if st, err = tx.Prepare(r.query); err != nil {
				return err
			}
			defer st.Close()
			stmts[r.query] = st
		}
		if _, err := st.Exec(r.args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Flush waits until everything queued so far is written (before a snapshot,
// and in tests).
func (s *Store) Flush() {
	done := make(chan struct{})
	func() {
		defer func() {
			if recover() != nil { // closed: Close already flushed
				close(done)
			}
		}()
		s.queue <- row{done: done}
	}()
	<-done
}

// ---- records ---------------------------------------------------------------------

func ms(t time.Time) int64 { return t.UnixMilli() }

func num(v any) any {
	if f, ok := v.(float64); ok {
		return f
	}
	return nil
}

func (s *Store) Telemetry(at time.Time, board string, body map[string]any) {
	raw, _ := json.Marshal(body)
	ok, _ := body["ok"].(bool)
	s.enqueue(row{query: "INSERT INTO telemetry VALUES (?, ?, ?, ?, ?, ?)", args: []any{ms(at), board, b2i(ok), num(body["t"]), num(body["rh"]), string(raw)}})
}

func (s *Store) BoardStatus(at time.Time, board string, online bool) {
	s.enqueue(row{query: "INSERT INTO board_status VALUES (?, ?, ?)", args: []any{ms(at), board, b2i(online)}})
}

func (s *Store) Event(at time.Time, msg string) {
	s.enqueue(row{query: "INSERT INTO events VALUES (?, ?)", args: []any{ms(at), msg}})
}

type RoomSample struct {
	At               time.Time
	RoomID           int
	SensorBoard      *string
	Valid            bool
	TempC, Humidity  *float64
	AgeS             *int
	TargetC          float64
	EffectiveTargetC *float64
	RoomEnabled      bool
	ControlEnabled   bool
	CheckingJump     bool
}

func (s *Store) RoomSample(r RoomSample) {
	s.enqueue(row{query: "INSERT INTO room_samples VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", args: []any{ms(r.At), r.RoomID, r.SensorBoard, b2i(r.Valid), r.TempC, r.Humidity, r.AgeS, r.TargetC,
		r.EffectiveTargetC, b2i(r.RoomEnabled), b2i(r.ControlEnabled), b2i(r.CheckingJump)}})
}

type DeviceSample struct {
	At                                            time.Time
	DeviceID, RoomID                              int
	ThermalEffect                                 string
	Enabled, Tracked, AssumedOn, IRError          bool
	Speed, DurationS, Retries, OffRetries, Cycles int
	Verification, Reason, LastCommand             string
	RateCH, TypicalCH, CoastC, RestartC, ETAMin   float64
	DeltaC, StartC, ForecastMin                   *float64
	RuntimeS, Starts                              int
}

func (s *Store) DeviceSample(d DeviceSample) {
	s.enqueue(row{query: "INSERT INTO device_samples VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", args: []any{ms(d.At), d.DeviceID, d.RoomID, d.ThermalEffect, b2i(d.Enabled), b2i(d.Tracked), b2i(d.AssumedOn),
		d.Speed, d.Verification, d.Reason, b2i(d.IRError), d.DurationS, d.LastCommand, d.Retries, d.OffRetries,
		d.Cycles, d.RateCH, d.TypicalCH, d.CoastC, d.RestartC, d.ETAMin, d.DeltaC, d.StartC, d.ForecastMin,
		d.RuntimeS, d.Starts}})
}

type Transmission struct {
	At               time.Time
	DeviceID, RoomID int
	BoardID          *string
	Label, Role      string
	Level            int
	Source           string // auto | manual
	OK               bool
	Error            string
	Latency          time.Duration
	TempC            *float64
}

func (s *Store) Transmission(t Transmission) {
	s.enqueue(row{query: "INSERT INTO transmissions VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", args: []any{ms(t.At), t.DeviceID, t.RoomID, t.BoardID, t.Label, t.Role, t.Level, t.Source, b2i(t.OK), t.Error,
		t.Latency.Milliseconds(), t.TempC}})
}

// ---- queries -----------------------------------------------------------------------

// Series names a history table and the column that selects one entity.
type Series struct{ Table, Key string }

var (
	SeriesTelemetry     = Series{"telemetry", "board_id"}
	SeriesBoardStatus   = Series{"board_status", "board_id"}
	SeriesRoomSamples   = Series{"room_samples", "room_id"}
	SeriesDeviceSamples = Series{"device_samples", "device_id"}
	SeriesTransmissions = Series{"transmissions", "device_id"}
	SeriesEvents        = Series{"events", ""}
)

// History returns rows of a series with from <= ts_ms < to, oldest first,
// as column -> value maps. key is ignored for series without a key; a nil key
// returns every entity.
func (s *Store) History(se Series, key any, from, to time.Time, limit int) ([]map[string]any, error) {
	q := "SELECT * FROM " + se.Table + " WHERE ts_ms >= ? AND ts_ms < ?"
	args := []any{ms(from), ms(to)}
	if se.Key != "" && key != nil {
		q += " AND " + se.Key + " = ?"
		args = append(args, key)
	}
	q += " ORDER BY ts_ms LIMIT ?"
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	out := []map[string]any{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		m := make(map[string]any, len(cols))
		for i, c := range cols {
			if c == "raw" { // telemetry payload: return it as JSON, not a string
				if str, ok := vals[i].(string); ok {
					m[c] = json.RawMessage(str)
					continue
				}
			}
			m[c] = vals[i]
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Stats counts rows per history table and reports the database size.
func (s *Store) Stats() (map[string]any, error) {
	counts := map[string]int64{}
	for _, t := range historyTables {
		var n int64
		if err := s.db.QueryRow("SELECT count(*) FROM " + t).Scan(&n); err != nil {
			return nil, err
		}
		counts[t] = n
	}
	var pages, size int64
	s.db.QueryRow("PRAGMA page_count").Scan(&pages)
	s.db.QueryRow("PRAGMA page_size").Scan(&size)
	return map[string]any{"schema_version": SchemaVersion, "rows": counts, "bytes": pages * size}, nil
}
