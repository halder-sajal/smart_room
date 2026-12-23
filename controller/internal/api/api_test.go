package api

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"miniclimate/internal/bridge"
	"miniclimate/internal/home"
	"miniclimate/internal/ir"
	"miniclimate/internal/model"
)

const B1 = "a0b1c2d3e4f5"

type boards struct {
	mu     sync.Mutex
	sends  int
	sendOK bool
	learn  chan struct{} // when set, learn waits for it or the request context
}

func (*boards) Online(id string) bool { return id == B1 }
func (*boards) Known(id string) bool  { return id == B1 }
func (*boards) Reading(id string) home.Reading {
	if id != B1 {
		return home.Reading{}
	}
	return home.Reading{Valid: true, TempC: home.Ptr(23.5), HumidityPct: home.Ptr(45.0), AgeS: home.Ptr(3)}
}
func (*boards) Snapshot() map[string]bridge.Status {
	return map[string]bridge.Status{B1: {Online: true, Info: bridge.Info{"fw": "0.1.0"}}}
}
func (*boards) Forget(string) {}
func (b *boards) Request(ctx context.Context, _, command string, _ map[string]any, _ time.Duration) (map[string]any, error) {
	switch command {
	case "learn":
		if b.learn != nil {
			select {
			case <-b.learn:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		raw := []byte{}
		for _, w := range []uint32{9000 | 1<<15 | 4500<<16, 560 | 1<<15 | 1690<<16, 560 | 1<<15} {
			raw = binary.LittleEndian.AppendUint32(raw, w)
		}
		return map[string]any{"ok": true, "symbols": ir.Encode(raw)}, nil
	case "send":
		b.mu.Lock()
		b.sends++
		ok := b.sendOK
		b.mu.Unlock()
		if ok {
			return map[string]any{"ok": true}, nil
		}
		return nil, &bridge.BoardError{Code: "tx_failed"}
	}
	return map[string]any{"ok": true}, nil
}

type clock struct{}

func (clock) Now() float64  { return 1000 }
func (clock) Sleep(float64) {}

func server(t *testing.T) (*httptest.Server, *boards) {
	ts, fb, _ := serverModel(t)
	return ts, fb
}

func serverModel(t *testing.T) (*httptest.Server, *boards, *model.Model) {
	fb := &boards{}
	m, err := model.Open(t.TempDir(), fb, clock{})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(New(m, []string{"http://localhost:3000"}))
	t.Cleanup(func() { ts.Close(); m.Close() })
	return ts, fb, m
}

func call(t *testing.T, ts *httptest.Server, method, path, body string, want int) map[string]any {
	t.Helper()
	var out map[string]any
	raw := callRaw(t, ts, method, path, body, want)
	if len(raw) > 0 && raw[0] == '{' {
		json.Unmarshal(raw, &out)
	}
	return out
}

func callRaw(t *testing.T, ts *httptest.Server, method, path, body string, want int) []byte {
	t.Helper()
	req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := client.Do(req) // validates the response against openapi.yaml
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		t.Fatalf("%s %s: %d %s (want %d)", method, path, res.StatusCode, raw, want)
	}
	return raw
}

func TestFlow(t *testing.T) {
	ts, fb := server(t)
	if b := call(t, ts, "POST", "/api/boards/"+B1+"/adopt", `{"name":"Hall"}`, 200); b["name"] != "Hall" {
		t.Fatal(b)
	}
	room := call(t, ts, "POST", "/api/rooms", `{"name":"Living","sensor_board":"`+B1+`"}`, 200)
	if room["target_c"] != 22.0 || room["reading"].(map[string]any)["temp_c"] != 23.5 {
		t.Fatalf("room %v", room)
	}
	dev := call(t, ts, "POST", "/api/devices", `{"name":"AC","room_id":1,"type":"ac"}`, 200)
	if dev["ir_board"] != B1 || dev["id"] != 2.0 {
		t.Fatalf("device %v", dev)
	}
	call(t, ts, "POST", "/api/devices/2/learn", `{"label":" on "}`, 200)
	d := call(t, ts, "POST", "/api/devices/2/commands/on/role", `{"role":"power_on"}`, 200)
	if cmds := d["commands"].([]any); cmds[0].(map[string]any)["role"] != "power_on" {
		t.Fatal(d)
	}
	call(t, ts, "POST", "/api/devices/2/commands/on/role", `{"role":"speed","level":1.5}`, 400)
	call(t, ts, "POST", "/api/devices/2/thermal_effect", `{"effect":"cools"}`, 200)
	call(t, ts, "POST", "/api/rooms/1/target", `{"delta":0.5}`, 200)
	if r := call(t, ts, "GET", "/api/rooms/1", "", 200); r["target_c"] != 22.5 {
		t.Fatal(r)
	}

	// A failed manual send marks the estimate unknown and says why (400, as in Python).
	e := call(t, ts, "POST", "/api/devices/2/fire", `{"label":"on"}`, 400)
	if e["error"] != "IR transfer failed · check power and correct estimate (Board error: tx_failed)" || fb.sends != 1 {
		t.Fatalf("fire: %v", e)
	}

	if c := call(t, ts, "POST", "/api/control/enabled", `{"enabled":true}`, 200); c["enabled"] != true {
		t.Fatal(c)
	}
	call(t, ts, "POST", "/api/control/enabled", `{"enabled":"yes"}`, 400)
	if o := call(t, ts, "POST", "/api/control/options", `{"eco":true}`, 200); o["eco"] != true {
		t.Fatal(o)
	}
	call(t, ts, "POST", "/api/control/options", `{"eco":true,"comfort":true}`, 400)
	call(t, ts, "POST", "/api/control/options", `{"turbo":true}`, 400)
	st := call(t, ts, "GET", "/api/control/status", "", 200)
	if st["enabled"] != true || st["options"].(map[string]any)["eco"] != true || len(st["devices"].([]any)) != 1 {
		t.Fatalf("status %v", st)
	}
	if s := call(t, ts, "GET", "/api/sensor?room_id=1", "", 200); s["valid"] != true {
		t.Fatal(s)
	}
	var list []map[string]any
	json.Unmarshal(callRaw(t, ts, "GET", "/api/devices?room_id=1", "", 200), &list)
	if len(list) != 1 {
		t.Fatal(list)
	}
	json.Unmarshal(callRaw(t, ts, "GET", "/api/boards", "", 200), &list)
	if len(list) != 1 || list[0]["ir_for"].([]any)[0] != 2.0 {
		t.Fatal(list)
	}
	ev := call(t, ts, "GET", "/api/events", "", 200)
	if len(ev["events"].([]any)) == 0 {
		t.Fatal("no events")
	}

	call(t, ts, "DELETE", "/api/rooms/1", "", 400)
	call(t, ts, "DELETE", "/api/devices/2/commands/on", "", 200)
	call(t, ts, "DELETE", "/api/devices/2", "", 200)
	call(t, ts, "DELETE", "/api/rooms/1", "", 200)
	if e := call(t, ts, "GET", "/api/rooms/1", "", 400); e["error"] != "Unknown room" {
		t.Fatal(e)
	}
}

func TestRequestValidation(t *testing.T) {
	ts, _ := server(t)
	call(t, ts, "GET", "/api/nope", "", 404)
	call(t, ts, "GET", "/", "", 404)
	call(t, ts, "POST", "/api/rooms", `[1]`, 400)
	call(t, ts, "POST", "/api/rooms", `{"name":`, 400)
	call(t, ts, "POST", "/api/rooms", `{"name":"`+strings.Repeat("x", 5000)+`"}`, 400)
	call(t, ts, "GET", "/api/rooms/abc", "", 400)
	call(t, ts, "GET", "/api/sensor?room_id=x", "", 400)
	call(t, ts, "POST", "/api/boards/NOT-A-BOARD/adopt", `{"name":"x"}`, 400)
	call(t, ts, "POST", "/api/rooms", `{"name":"x","sensor_board":"zz"}`, 400)
	if e := call(t, ts, "POST", "/api/rooms", `{"name":"x"}`, 400); e["error"] != "Choose the board for this room" {
		t.Fatal(e)
	}
	call(t, ts, "POST", "/api/boards/"+B1+"/adopt", `{"name":"Hall"}`, 200)
	call(t, ts, "POST", "/api/rooms", `{"name":"x","sensor_board":"`+B1+`"}`, 200)
	if e := call(t, ts, "POST", "/api/devices", `{"name":"x","room_id":1,"thermal_effect":"freezes"}`, 400); e["error"] != "Unknown effect" {
		t.Fatal(e)
	}
	if d := call(t, ts, "POST", "/api/devices", `{"name":"Fan","room_id":1,"type":"fan","thermal_effect":"circulates"}`, 200); d["thermal_effect"] != "circulates" || d["ir_board"] != B1 {
		t.Fatal(d)
	}
	if d := call(t, ts, "POST", "/api/devices", `{"name":"TV","room_id":1}`, 200); d["thermal_effect"] != "none" {
		t.Fatal(d)
	}
	call(t, ts, "PUT", "/api/rooms", `{}`, 404)

	req, _ := http.NewRequest("POST", ts.URL+"/api/rooms", strings.NewReader(`{"name":"x"}`))
	req.Header.Set("Content-Type", "text/plain")
	res, _ := http.DefaultClient.Do(req)
	if res.StatusCode != 400 {
		t.Fatalf("non-JSON body: %d", res.StatusCode)
	}
}

func TestCORS(t *testing.T) {
	ts, _ := server(t)
	req, _ := http.NewRequest("OPTIONS", ts.URL+"/api/rooms", nil)
	req.Header.Set("Origin", "http://localhost:3000")
	res, _ := http.DefaultClient.Do(req)
	if res.StatusCode != 204 || res.Header.Get("Access-Control-Allow-Origin") != "http://localhost:3000" {
		t.Fatalf("preflight: %d %v", res.StatusCode, res.Header)
	}
	req, _ = http.NewRequest("GET", ts.URL+"/api/rooms", nil)
	req.Header.Set("Origin", "http://evil.example")
	res, _ = http.DefaultClient.Do(req)
	if res.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("unlisted origin allowed")
	}
}

