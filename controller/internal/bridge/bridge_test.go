package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

type published struct {
	topic   string
	retain  bool
	payload []byte
	at      time.Time
}

type fakeClient struct {
	mu        sync.Mutex
	connected bool
	sent      []published
	onPublish func(topic string, payload []byte)
}

func (f *fakeClient) Connected() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.connected
}

func (f *fakeClient) Publish(topic string, qos byte, retain bool, payload []byte) error {
	f.mu.Lock()
	f.sent = append(f.sent, published{topic, retain, payload, time.Now()})
	hook := f.onPublish
	f.mu.Unlock()
	if hook != nil {
		go hook(topic, payload)
	}
	return nil
}

const A = "a0b1c2d3e4f5"

func newBridge() (*Bridge, *fakeClient) {
	fc := &fakeClient{connected: true}
	return New(fc, func(string) {}), fc
}

// replyWith makes the fake board answer every command.
func replyWith(b *Bridge, fc *fakeClient, ok bool, extra map[string]any) {
	fc.onPublish = func(topic string, payload []byte) {
		var cmd map[string]any
		json.Unmarshal(payload, &cmd)
		parts := strings.Split(topic, "/")
		evt := "evt/ack"
		if parts[len(parts)-1] == "learn" {
			evt = "evt/learned"
		}
		reply := map[string]any{"id": cmd["id"], "ok": ok}
		for k, v := range extra {
			reply[k] = v
		}
		msg, _ := json.Marshal(reply)
		b.Handle("mc/"+parts[1]+"/"+evt, msg)
	}
}

func TestHandleAndReading(t *testing.T) {
	b, fc := newBridge()
	now := time.Unix(1000, 0)
	b.now = func() time.Time { return now }

	b.Handle("mc/"+A+"/status", []byte("online"))
	b.Handle("mc/"+A+"/info", []byte(`{"fw":"0.1.0","rssi":-50}`))
	b.Handle("mc/"+A+"/telemetry", []byte(`{"ok":true,"t":24.317,"rh":51.26}`))
	r := b.Reading(A)
	if !r.Valid || *r.TempC != 24.32 || *r.HumidityPct != 51.3 || *r.AgeS != 0 {
		t.Fatalf("reading %+v", r)
	}
	if s := b.Snapshot()[A]; !s.Online || s.Info["fw"] != "0.1.0" {
		t.Fatalf("snapshot %+v", s)
	}

	// Ignored: other trees, bad ids, cleared retained messages, bad JSON.
	for _, m := range [][2]string{{"other/" + A + "/status", "online"}, {"mc/NOTHEX000000/status", "online"},
		{"mc/abc/status", "online"}, {"mc/b0b1c2d3e4f5/status", ""}, {"mc/c0b1c2d3e4f5/info", "{bad"}} {
		b.Handle(m[0], []byte(m[1]))
	}
	if len(b.Snapshot()) != 1 {
		t.Fatalf("junk accepted: %v", b.Snapshot())
	}

	now = now.Add(61 * time.Second)
	if b.Reading(A).Valid {
		t.Fatal("stale reading used")
	}
	b.Handle("mc/"+A+"/telemetry", []byte(`{"ok":false}`))
	if b.Reading(A).Valid {
		t.Fatal("failed sensor read used")
	}
	b.Handle("mc/"+A+"/telemetry", []byte(`{"ok":true,"t":120}`))
	if b.Reading(A).Valid {
		t.Fatal("out-of-range temperature used")
	}
	b.Handle("mc/"+A+"/telemetry", []byte(`{"ok":true,"t":22,"rh":140}`))
	if r := b.Reading(A); !r.Valid || r.HumidityPct != nil {
		t.Fatalf("bad humidity must be dropped, temperature kept: %+v", r)
	}
	fc.connected = false
	if b.Reading(A).Valid || b.Online(A) {
		t.Fatal("reading used while broker is down")
	}
	fc.connected = true
	b.Handle("mc/"+A+"/status", []byte("offline"))
	if b.Reading(A).Valid || b.Online(A) {
		t.Fatal("offline board still used")
	}
	b.Handle("mc/"+A+"/telemetry", []byte(`{"ok":true,"t":22}`))
	if !b.Online(A) {
		t.Fatal("telemetry proves the board is live")
	}
	b.ConnectionLost()
	if b.Reading(A).Valid {
		t.Fatal("reading kept across a broker disconnect")
	}
}

func TestBoardCap(t *testing.T) {
	b, _ := newBridge()
	for i := 0; i < MaxBoards+50; i++ {
		id := strings.Repeat("0", 12-len(itoa(i))) + itoa(i)
		b.Handle("mc/"+id+"/status", []byte("online"))
	}
	if n := len(b.Snapshot()); n != MaxBoards {
		t.Fatalf("tracked %d boards", n)
	}
}

