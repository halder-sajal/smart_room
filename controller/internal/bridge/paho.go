package bridge

import (
	"errors"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

type Config struct {
	Broker   string // e.g. tcp://mosquitto:1883
	User     string
	Password string
	ClientID string
	// StaleAfter: never act on an older reading (default 60 s).
	StaleAfter time.Duration
}

type pahoClient struct{ c mqtt.Client }

func (p pahoClient) Connected() bool { return p.c.IsConnectionOpen() }

func (p pahoClient) Publish(topic string, qos byte, retain bool, payload []byte) error {
	t := p.c.Publish(topic, qos, retain, payload)
	if !t.WaitTimeout(5 * time.Second) {
		return errors.New("publish timed out")
	}
	return t.Error()
}

// Connect starts a paho client that reconnects forever and feeds the bridge.
func Connect(cfg Config, log func(string)) *Bridge {
	b := New(nil, log)
	if cfg.StaleAfter > 0 {
		b.StaleAfter = cfg.StaleAfter
	}
	opts := mqtt.NewClientOptions().
		AddBroker(cfg.Broker).
		SetClientID(cfg.ClientID).
		SetUsername(cfg.User).
		SetPassword(cfg.Password).
		SetCleanSession(true).
		SetKeepAlive(30 * time.Second).
		SetAutoReconnect(true).
		SetConnectRetry(true).
		SetConnectRetryInterval(2 * time.Second).
		SetMaxReconnectInterval(30 * time.Second).
		SetOrderMatters(false)
	opts.SetOnConnectHandler(func(c mqtt.Client) {
		c.SubscribeMultiple(Subscriptions(), func(_ mqtt.Client, m mqtt.Message) { b.Handle(m.Topic(), m.Payload()) })
		b.log("Connected to MQTT broker")
	})
	opts.SetConnectionLostHandler(func(_ mqtt.Client, err error) {
		b.ConnectionLost()
		b.log("MQTT broker disconnected: " + err.Error())
	})
	client := mqtt.NewClient(opts)
	b.client = pahoClient{client}
	client.Connect() // retries in the background
	return b
}