func TestLearnCancelledByClient(t *testing.T) {
	ts, fb := server(t)
	fb.learn = make(chan struct{})
	call(t, ts, "POST", "/api/boards/"+B1+"/adopt", `{"name":"Hall"}`, 200)
	call(t, ts, "POST", "/api/rooms", `{"name":"Living","sensor_board":"`+B1+`"}`, 200)
	call(t, ts, "POST", "/api/devices", `{"name":"AC","room_id":1}`, 200)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", ts.URL+"/api/devices/2/learn", strings.NewReader(`{"label":"on"}`))
	req.Header.Set("Content-Type", "application/json")
	if _, err := http.DefaultClient.Do(req); err == nil {
		t.Fatal("expected the client to give up")
	}
	time.Sleep(100 * time.Millisecond)
	d := call(t, ts, "GET", "/api/devices/2", "", 200)
	if len(d["commands"].([]any)) != 0 {
		t.Fatal("cancelled learn stored a command")
	}
}

func TestHistoryAndExport(t *testing.T) {
	ts, _, m := serverModel(t)
	call(t, ts, "POST", "/api/boards/"+B1+"/adopt", `{"name":"Hall"}`, 200)
	call(t, ts, "POST", "/api/rooms", `{"name":"Living","sensor_board":"`+B1+`"}`, 200)
	call(t, ts, "POST", "/api/devices", `{"name":"AC","room_id":1}`, 200)
	m.Sample()
	m.Sample()
	m.Store().Telemetry(time.Now(), B1, map[string]any{"ok": true, "t": 23.5})
	m.Store().Flush()

	h := call(t, ts, "GET", "/api/rooms/1/history", "", 200)
	rows := h["rows"].([]any)
	if len(rows) != 2 || rows[0].(map[string]any)["temp_c"] != 23.5 || h["truncated"] != false {
		t.Fatalf("room history %v", h)
	}
	if h := call(t, ts, "GET", "/api/rooms/1/history?limit=1", "", 200); h["truncated"] != true {
		t.Fatal("truncation flag")
	}
	if h := call(t, ts, "GET", "/api/devices/2/history", "", 200); len(h["rows"].([]any)) != 2 {
		t.Fatalf("device history %v", h)
	}
	tel := call(t, ts, "GET", "/api/boards/"+B1+"/telemetry", "", 200)
	if r := tel["rows"].([]any)[0].(map[string]any); r["raw"].(map[string]any)["t"] != 23.5 {
		t.Fatalf("telemetry raw payload %v", r)
	}
	old := call(t, ts, "GET", "/api/rooms/1/history?from=2020-01-01T00:00:00Z&to=1600000000", "", 200)
	if len(old["rows"].([]any)) != 0 {
		t.Fatal("window")
	}
	call(t, ts, "GET", "/api/rooms/1/history?from=yesterday", "", 400)
	call(t, ts, "GET", "/api/rooms/1/history?limit=0", "", 400)
	if ev := call(t, ts, "GET", "/api/history/events", "", 200); len(ev["rows"].([]any)) < 3 {
		t.Fatal("events")
	}
	st := call(t, ts, "GET", "/api/history/stats", "", 200)
	if st["rows"].(map[string]any)["room_samples"] != 2.0 {
		t.Fatalf("stats %v", st)
	}

	raw := callRaw(t, ts, "GET", "/api/export.db", "", 200)
	if string(raw[:16]) != "SQLite format 3\x00" {
		t.Fatalf("export is not a database: %q", raw[:16])
	}
	// The handler removes its snapshot right after the client has the body.
	entries, _ := os.ReadDir(m.Dir())
	for deadline := time.Now().Add(3 * time.Second); len(entries) != 3 && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
		entries, _ = os.ReadDir(m.Dir())
	}
	if len(entries) != 3 { // db, -wal, -shm
		for _, e := range entries {
			t.Log(e.Name())
		}
		t.Fatal("export left files behind")
	}
}

