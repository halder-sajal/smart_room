// Package ir validates and stores raw RMT IR frames: little-endian uint32
// symbol words at 1 µs per tick (docs/mqtt.md). Frames live on the controller;
// boards store nothing.
package ir

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const (
	MaxSymbols = 512
	minBytes   = 12 // three symbols
)

var (
	ErrInvalid  = errors.New("Invalid or truncated IR frame")
	ErrEnd      = errors.New("Unexpected end of frame")
	ErrDuration = errors.New("Invalid frame duration")
	ErrDamaged  = errors.New("Damaged IR recording")
)

// Check applies the same rules as the firmware: whole symbols, at most 512,
// a zero duration only in the final word, and 2 ms to 950 ms in total.
func Check(raw []byte) error {
	if len(raw)%4 != 0 || len(raw) < minBytes || len(raw) >= 2048+4 || len(raw)/4 > MaxSymbols {
		return ErrInvalid
	}
	total := 0
	for j := 0; j < len(raw); j += 2 {
		ticks := int(raw[j]) | int(raw[j+1]&127)<<8
		if ticks == 0 && j < len(raw)-2 {
			return ErrEnd
		}
		total += ticks
	}
	if total < 2000 || total >= 950000 {
		return ErrDuration
	}
	return nil
}

func Encode(raw []byte) string { return base64.StdEncoding.EncodeToString(raw) }

// Decode parses and checks a frame received from a board.
func Decode(s string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, ErrInvalid
	}
	if err := Check(raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// Store keeps frames as ir<N>.bin: a SHA-256 of the frame followed by the frame.
type Store struct{ Dir string }

func (s Store) path(n int) string { return filepath.Join(s.Dir, fmt.Sprintf("ir%d.bin", n)) }

func (s Store) Save(n int, raw []byte) error {
	if err := Check(raw); err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	tmp, err := os.CreateTemp(s.Dir, ".frame.*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(sum[:], raw...)); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path(n))
}

func (s Store) Load(n int) ([]byte, error) {
	f, err := os.Open(s.path(n))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	blob, err := io.ReadAll(io.LimitReader(f, 32+MaxSymbols*4+1))
	if err != nil {
		return nil, err
	}
	if len(blob) < 32 {
		return nil, ErrDamaged
	}
	sum := sha256.Sum256(blob[32:])
	if !bytes.Equal(sum[:], blob[:32]) {
		return nil, ErrDamaged
	}
	return blob[32:], nil
}

func (s Store) Discard(n int) { os.Remove(s.path(n)) }
