// Command controller runs the MiniClimate control loop, the MQTT bridge and
// the JSON API (no web UI; the frontend talks to /api/).
//
// Settings come from config.yml (or the file named by $CONFIG); see
// config.example.yml. MQTT_HOST, MQTT_PORT, MQTT_USER, STATE_DIR, HTTP_PORT,
// CORS_ORIGINS and HISTORY_DAYS override the file. MQTT_PASSWORD is required
// and only read from the environment.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"miniclimate/internal/api"
	"miniclimate/internal/bridge"
	"miniclimate/internal/config"
	"miniclimate/internal/model"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		log.Fatalf("Invalid configuration:\n%v", err)
	}
	if cfg.Source != "" {
		log.Printf("Configuration from %s", cfg.Source)
	} else {
		log.Print("No config.yml · using defaults")
	}
	dir := cfg.StateDir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Fatal(err)
	}

	// Messages logged before the model exists are replayed into its activity list.
	var (
		logMu sync.Mutex
		early []string
		ready *model.Model
	)
	logf := func(msg string) {
		logMu.Lock()
		defer logMu.Unlock()
		if ready != nil {
			ready.Log(msg) // echoed to stdout by the model
		} else {
			log.Print(msg)
			early = append(early, msg)
		}
	}
	host, _ := os.Hostname()
	b := bridge.Connect(bridge.Config{
		Broker:     fmt.Sprintf("tcp://%s:%d", cfg.MQTT.Host, cfg.MQTT.Port),
		User:       cfg.MQTT.User,
		Password:   cfg.Password,
		ClientID:   "miniclimate-controller-" + host,
		StaleAfter: config.Seconds(cfg.Boards.SensorStaleS),
	}, func(msg string) { logf(msg) })

	m, err := model.OpenWith(dir, b, model.RealClock(), model.Settings{
		Params:       cfg.Control,
		SendTimeout:  config.Seconds(cfg.Boards.SendTimeoutS),
		LearnTimeout: config.Seconds(cfg.Boards.LearnTimeoutS),
		SensorStale:  config.Seconds(cfg.Boards.SensorStaleS),
		HistoryDays:  cfg.History.Days,
		Source:       cfg.Source,
	})
	if err != nil {
		log.Fatal(err)
	}
	logMu.Lock()
	for _, msg := range early {
		m.Log(msg)
	}
	m.Echo = func(msg string) { log.Print(msg) }
	ready = m
	logMu.Unlock()
	b.SetRecorder(m.Recorder()) // history + live telemetry

	keep := time.Duration(cfg.History.Days) * 24 * time.Hour

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	loopDone := make(chan struct{})
	go func() { m.Run(ctx); close(loopDone) }()
	if keep > 0 {
		go func() {
			t := time.NewTicker(6 * time.Hour)
			defer t.Stop()
			for {
				m.Prune(keep)
				select {
				case <-ctx.Done():
					return
				case <-t.C:
				}
			}
		}()
	}

	handler := api.New(m, cfg.HTTP.CORSOrigins)
	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.HTTP.Port),
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second, // learn waits up to ~35 s
		IdleTimeout:       120 * time.Second,
	}
	srv.RegisterOnShutdown(m.Live().CloseAll) // end open event streams
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shut)
	}()
	log.Printf("API on %s", srv.Addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-ctx.Done()
	<-loopDone // a pass in progress finishes first
	b.SetRecorder(nil)
	if err := m.Close(); err != nil { // flushes queued history
		log.Print(err)
	}
	log.Print("Stopped")
}