func itoa(i int) string {
	const digits = "0123456789"
	if i == 0 {
		return "0"
	}
	s := ""
	for ; i > 0; i /= 10 {
		s = string(digits[i%10]) + s
	}
	return s
}

func TestRequest(t *testing.T) {
	b, fc := newBridge()
	replyWith(b, fc, true, map[string]any{"symbols": "QUJD"})
	reply, err := b.Request(context.Background(), A, "learn", map[string]any{"timeout_ms": 1000}, time.Second)
	if err != nil || reply["symbols"] != "QUJD" {
		t.Fatalf("learn: %v %v", reply, err)
	}
	var cmd map[string]any
	json.Unmarshal(fc.sent[0].payload, &cmd)
	if fc.sent[0].topic != "mc/"+A+"/cmd/learn" || cmd["timeout_ms"] != float64(1000) || len(cmd["id"].(string)) != 16 {
		t.Fatalf("command %s %s", fc.sent[0].topic, fc.sent[0].payload)
	}

	replyWith(b, fc, false, map[string]any{"err": "tx_failed"})
	_, err = b.Request(context.Background(), A, "send", nil, time.Second)
	var be *BoardError
	if !errors.As(err, &be) || be.Code != "tx_failed" {
		t.Fatalf("board error: %v", err)
	}

	fc.onPublish = nil
	start := time.Now()
	if _, err := b.Request(context.Background(), A, "send", nil, 100*time.Millisecond); !errors.Is(err, ErrTimeout) {
		t.Fatalf("timeout: %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("timeout not honoured")
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	if _, err := b.Request(ctx, A, "learn", nil, 10*time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}

	// A late reply to an abandoned request is dropped harmlessly.
	b.Handle("mc/"+A+"/evt/ack", []byte(`{"id":"0000000000000000","ok":true}`))

	n := len(fc.sent)
	fc.connected = false
	if _, err := b.Request(context.Background(), A, "send", nil, time.Second); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("disconnected: %v", err)
	}
	if len(fc.sent) != n {
		t.Fatal("published while disconnected")
	}
}

func TestPerBoardSerialization(t *testing.T) {
	b, fc := newBridge()
	replyWith(b, fc, true, nil)
	var wg sync.WaitGroup
	for _, id := range []string{A, A, A, "b0b1c2d3e4f5"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := b.Request(context.Background(), id, "send", nil, 5*time.Second); err != nil {
				t.Error(err)
			}
		}(id)
	}
	wg.Wait()
	var times []time.Time
	var other time.Time
	for _, p := range fc.sent {
		if strings.Contains(p.topic, A) {
			times = append(times, p.at)
		} else {
			other = p.at
		}
	}
	for i := 1; i < len(times); i++ {
		if gap := times[i].Sub(times[i-1]); gap < SendGap-20*time.Millisecond {
			t.Fatalf("sends to one board %v apart", gap)
		}
	}
	if other.Sub(times[0]) > 400*time.Millisecond {
		t.Fatal("a different board waited for the first one")
	}
}

func TestForget(t *testing.T) {
	b, fc := newBridge()
	b.Handle("mc/"+A+"/status", []byte("offline"))
	b.Forget(A)
	if b.Known(A) || len(fc.sent) != 2 || !fc.sent[0].retain || len(fc.sent[0].payload) != 0 {
		t.Fatalf("forget: %+v", fc.sent)
	}
}

type recorder struct {
	mu        sync.Mutex
	telemetry []map[string]any
	status    []bool
}

func (r *recorder) Telemetry(_ time.Time, _ string, body map[string]any) {
	r.mu.Lock()
	r.telemetry = append(r.telemetry, body)
	r.mu.Unlock()
}
func (r *recorder) BoardStatus(_ time.Time, _ string, online bool) {
	r.mu.Lock()
	r.status = append(r.status, online)
	r.mu.Unlock()
}

func TestRecorder(t *testing.T) {
	b, _ := newBridge()
	r := &recorder{}
	b.SetRecorder(r)
	b.Handle("mc/"+A+"/status", []byte("online"))
	b.Handle("mc/"+A+"/info", []byte(`{"fw":"1"}`))
	b.Handle("mc/"+A+"/telemetry", []byte(`{"ok":true,"t":21}`))
	b.Handle("mc/"+A+"/telemetry", []byte(`{"ok":false}`))
	b.Handle("mc/"+A+"/status", []byte("offline"))
	b.Handle("mc/"+A+"/telemetry", []byte(`{"ok":true,"t":22}`)) // back online
	b.Handle("mc/"+A+"/evt/ack", []byte(`{"id":"x","ok":true}`))
	if len(r.telemetry) != 3 || r.telemetry[1]["ok"] != false {
		t.Fatalf("telemetry %v", r.telemetry)
	}
	if fmt.Sprint(r.status) != "[true false true]" {
		t.Fatalf("only transitions are recorded: %v", r.status)
	}
}