func TestConfigEndpoint(t *testing.T) {
	ts, _ := server(t)
	c := call(t, ts, "GET", "/api/config", "", 200)
	timing := c["control"].(map[string]any)["timing"].(map[string]any)
	if timing["min_cycle_s"] != 300.0 {
		t.Fatalf("config %v", c)
	}
}

type sse struct{ typ, data string }

func readEvents(t *testing.T, r *bufio.Reader, n int) []sse {
	t.Helper()
	var out []sse
	var cur sse
	for len(out) < n {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("stream ended: %v (have %v)", err, out)
		}
		line = strings.TrimRight(line, "\n")
		switch {
		case strings.HasPrefix(line, "event: "):
			cur.typ = line[7:]
		case strings.HasPrefix(line, "data: "):
			cur.data = line[6:]
		case line == "" && cur.typ != "":
			out = append(out, cur)
			cur = sse{}
		}
	}
	return out
}

func TestStream(t *testing.T) {
	ts, _, m := serverModel(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+"/api/stream", nil)
	req.Header.Set("Origin", "http://localhost:3000")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.Header.Get("Content-Type") != "text/event-stream" || res.Header.Get("Access-Control-Allow-Origin") == "" {
		t.Fatalf("headers %v", res.Header)
	}
	r := bufio.NewReader(res.Body)
	if ev := readEvents(t, r, 1); ev[0].typ != "hello" {
		t.Fatal(ev)
	}
	call(t, ts, "POST", "/api/boards/"+B1+"/adopt", `{"name":"Hall"}`, 200)
	got := readEvents(t, r, 2) // activity, then changed
	if got[0].typ != "activity" || got[1].typ != "changed" || !strings.Contains(got[1].data, "boards/"+B1+"/adopt") {
		t.Fatalf("events %v", got)
	}
	m.Recorder().Telemetry(time.Now(), B1, map[string]any{"ok": true, "t": 22.5, "rh": 40.0})
	m.Recorder().BoardStatus(time.Now(), B1, false)
	got = readEvents(t, r, 2)
	if got[0].typ != "telemetry" || !strings.Contains(got[0].data, `"temp_c":22.5`) || got[1].typ != "board" ||
		!strings.Contains(got[1].data, `"online":false`) {
		t.Fatalf("board events %v", got)
	}
	m.Sample()
	for _, ev := range readEvents(t, r, 1) {
		var st map[string]any
		if ev.typ != "status" || json.Unmarshal([]byte(ev.data), &st) != nil || st["interval_s"] != 30.0 {
			t.Fatalf("status event %v", ev)
		}
	}
	if m.Live().Subscribers() != 1 {
		t.Fatal("subscriber count")
	}
	cancel()
	deadline := time.Now().Add(2 * time.Second)
	for m.Live().Subscribers() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if m.Live().Subscribers() != 0 {
		t.Fatal("subscriber not removed after the client left")
	}
}

