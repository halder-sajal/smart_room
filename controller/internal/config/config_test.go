package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func write(t *testing.T, body string) string {
	p := filepath.Join(t.TempDir(), "c.yml")
	os.WriteFile(p, []byte(body), 0o644)
	return p
}

// The shipped config.yml documents the defaults; it must stay in sync.
func TestShippedConfigEqualsDefaults(t *testing.T) {
	c, err := Load(env(map[string]string{"CONFIG": "../../config.yml", "MQTT_PASSWORD": "x"}))
	if err != nil {
		t.Fatal(err)
	}
	want := Default()
	want.Password, want.Source = "x", "../../config.yml"
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("config.yml differs from Default():\n got %+v\nwant %+v", c, want)
	}
}

func TestDefaultsWithoutFile(t *testing.T) {
	dir := t.TempDir()
	wd, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(wd)
	c, err := Load(env(map[string]string{"MQTT_PASSWORD": "x"}))
	if err != nil || c.Source != "" || c.Control.Timing.MinCycleS != 300 {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := Load(env(map[string]string{"MQTT_PASSWORD": "x", "CONFIG": "/nope.yml"})); err == nil {
		t.Fatal("an explicitly named missing file must be an error")
	}
}

func TestPartialFileAndEnvOverrides(t *testing.T) {
	p := write(t, "mqtt: {host: broker}\ncontrol:\n  timing: {min_cycle_s: 600, off_verify_s: 900}\n  fan: {speed_c: [23, 25, 27]}\n")
	c, err := Load(env(map[string]string{"CONFIG": p, "MQTT_PASSWORD": "x", "HTTP_PORT": "9000",
		"CORS_ORIGINS": " http://a , http://b ", "MQTT_HOST": "override"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Control.Timing.MinCycleS != 600 || c.Control.Timing.IRGapS != .5 || c.Control.Fan.SpeedC[0] != 23 {
		t.Fatalf("partial file: %+v", c.Control)
	}
	if c.MQTT.Host != "override" || c.HTTP.Port != 9000 || !reflect.DeepEqual(c.HTTP.CORSOrigins, []string{"http://a", "http://b"}) {
		t.Fatalf("env: %+v", c)
	}
}

func TestRejects(t *testing.T) {
	cases := map[string]string{
		"min_cycle":                  "control: {timing: {min_cycle: 600}}\n",  // typo: unknown key
		"control.timing.min_cycle_s": "control: {timing: {min_cycle_s: 60}}\n", // compressor protection
		"learn_timeout_s":            "boards: {learn_timeout_s: 60}\n",        // firmware limit
		"password":                   "mqtt: {password: secret}\n",             // never in the file
		"cannot unmarshal":           "control: {timing: {min_cycle_s: soon}}\n",
	}
	for want, body := range cases {
		_, err := Load(env(map[string]string{"CONFIG": write(t, body), "MQTT_PASSWORD": "x"}))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", want, err)
		}
	}
	if _, err := Load(env(map[string]string{"CONFIG": write(t, "")})); err == nil ||
		!strings.Contains(err.Error(), "MQTT_PASSWORD") {
		t.Fatalf("password required: %v", err)
	}
	if _, err := Load(env(map[string]string{"CONFIG": write(t, ""), "MQTT_PASSWORD": "x", "HISTORY_DAYS": "a week"})); err == nil {
		t.Fatal("bad HISTORY_DAYS accepted")
	}
}
