package bridge

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// Runs against a real broker when MQTT_TEST_BROKER is set, e.g.
//
//	MQTT_TEST_BROKER=tcp://localhost:1883 MQTT_TEST_USER=controller MQTT_TEST_PASSWORD=... \
//	MQTT_TEST_BOARD_PASSWORD=... go test ./internal/bridge -run Integration
func TestIntegrationWithBroker(t *testing.T) {
	broker := os.Getenv("MQTT_TEST_BROKER")
	if broker == "" {
		t.Skip("MQTT_TEST_BROKER not set")
	}
	const id = "feedc0de0001"
	board := mqtt.NewClient(mqtt.NewClientOptions().AddBroker(broker).SetClientID(id).
		SetUsername("board").SetPassword(os.Getenv("MQTT_TEST_BOARD_PASSWORD")).
		SetWill("mc/"+id+"/status", "offline", 1, true))
	if tok := board.Connect(); !tok.WaitTimeout(5*time.Second) || tok.Error() != nil {
		t.Fatalf("board connect: %v", tok.Error())
	}
	defer board.Disconnect(100)
	board.Subscribe("mc/"+id+"/cmd/#", 1, func(c mqtt.Client, m mqtt.Message) {
		var cmd map[string]any
		json.Unmarshal(m.Payload(), &cmd)
		evt := "evt/ack"
		if strings.HasSuffix(m.Topic(), "/learn") {
			evt = "evt/learned"
		}
		msg, _ := json.Marshal(map[string]any{"id": cmd["id"], "ok": true, "symbols": "AAAA"})
		c.Publish("mc/"+id+"/"+evt, 1, false, msg)
	}).Wait()

	b := Connect(Config{Broker: broker, User: os.Getenv("MQTT_TEST_USER"),
		Password: os.Getenv("MQTT_TEST_PASSWORD"), ClientID: "miniclimate-test"}, func(m string) { t.Log(m) })
	deadline := time.Now().Add(5 * time.Second)
	for !b.Connected() && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond) // subscriptions
	board.Publish("mc/"+id+"/status", 1, true, "online").Wait()
	board.Publish("mc/"+id+"/telemetry", 0, false, `{"ok":true,"t":23.5,"rh":40}`).Wait()
	for !b.Reading(id).Valid && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if r := b.Reading(id); !r.Valid || *r.TempC != 23.5 {
		t.Fatalf("reading over the broker: %+v", r)
	}
	reply, err := b.Request(context.Background(), id, "learn", map[string]any{"timeout_ms": 1000}, 3*time.Second)
	if err != nil || reply["symbols"] != "AAAA" {
		t.Fatalf("request over the broker: %v %v", reply, err)
	}
	b.Forget(id)
}
