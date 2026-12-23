// Package config loads controller settings from a YAML file (default
// config.yml in the working directory, or $CONFIG), then applies environment
// overrides. Every value has a default, so the file may be absent or partial.
// Unknown keys are errors, so a typo cannot silently fall back to a default.
//
// The MQTT password is never read from the file: set MQTT_PASSWORD.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"miniclimate/internal/control"
)

type Config struct {
	MQTT     MQTT           `yaml:"mqtt" json:"mqtt"`
	HTTP     HTTP           `yaml:"http" json:"http"`
	StateDir string         `yaml:"state_dir" json:"state_dir"`
	History  History        `yaml:"history" json:"history"`
	Boards   Boards         `yaml:"boards" json:"boards"`
	Control  control.Params `yaml:"control" json:"control"`

	Password string `yaml:"-" json:"-"` // MQTT_PASSWORD only
	Source   string `yaml:"-" json:"-"` // the file that was loaded, or "" for defaults
}

type MQTT struct {
	Host string `yaml:"host" json:"host"`
	Port int    `yaml:"port" json:"port"`
	User string `yaml:"user" json:"user"`
}

type HTTP struct {
	Port        int      `yaml:"port" json:"port"`
	CORSOrigins []string `yaml:"cors_origins" json:"cors_origins"`
}

type History struct {
	// Delete history older than this; 0 keeps everything.
	Days int `yaml:"days" json:"days"`
}

type Boards struct {
	// Never act on a reading older than this.
	SensorStaleS float64 `yaml:"sensor_stale_s" json:"sensor_stale_s"`
	// How long to wait for a board to acknowledge an IR send.
	SendTimeoutS float64 `yaml:"send_timeout_s" json:"send_timeout_s"`
	// How long a learn waits for a remote button press (the firmware allows 30 s).
	LearnTimeoutS float64 `yaml:"learn_timeout_s" json:"learn_timeout_s"`
}

func Default() Config {
	return Config{
		MQTT:     MQTT{Host: "localhost", Port: 1883, User: "controller"},
		HTTP:     HTTP{Port: 8080, CORSOrigins: []string{}},
		StateDir: "data",
		Boards:   Boards{SensorStaleS: 60, SendTimeoutS: 5, LearnTimeoutS: 15},
		Control:  control.DefaultParams(),
	}
}

// Seconds converts a configured number of seconds.
func Seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

// Load reads the file at $CONFIG, or config.yml if $CONFIG is unset (a
// missing config.yml just means defaults), then the environment.
func Load(getenv func(string) string) (Config, error) {
	c := Default()
	path, explicit := getenv("CONFIG"), true
	if path == "" {
		path, explicit = "config.yml", false
	}
	b, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := Parse(b, &c); err != nil {
			return c, fmt.Errorf("%s: %w", path, err)
		}
		c.Source = path
	case !errors.Is(err, os.ErrNotExist) || explicit:
		return c, err
	}
	if err := c.applyEnv(getenv); err != nil {
		return c, err
	}
	return c, c.Validate()
}

// Parse decodes YAML over c (keeping defaults for absent keys).
func Parse(b []byte, c *Config) error {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(c); err != nil && !errors.Is(err, io.EOF) { // an empty file is fine
		return err
	}
	return nil
}

func (c *Config) applyEnv(getenv func(string) string) error {
	str := map[string]*string{"MQTT_HOST": &c.MQTT.Host, "MQTT_USER": &c.MQTT.User, "STATE_DIR": &c.StateDir}
	for k, p := range str {
		if v := getenv(k); v != "" {
			*p = v
		}
	}
	ints := map[string]*int{"MQTT_PORT": &c.MQTT.Port, "HTTP_PORT": &c.HTTP.Port, "HISTORY_DAYS": &c.History.Days}
	for k, p := range ints {
		if v := getenv(k); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil {
				return fmt.Errorf("%s=%q: not a whole number", k, v)
			}
			*p = n
		}
	}
	if v := getenv("CORS_ORIGINS"); v != "" {
		c.HTTP.CORSOrigins = nil
		for _, o := range strings.Split(v, ",") {
			if o = strings.TrimSpace(o); o != "" {
				c.HTTP.CORSOrigins = append(c.HTTP.CORSOrigins, o)
			}
		}
	}
	c.Password = getenv("MQTT_PASSWORD")
	return nil
}

func (c Config) Validate() error {
	var errs []error
	add := func(ok bool, format string, args ...any) {
		if !ok {
			errs = append(errs, fmt.Errorf(format, args...))
		}
	}
	add(c.Password != "", "MQTT_PASSWORD is required")
	add(c.MQTT.Host != "", "mqtt.host is required")
	add(c.MQTT.Port > 0 && c.MQTT.Port < 65536, "mqtt.port = %d: not a port", c.MQTT.Port)
	add(c.HTTP.Port > 0 && c.HTTP.Port < 65536, "http.port = %d: not a port", c.HTTP.Port)
	add(c.StateDir != "", "state_dir is required")
	add(c.History.Days >= 0, "history.days = %d: use 0 to keep everything", c.History.Days)
	add(c.Boards.SensorStaleS >= 20 && c.Boards.SensorStaleS <= 300,
		"boards.sensor_stale_s = %g: allowed 20 to 300 (boards report every 15 s)", c.Boards.SensorStaleS)
	add(c.Boards.SendTimeoutS >= 2 && c.Boards.SendTimeoutS <= 30,
		"boards.send_timeout_s = %g: allowed 2 to 30", c.Boards.SendTimeoutS)
	add(c.Boards.LearnTimeoutS >= 5 && c.Boards.LearnTimeoutS <= 30,
		"boards.learn_timeout_s = %g: allowed 5 to 30 (the firmware's limit)", c.Boards.LearnTimeoutS)
	if err := c.Control.Validate(); err != nil {
		for _, line := range strings.Split(err.Error(), "\n") { // name the key as written in the file
			errs = append(errs, errors.New("control."+line))
		}
	}
	return errors.Join(errs...)
}
