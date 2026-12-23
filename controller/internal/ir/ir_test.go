package ir

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// word builds an RMT symbol: duration0 | level0<<15 | duration1<<16 | level1<<31.
func word(d0, l0, d1, l1 uint32) uint32 { return d0 | l0<<15 | d1<<16 | l1<<31 }

func frame(words ...uint32) []byte {
	b := make([]byte, 4*len(words))
	for i, w := range words {
		binary.LittleEndian.PutUint32(b[4*i:], w)
	}
	return b
}

// NEC-like: 9 ms mark, 4.5 ms space, 32 bits, end marker.
func nec() []byte {
	w := []uint32{word(9000, 1, 4500, 0)}
	for i := 0; i < 32; i++ {
		space := uint32(560)
		if i%3 == 0 {
			space = 1690
		}
		w = append(w, word(560, 1, space, 0))
	}
	return frame(append(w, word(560, 1, 0, 0))...)
}

func TestCheck(t *testing.T) {
	if err := Check(nec()); err != nil {
		t.Fatalf("valid frame rejected: %v", err)
	}
	cases := map[string]struct {
		raw  []byte
		want error
	}{
		"not whole symbols":   {nec()[:13], ErrInvalid},
		"too short":           {frame(word(9000, 1, 4500, 0), word(560, 1, 0, 0)), ErrInvalid},
		"zero before the end": {frame(word(9000, 1, 0, 0), word(560, 1, 560, 0), word(560, 1, 0, 0)), ErrEnd},
		"shorter than 2 ms":   {frame(word(100, 1, 100, 0), word(100, 1, 100, 0), word(100, 1, 0, 0)), ErrDuration},
		"longer than 950 ms":  {frame(repeat(word(32000, 1, 32000, 0), 16)...), ErrDuration},
		"more than 512 words": {frame(repeat(word(600, 1, 600, 0), 513)...), ErrInvalid},
	}
	for name, c := range cases {
		if err := Check(c.raw); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", name, err, c.want)
		}
	}
	if err := Check(frame(repeat(word(600, 1, 600, 0), 512)...)); err != nil {
		t.Errorf("512 words accepted by the board must be accepted: %v", err)
	}
}

func repeat(w uint32, n int) []uint32 {
	out := make([]uint32, n)
	for i := range out {
		out[i] = w
	}
	return out
}

func TestEncodeDecode(t *testing.T) {
	raw := nec()
	got, err := Decode(Encode(raw))
	if err != nil || string(got) != string(raw) {
		t.Fatalf("round trip: %v", err)
	}
	if _, err := Decode("not base64!"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad base64: %v", err)
	}
	if _, err := Decode(Encode(raw[:8])); err == nil {
		t.Fatal("short frame accepted")
	}
}

func TestStore(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	raw := nec()
	if err := s.Save(7, raw); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load(7)
	if err != nil || string(got) != string(raw) {
		t.Fatalf("load: %v", err)
	}
	if err := s.Save(8, raw[:8]); err == nil {
		t.Fatal("invalid frame saved")
	}
	// Corruption is detected.
	p := filepath.Join(s.Dir, "ir7.bin")
	b, _ := os.ReadFile(p)
	b[40] ^= 1
	os.WriteFile(p, b, 0o644)
	if _, err := s.Load(7); !errors.Is(err, ErrDamaged) {
		t.Fatalf("corruption not detected: %v", err)
	}
	os.WriteFile(p, []byte("short"), 0o644)
	if _, err := s.Load(7); !errors.Is(err, ErrDamaged) {
		t.Fatalf("truncated file: %v", err)
	}
	s.Discard(7)
	if _, err := s.Load(7); !os.IsNotExist(err) {
		t.Fatalf("discard: %v", err)
	}
	// Frames written by the Python controller (same format) load unchanged.
	entries, _ := os.ReadDir(s.Dir)
	for _, e := range entries {
		if e.Name() != "ir7.bin" && e.Name()[0] == '.' {
			t.Fatalf("temporary file left behind: %s", e.Name())
		}
	}
}
