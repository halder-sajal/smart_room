// Package bridge is the MQTT link to the boards. Topic contract: docs/mqtt.md.
package bridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"miniclimate/internal/home"
)

var boardID = regexp.MustCompile(`^[0-9a-f]{12}$`)

const (
	DefaultStaleAfter = 60 * time.Second // never act on an older reading
	MaxBoards         = 1000             // cap on boards tracked from the network
	SendGap           = 500 * time.Millisecond
)

var (
	ErrNotConnected = errors.New("Not connected to the MQTT broker")
	ErrTimeout      = errors.New("No reply from board")
)

// BoardError is a failure reported by the board itself.
type BoardError struct{ Code string }

func (e *BoardError) Error() string { return "Board error: " + e.Code }

// Client is the subset of an MQTT client the bridge needs (paho in production).
type Client interface {
	Connected() bool
	Publish(topic string, qos byte, retain bool, payload []byte) error
}

type Info map[string]any

type board struct {
	online      bool
	info        Info
	telemetry   map[string]any
	telemetryAt time.Time
	seen        time.Time
	recorded    bool // the current online state was given to the recorder
}

// Status is a board as reported to the API.
type Status struct {
	Online bool `json:"online"`
	Info   Info `json:"info"`
}

type pending struct {
	reply chan map[string]any
}

type Bridge struct {
	client Client
	now    func() time.Time
	log    func(string)

	// StaleAfter: never act on an older reading. Set before use.
	StaleAfter time.Duration

	mu       sync.Mutex
	recorder Recorder
	boards   map[string]*board
	pending  map[string]*pending
	sendMu   map[string]*sync.Mutex
	lastTX   map[string]time.Time
}

func New(client Client, log func(string)) *Bridge {
	return &Bridge{StaleAfter: DefaultStaleAfter, client: client, now: time.Now, log: log, boards: map[string]*board{},
		pending: map[string]*pending{}, sendMu: map[string]*sync.Mutex{}, lastTX: map[string]time.Time{}}
}

// Subscriptions lists the topics the controller listens on, with QoS.
func Subscriptions() map[string]byte {
	return map[string]byte{"mc/+/status": 1, "mc/+/info": 1, "mc/+/telemetry": 0, "mc/+/evt/#": 1}
}

// Handle processes one incoming MQTT message.
func (b *Bridge) Handle(topic string, payload []byte) {
	parts := strings.SplitN(topic, "/", 3)
	if len(parts) < 3 || parts[0] != "mc" || !boardID.MatchString(parts[1]) || len(payload) == 0 {
		return // an empty payload is a cleared retained message
	}
	id, leaf := parts[1], parts[2]
	var body map[string]any
	if leaf != "status" {
		if json.Unmarshal(payload, &body) != nil || body == nil {
			return
		}
	}
	b.mu.Lock()
	var after func()
	defer func() {
		b.mu.Unlock()
		if after != nil {
			after() // record outside the lock
		}
	}()
	if leaf == "evt/ack" || leaf == "evt/learned" {
		rid, _ := body["id"].(string)
		if p := b.pending[rid]; p != nil {
			select {
			case p.reply <- body:
			default:
			}
		}
		return
	}
	bd := b.boards[id]
	if bd == nil {
		if len(b.boards) >= MaxBoards {
			return
		}
		bd = &board{info: Info{}}
		b.boards[id] = bd
	}
	now := b.now()
	bd.seen = now
	was := bd.online
	rec := b.recorder
	switch leaf {
	case "status":
		bd.online = string(payload) == "online"
		if !bd.online {
			bd.telemetry = nil
		}
	case "info":
		bd.info = body
	case "telemetry":
		bd.online = true // only a live board publishes telemetry
		bd.telemetry = body
		bd.telemetryAt = now
	}
	if rec == nil {
		return
	}
	online, changed := bd.online, bd.online != was || !bd.recorded
	bd.recorded = true
	after = func() {
		if changed {
			rec.BoardStatus(now, id, online)
		}
		if leaf == "telemetry" {
			rec.Telemetry(now, id, body)
		}
	}
}

// Recorder receives raw board history (the store implements it).
type Recorder interface {
	Telemetry(at time.Time, board string, body map[string]any)
	BoardStatus(at time.Time, board string, online bool)
}

// SetRecorder starts recording telemetry and online/offline transitions.
func (b *Bridge) SetRecorder(r Recorder) {
	b.mu.Lock()
	b.recorder = r
	b.mu.Unlock()
}

