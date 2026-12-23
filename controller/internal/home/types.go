// Package home holds the persisted configuration: boards, rooms, devices and
// learned commands. The JSON shape matches settings.json from the Python controller.
package home

// Command roles. Automatic control only acts on these tags, never on labels.
const (
	RoleNone     = "none"
	RolePower    = "power"
	RolePowerOn  = "power_on"
	RolePowerOff = "power_off"
	RoleSpeed    = "speed"
	RoleTempUp   = "temp_up"
	RoleTempDown = "temp_down"
)

// Thermal effects of a device.
const (
	EffectNone       = "none"
	EffectCools      = "cools"
	EffectHeats      = "heats"
	EffectCirculates = "circulates"
)

var Roles = []string{RoleNone, RolePower, RolePowerOn, RolePowerOff, RoleSpeed, RoleTempUp, RoleTempDown}
var Effects = []string{EffectNone, EffectCools, EffectHeats, EffectCirculates}

type Command struct {
	Label   string `json:"label"`
	Frame   int    `json:"frame"`
	Role    string `json:"role"`
	Level   int    `json:"level"`
	Symbols int    `json:"symbols"`
}

type Device struct {
	ID            int       `json:"id"`
	Name          string    `json:"name"`
	Enabled       bool      `json:"enabled"`
	RoomID        int       `json:"room_id"`
	Type          string    `json:"type"`
	Commands      []Command `json:"commands"`
	ThermalEffect string    `json:"thermal_effect"`
	IRBoard       *string   `json:"ir_board"`
	Generation    int       `json:"generation,omitempty"`
}

type Room struct {
	ID           int     `json:"id"`
	Name         string  `json:"name"`
	Enabled      bool    `json:"enabled"`
	TargetC      float64 `json:"target_c"`
	ManualLocked bool    `json:"manual_locked"`
	SensorBoard  *string `json:"sensor_board"`
}

type Board struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Options are the four optional control features. All default to off.
type Options struct {
	Adaptive   bool `json:"adaptive"`
	Comfort    bool `json:"comfort"`
	Coordinate bool `json:"coordinate"`
	Eco        bool `json:"eco"`
}

type Data struct {
	Rooms   []Room   `json:"rooms"`
	Devices []Device `json:"devices"`
	Boards  []Board  `json:"boards"`
	Enabled bool     `json:"enabled"`
	Seq     int      `json:"seq"`
	Options
}

// Reading is one sensor sample. TempC and HumidityPct are nil when unknown.
type Reading struct {
	Valid       bool     `json:"valid"`
	TempC       *float64 `json:"temp_c"`
	HumidityPct *float64 `json:"humidity_pct"`
	AgeS        *int     `json:"age_s,omitempty"`
}

func (d *Data) Clone() *Data {
	c := *d
	c.Rooms = clone(d.Rooms)
	c.Boards = clone(d.Boards)
	c.Devices = clone(d.Devices)
	for i := range c.Devices {
		c.Devices[i].Commands = clone(c.Devices[i].Commands)
	}
	return &c
}

// clone copies a slice; an empty or nil one becomes empty, so it encodes as [].
func clone[T any](s []T) []T { return append(make([]T, 0, len(s)), s...) }

func (d *Data) Room(id int) *Room {
	for i := range d.Rooms {
		if d.Rooms[i].ID == id {
			return &d.Rooms[i]
		}
	}
	return nil
}

func (d *Data) Device(id int) *Device {
	for i := range d.Devices {
		if d.Devices[i].ID == id {
			return &d.Devices[i]
		}
	}
	return nil
}

func (d *Data) Board(id string) *Board {
	for i := range d.Boards {
		if d.Boards[i].ID == id {
			return &d.Boards[i]
		}
	}
	return nil
}

func Ptr[T any](v T) *T { return &v }
