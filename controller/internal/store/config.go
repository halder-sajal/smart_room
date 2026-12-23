package store

import (
	"database/sql"
	"encoding/json"
	"errors"

	"miniclimate/internal/home"
)

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// HasConfig reports whether configuration was ever saved.
func (s *Store) HasConfig() bool {
	_, ok := s.meta("config_saved")
	return ok
}

// LoadConfig reads the configuration. A new database gives an empty one.
func (s *Store) LoadConfig() (*home.Data, error) {
	d := &home.Data{Rooms: []home.Room{}, Devices: []home.Device{}, Boards: []home.Board{}}
	settings, err := s.db.Query("SELECT key, value FROM settings")
	if err != nil {
		return nil, err
	}
	for settings.Next() {
		var k string
		var v sql.NullInt64
		if err := settings.Scan(&k, &v); err != nil {
			settings.Close()
			return nil, err
		}
		on := v.Int64 != 0
		switch k {
		case "seq":
			d.Seq = int(v.Int64)
		case "enabled":
			d.Enabled = on
		case "adaptive":
			d.Adaptive = on
		case "comfort":
			d.Comfort = on
		case "coordinate":
			d.Coordinate = on
		case "eco":
			d.Eco = on
		}
	}
	settings.Close()

	boards, err := s.db.Query("SELECT id, name FROM boards ORDER BY rowid")
	if err != nil {
		return nil, err
	}
	for boards.Next() {
		var b home.Board
		if err := boards.Scan(&b.ID, &b.Name); err != nil {
			boards.Close()
			return nil, err
		}
		d.Boards = append(d.Boards, b)
	}
	boards.Close()

	rooms, err := s.db.Query("SELECT id, name, enabled, target_c, manual_locked, sensor_board FROM rooms ORDER BY pos")
	if err != nil {
		return nil, err
	}
	for rooms.Next() {
		var r home.Room
		var sensor sql.NullString
		if err := rooms.Scan(&r.ID, &r.Name, &r.Enabled, &r.TargetC, &r.ManualLocked, &sensor); err != nil {
			rooms.Close()
			return nil, err
		}
		if sensor.Valid {
			r.SensorBoard = home.Ptr(sensor.String)
		}
		d.Rooms = append(d.Rooms, r)
	}
	rooms.Close()

	devices, err := s.db.Query("SELECT id, name, enabled, room_id, type, thermal_effect, ir_board, generation FROM devices ORDER BY pos")
	if err != nil {
		return nil, err
	}
	index := map[int]int{}
	for devices.Next() {
		dev := home.Device{Commands: []home.Command{}}
		var board sql.NullString
		if err := devices.Scan(&dev.ID, &dev.Name, &dev.Enabled, &dev.RoomID, &dev.Type, &dev.ThermalEffect, &board, &dev.Generation); err != nil {
			devices.Close()
			return nil, err
		}
		if board.Valid {
			dev.IRBoard = home.Ptr(board.String)
		}
		index[dev.ID] = len(d.Devices)
		d.Devices = append(d.Devices, dev)
	}
	devices.Close()

	cmds, err := s.db.Query("SELECT device_id, label, frame, role, level, symbols FROM commands ORDER BY device_id, pos")
	if err != nil {
		return nil, err
	}
	defer cmds.Close()
	for cmds.Next() {
		var id int
		var c home.Command
		if err := cmds.Scan(&id, &c.Label, &c.Frame, &c.Role, &c.Level, &c.Symbols); err != nil {
			return nil, err
		}
		if i, ok := index[id]; ok {
			d.Devices[i].Commands = append(d.Devices[i].Commands, c)
		}
	}
	return d, cmds.Err()
}

// SaveConfig replaces the configuration in one transaction.
func (s *Store) SaveConfig(d *home.Data) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := saveConfig(tx, d); err != nil {
		return err
	}
	return tx.Commit()
}

func saveConfig(tx *sql.Tx, d *home.Data) error {
	for _, t := range []string{"settings", "boards", "rooms", "devices", "commands"} {
		if _, err := tx.Exec("DELETE FROM " + t); err != nil {
			return err
		}
	}
	for k, v := range map[string]int{"seq": d.Seq, "enabled": b2i(d.Enabled), "adaptive": b2i(d.Adaptive),
		"comfort": b2i(d.Comfort), "coordinate": b2i(d.Coordinate), "eco": b2i(d.Eco)} {
		if _, err := tx.Exec("INSERT INTO settings VALUES (?, ?)", k, v); err != nil {
			return err
		}
	}
	for _, b := range d.Boards {
		if _, err := tx.Exec("INSERT INTO boards (id, name) VALUES (?, ?)", b.ID, b.Name); err != nil {
			return err
		}
	}
	for i, r := range d.Rooms {
		if _, err := tx.Exec("INSERT INTO rooms VALUES (?, ?, ?, ?, ?, ?, ?)", r.ID, i, r.Name, b2i(r.Enabled), r.TargetC,
			b2i(r.ManualLocked), r.SensorBoard); err != nil {
			return err
		}
	}
	for i, dev := range d.Devices {
		if _, err := tx.Exec("INSERT INTO devices VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)", dev.ID, i, dev.Name, b2i(dev.Enabled),
			dev.RoomID, dev.Type, dev.ThermalEffect, dev.IRBoard, dev.Generation); err != nil {
			return err
		}
		for j, c := range dev.Commands {
			if _, err := tx.Exec("INSERT INTO commands VALUES (?, ?, ?, ?, ?, ?, ?)", dev.ID, j, c.Label, c.Frame, c.Role,
				c.Level, c.Symbols); err != nil {
				return err
			}
		}
	}
	_, err := tx.Exec(`INSERT INTO meta (key, value) VALUES ('config_saved', '1') ON CONFLICT (key) DO NOTHING`)
	return err
}

// Legacy is the data of a Python-era (file based) state directory.
type Legacy struct {
	Settings []byte               // settings.json
	Learning map[string][]float64 // learning.json rows, may be nil
	Frames   map[int][]byte       // ir<N>.bin payloads, already checksum-verified
}

// Import loads legacy data into an empty database in one transaction.
func (s *Store) Import(l Legacy) error {
	if s.HasConfig() {
		return errors.New("database already has configuration")
	}
	d := &home.Data{}
	if err := json.Unmarshal(l.Settings, d); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := saveConfig(tx, d); err != nil {
		return err
	}
	now := s.nowMS()
	for id, v := range l.Learning {
		if len(v) == 6 {
			if _, err := tx.Exec("INSERT INTO learning VALUES (?, ?, ?, ?, ?, ?, ?, ?)", id, v[0], v[1], v[2], v[3], v[4], v[5], now); err != nil {
				return err
			}
		}
	}
	for n, raw := range l.Frames {
		sum := sha256Sum(raw)
		if _, err := tx.Exec("INSERT INTO ir_frames VALUES (?, ?, ?, ?)", n, sum, raw, now); err != nil {
			return err
		}
	}
	if err := s.setMeta(tx, "imported_ms", itoa(now)); err != nil {
		return err
	}
	return tx.Commit()
}