// ConnectionLost forgets that boards are online until they report again.
func (b *Bridge) ConnectionLost() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, bd := range b.boards {
		bd.telemetry = nil
	}
}

func (b *Bridge) Connected() bool { return b.client.Connected() }

func (b *Bridge) Online(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	bd := b.boards[id]
	return bd != nil && bd.online && b.client.Connected()
}

func number(v any) (float64, bool) {
	f, ok := v.(float64)
	return f, ok
}

// Reading is the latest valid SHT40 sample, or Valid=false if it is stale,
// failed, out of range or the board is offline.
func (b *Bridge) Reading(id string) home.Reading {
	b.mu.Lock()
	defer b.mu.Unlock()
	bd := b.boards[id]
	if bd == nil || !bd.online || bd.telemetry == nil || !b.client.Connected() {
		return home.Reading{}
	}
	age := b.now().Sub(bd.telemetryAt)
	ok, _ := bd.telemetry["ok"].(bool)
	t, isNum := number(bd.telemetry["t"])
	if !ok || !isNum || age > b.StaleAfter || t < -40 || t > 85 {
		return home.Reading{}
	}
	r := home.Reading{Valid: true, TempC: home.Ptr(roundTo(t, 2)), AgeS: home.Ptr(int(age.Seconds()))}
	if rh, ok := number(bd.telemetry["rh"]); ok && rh >= 0 && rh <= 100 {
		r.HumidityPct = home.Ptr(roundTo(rh, 1))
	}
	return r
}

func roundTo(x float64, nd int) float64 {
	v, _ := strconv.ParseFloat(strconv.FormatFloat(x, 'f', nd, 64), 64)
	return v
}

func (b *Bridge) Snapshot() map[string]Status {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make(map[string]Status, len(b.boards))
	for id, bd := range b.boards {
		info := Info{}
		for k, v := range bd.info {
			info[k] = v
		}
		out[id] = Status{Online: bd.online && b.client.Connected(), Info: info}
	}
	return out
}

func (b *Bridge) Known(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.boards[id] != nil
}

func newID() string {
	var x [8]byte
	rand.Read(x[:])
	return hex.EncodeToString(x[:])
}

func (b *Bridge) boardLock(id string) *sync.Mutex {
	b.mu.Lock()
	defer b.mu.Unlock()
	m := b.sendMu[id]
	if m == nil {
		m = &sync.Mutex{}
		b.sendMu[id] = m
	}
	return m
}

// Request sends a command and waits for the board's reply. Commands to one
// board are serialized with a 0.5 s gap, so units sharing a board never overlap.
func (b *Bridge) Request(ctx context.Context, id, command string, payload map[string]any, timeout time.Duration) (map[string]any, error) {
	lock := b.boardLock(id)
	lock.Lock()
	defer lock.Unlock()
	b.mu.Lock()
	wait := SendGap - b.now().Sub(b.lastTX[id])
	b.mu.Unlock()
	if wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	// paho would queue the message and deliver it after a reconnect, long
	// after this call gave up. Never let an IR command go out late.
	if !b.client.Connected() {
		return nil, ErrNotConnected
	}
	rid := newID()
	p := &pending{reply: make(chan map[string]any, 1)}
	b.mu.Lock()
	b.pending[rid] = p
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.pending, rid)
		b.lastTX[id] = b.now()
		b.mu.Unlock()
	}()
	body := map[string]any{}
	for k, v := range payload {
		body[k] = v
	}
	body["id"] = rid
	msg, _ := json.Marshal(body)
	if err := b.client.Publish("mc/"+id+"/cmd/"+command, 1, false, msg); err != nil {
		return nil, fmt.Errorf("MQTT publish failed: %w", err)
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case reply := <-p.reply:
		if ok, _ := reply["ok"].(bool); !ok {
			code, _ := reply["err"].(string)
			if code == "" {
				code = "unknown"
			}
			return nil, &BoardError{Code: code}
		}
		return reply, nil
	case <-timer.C:
		return nil, ErrTimeout
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Forget drops a board and clears its retained topics, so it only reappears
// if it reconnects.
func (b *Bridge) Forget(id string) {
	b.mu.Lock()
	delete(b.boards, id)
	b.mu.Unlock()
	if b.client.Connected() {
		for _, leaf := range []string{"status", "info"} {
			b.client.Publish("mc/"+id+"/"+leaf, 1, true, nil)
		}
	}
}