// Every remaining operation's success path, over HTTP and checked against openapi.yaml.
func TestEveryOperation(t *testing.T) {
	ts, fb, m := serverModel(t)
	fb.sendOK = true
	call(t, ts, "GET", "/api/health", "", 200)
	call(t, ts, "GET", "/api/control/enabled", "", 200)
	call(t, ts, "POST", "/api/boards/"+B1+"/adopt", `{"name":"Hall"}`, 200)
	if b := call(t, ts, "POST", "/api/boards/"+B1+"/name", `{"name":"Lobby"}`, 200); b["name"] != "Lobby" {
		t.Fatal(b)
	}
	call(t, ts, "POST", "/api/boards/"+B1+"/identify", "", 200)
	call(t, ts, "POST", "/api/rooms", `{"name":"Living"}`, 400)
	call(t, ts, "POST", "/api/rooms", `{"name":"Living","sensor_board":"`+B1+`"}`, 200)
	if r := call(t, ts, "POST", "/api/rooms/1/sensor", `{"board":null}`, 200); r["sensor_board"] != nil {
		t.Fatal(r)
	}
	var rooms []map[string]any
	json.Unmarshal(callRaw(t, ts, "GET", "/api/rooms", "", 200), &rooms)
	if len(rooms) != 1 || rooms[0]["sensor_board"] != nil {
		t.Fatal(rooms)
	}
	if e := call(t, ts, "POST", "/api/devices", `{"name":"AC","room_id":1}`, 400); e["error"] != "Choose the board that sends its IR" {
		t.Fatal(e)
	}
	if r := call(t, ts, "POST", "/api/rooms/1/sensor", `{"board":"`+B1+`"}`, 200); r["sensor_board"] != B1 {
		t.Fatal(r)
	}
	if r := call(t, ts, "POST", "/api/rooms/1/enabled", `{"enabled":false}`, 200); r["enabled"] != false {
		t.Fatal(r)
	}
	call(t, ts, "POST", "/api/rooms/1/enabled", `{"enabled":true}`, 200)
	if r := call(t, ts, "POST", "/api/rooms/1/manual_locked", `{"locked":true}`, 200); r["manual_locked"] != true {
		t.Fatal(r)
	}
	call(t, ts, "POST", "/api/rooms/1/manual_locked", `{"locked":false}`, 200)

	call(t, ts, "POST", "/api/devices", `{"name":"AC","room_id":1}`, 200)
	if d := call(t, ts, "POST", "/api/devices/2/ir_board", `{"board":null}`, 200); d["ir_board"] != nil {
		t.Fatal(d)
	}
	call(t, ts, "POST", "/api/devices/2/ir_board", `{"board":"`+B1+`"}`, 200)
	if d := call(t, ts, "POST", "/api/devices/2/enabled", `{"enabled":false}`, 200); d["enabled"] != false {
		t.Fatal(d)
	}
	call(t, ts, "POST", "/api/devices/2/enabled", `{"enabled":true}`, 200)
	call(t, ts, "POST", "/api/devices/2/learn", `{"label":"on"}`, 200)
	call(t, ts, "POST", "/api/devices/2/commands/on/role", `{"role":"power_on"}`, 200)
	call(t, ts, "POST", "/api/devices/2/fire", `{"label":"on"}`, 200)
	call(t, ts, "POST", "/api/devices/2/state", `{"on":false}`, 200)
	if d := call(t, ts, "POST", "/api/devices/2/reset_learning", "", 200); d["generation"] != 1.0 {
		t.Fatal(d)
	}
	m.Recorder().BoardStatus(time.Now(), B1, true)
	m.Store().Flush()
	if h := call(t, ts, "GET", "/api/devices/2/transmissions", "", 200); len(h["rows"].([]any)) != 1 {
		t.Fatal(h)
	}
	if h := call(t, ts, "GET", "/api/transmissions", "", 200); len(h["rows"].([]any)) != 1 {
		t.Fatal(h)
	}
	if h := call(t, ts, "GET", "/api/boards/"+B1+"/status_history", "", 200); len(h["rows"].([]any)) != 1 {
		t.Fatal(h)
	}
	call(t, ts, "DELETE", "/api/devices/2", "", 200)
	call(t, ts, "POST", "/api/rooms/1/sensor", `{"board":""}`, 200)
	call(t, ts, "DELETE", "/api/boards/"+B1, "", 200)
}
