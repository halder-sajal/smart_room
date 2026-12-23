// Command fakeboard simulates a MiniClimate board for testing without hardware.
//
//	MQTT_PASSWORD=<board password> fakeboard [-id fa4eb0a2d000] [-temp 27] [-interval 15s]
//
// It publishes status/info/telemetry like the firmware and answers
// learn/send/identify. The first frame it learns acts as "power on" and the
// second as "power off" (with -toggle every send flips the unit). The room
// warms slowly and cools while the simulated unit is on.
package main

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"os"
	"os/signal"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

func frame(seed uint32) string {
	words := []uint32{9000 | 1<<15 | 4500<<16}
	for i := 0; i < 32; i++ {
		space := uint32(560)
		if seed>>i&1 == 1 {
			space = 1690
		}
		words = append(words, 560|1<<15|space<<16)
	}
	words = append(words, 560|1<<15)
	b := make([]byte, 0, 4*len(words))
	for _, w := range words {
		b = binary.LittleEndian.AppendUint32(b, w)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func main() {
	id := flag.String("id", "fa4eb0a2d000", "board id (12 hex digits)")
	temp := flag.Float64("temp", 27, "starting room temperature")
	interval := flag.Duration("interval", 15*time.Second, "telemetry interval")
	toggle := flag.Bool("toggle", false, "every send toggles the unit")
	broker := flag.String("broker", "tcp://localhost:1883", "MQTT broker")
	flag.Parse()
	root := "mc/" + *id

	var mu sync.Mutex
	learned := []string{}
	on := false

	reply := func(c mqtt.Client, evt string, body map[string]any) {
		b, _ := json.Marshal(body)
		c.Publish(root+"/evt/"+evt, 1, false, b)
	}
	handle := func(c mqtt.Client, m mqtt.Message) {
		var body map[string]any
		json.Unmarshal(m.Payload(), &body)
		rid := body["id"]
		switch m.Topic()[len(root)+1:] {
		case "cmd/learn":
			time.Sleep(time.Second)
			sym := frame(rand.Uint32())
			mu.Lock()
			learned = append(learned, sym)
			mu.Unlock()
			reply(c, "learned", map[string]any{"id": rid, "ok": true, "carrier": 38000, "n": 34, "symbols": sym})
		case "cmd/send":
			sym, _ := body["symbols"].(string)
			raw, _ := base64.StdEncoding.DecodeString(sym)
			mu.Lock()
			switch {
			case *toggle:
				on = !on
			case len(learned) > 0 && sym == learned[0]:
				on = true
			case len(learned) > 1 && sym == learned[1]:
				on = false
			}
			state := on
			mu.Unlock()
			log.Printf("IR send %d symbols · unit on=%v", len(raw)/4, state)
			reply(c, "ack", map[string]any{"id": rid, "ok": true})
		case "cmd/identify":
			log.Print("identify")
			reply(c, "ack", map[string]any{"id": rid, "ok": true})
		}
	}

	opts := mqtt.NewClientOptions().AddBroker(*broker).SetClientID(*id).
		SetUsername("board").SetPassword(os.Getenv("MQTT_PASSWORD")).
		SetWill(root+"/status", "offline", 1, true).SetAutoReconnect(true).
		SetConnectRetry(true).SetKeepAlive(30 * time.Second)
	opts.SetOnConnectHandler(func(c mqtt.Client) {
		c.Subscribe(root+"/cmd/#", 1, handle)
		c.Publish(root+"/status", 1, true, "online")
		info, _ := json.Marshal(map[string]any{"fw": "sim", "ip": "127.0.0.1", "rssi": -50, "sensor": "sht40"})
		c.Publish(root+"/info", 1, true, info)
		log.Printf("%s online", *id)
	})
	c := mqtt.NewClient(opts)
	c.Connect()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	start := time.Now()
	tick := time.NewTicker(*interval)
	defer tick.Stop()
	for {
		mu.Lock()
		if on {
			*temp -= .05
		} else {
			*temp += .01
		}
		*temp += rand.Float64()*.02 - .01
		t := *temp
		mu.Unlock()
		msg := fmt.Sprintf(`{"ok":true,"t":%.2f,"rh":55.0,"up":%d}`, t, int(time.Since(start).Seconds()))
		if c.IsConnectionOpen() {
			c.Publish(root+"/telemetry", 0, false, msg)
		}
		select {
		case <-stop:
			// Exit without a clean disconnect so the broker sends the last will,
			// like a board losing power.
			os.Exit(0)
		case <-tick.C:
		}
	}
}
