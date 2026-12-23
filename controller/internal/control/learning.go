package control

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"

	"miniclimate/internal/home"
)

// Learning persistence: only bounded summaries are saved, never an actuator
// state or a timer. Port of learning.py.

const (
	learningVersion  = 1
	learningMaxBytes = 4 << 20
	writeInterval    = 1800
)

// Upper bounds for cycles, rate, coast, run_s, rest_s, rebound.
var learnLimits = [6]float64{1000000, 60.01, .25, 86400, 86400, 60}

// Identity changes when a device's effect or learning generation changes, so
// a reset or a re-tag never reloads old values.
func Identity(d *home.Device) string {
	return fmt.Sprintf("%d/%s/%d", d.ID, d.ThermalEffect, d.Generation)
}

func (l Learned) row() []float64 {
	return []float64{float64(l.Cycles), l.Rate, l.Coast, l.RunS, l.RestS, l.Rebound}
}

// LearningBackend persists rows of [cycles, rate, coast, run_s, rest_s, rebound]
// keyed by Identity. Load returns an error wrapping os.ErrNotExist when nothing
// was ever saved.
type LearningBackend interface {
	LoadLearning() (map[string][]float64, error)
	SaveLearning(rows map[string][]float64) error
}

// StateOf returns the state for a device, taking whatever lock guards it.
type StateOf func(d *home.Device, f func(s *State))

type LearningStore struct {
	backend   LearningBackend
	log       func(string)
	nextWrite float64
	previous  map[string][]float64
}

// LoadLearning restores saved summaries into the states of the given devices.
func LoadLearning(backend LearningBackend, data *home.Data, stateOf StateOf, log func(string)) *LearningStore {
	st := &LearningStore{backend: backend, log: log, previous: map[string][]float64{}}
	rows, err := backend.LoadLearning()
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log("Learning unavailable · using defaults")
		}
	} else {
		for i := range data.Devices {
			d := &data.Devices[i]
			if l, ok := parseRow(rows[Identity(d)]); ok {
				stateOf(d, func(s *State) { s.Learned = l })
			}
		}
	}
	st.previous = st.snapshot(data, stateOf)
	return st
}

func parseRow(nums []float64) (Learned, bool) {
	if len(nums) != len(learnLimits) {
		return Learned{}, false
	}
	for i, f := range nums {
		if !(f >= 0 && f <= learnLimits[i]) { // also rejects NaN
			return Learned{}, false
		}
	}
	// cycles must be an integer, as in the Python store.
	if nums[0] != float64(int(nums[0])) {
		return Learned{}, false
	}
	return Learned{Cycles: int(nums[0]), Rate: nums[1], Coast: nums[2], RunS: nums[3], RestS: nums[4], Rebound: nums[5]}, true
}

func (st *LearningStore) snapshot(data *home.Data, stateOf StateOf) map[string][]float64 {
	rows := map[string][]float64{}
	for i := range data.Devices {
		d := &data.Devices[i]
		key := Identity(d)
		stateOf(d, func(s *State) {
			// Do not commit provisional cooling cycles before OFF verification.
			if prev, ok := st.previous[key]; s.Check && ok {
				rows[key] = prev
			} else if !s.Check && s.Cycles != 0 {
				rows[key] = s.Learned.row()
			}
		})
	}
	return rows
}

// Update writes changed summaries at most every 30 minutes, unless forced.
func (st *LearningStore) Update(data *home.Data, stateOf StateOf, now float64, force bool) {
	if !force && now < st.nextWrite {
		return
	}
	rows := st.snapshot(data, stateOf)
	if reflect.DeepEqual(rows, st.previous) {
		return
	}
	st.nextWrite = now + writeInterval
	if err := st.backend.SaveLearning(rows); err != nil {
		st.log("Could not save learning · retry in 30 min")
		return
	}
	st.previous = rows
}

// LearningFile is the Python controller's learning.json, kept to import old
// data and as a simple backend for tests.
type LearningFile struct{ Path string }

type learningFile struct {
	Version int                        `json:"version"`
	Rows    map[string]json.RawMessage `json:"rows"`
}

func (f LearningFile) LoadLearning() (map[string][]float64, error) {
	file, err := os.Open(f.Path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, learningMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > learningMaxBytes {
		return nil, fmt.Errorf("learning file too large")
	}
	var payload learningFile
	if err := json.Unmarshal(b, &payload); err != nil {
		return nil, err
	}
	if payload.Version != learningVersion || payload.Rows == nil {
		return nil, fmt.Errorf("unsupported learning file")
	}
	rows := map[string][]float64{}
	for k, raw := range payload.Rows {
		var nums []float64 // a row with a non-number is skipped
		if json.Unmarshal(raw, &nums) == nil {
			rows[k] = nums
		}
	}
	return rows, nil
}

func (f LearningFile) SaveLearning(rows map[string][]float64) error {
	b, err := json.Marshal(map[string]any{"version": learningVersion, "rows": rows})
	if err != nil {
		return err
	}
	return WriteAtomic(f.Path, b)
}

// WriteAtomic replaces path with data via a synced temporary file and rename.
func WriteAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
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
	return os.Rename(tmp.Name(), path)
}
