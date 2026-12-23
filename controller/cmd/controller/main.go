// Command controller runs the MiniClimate control loop, the MQTT bridge and
// the JSON API (no web UI; the frontend talks to /api/).
//
// Environment: MQTT_HOST, MQTT_PORT, MQTT_USER, MQTT_PASSWORD (required),
// STATE_DIR (default ./data), HTTP_PORT (default 8080), CORS_ORIGINS
// (comma separated browser origins allowed to call the API directly),
// HISTORY_DAYS (delete history older than this; default 0 keeps everything).
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"miniclimate/internal/api"
	"miniclimate/internal/bridge"
	"miniclimate/internal/model"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	password := os.Getenv("MQTT_PASSWORD")
	if password == "" {
		log.Fatal("MQTT_PASSWORD is required")
	}
	dir := env("STATE_DIR", "data")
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
		Broker:   fmt.Sprintf("tcp://%s:%s", env("MQTT_HOST", "localhost"), env("MQTT_PORT", "1883")),
		User:     env("MQTT_USER", "controller"),
		Password: password,
		ClientID: "miniclimate-controller-" + host,
	}, func(msg string) { logf(msg) })

	m, err := model.Open(dir, b, model.RealClock())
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
	b.SetRecorder(m.Store())

	keep := time.Duration(0)
	if v := os.Getenv("HISTORY_DAYS"); v != "" {
		days, err := strconv.Atoi(v)
		if err != nil || days < 0 {
			log.Fatal("HISTORY_DAYS must be a whole number of days (0 keeps everything)")
		}
		keep = time.Duration(days) * 24 * time.Hour
	}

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

	var origins []string
	if v := os.Getenv("CORS_ORIGINS"); v != "" {
		origins = strings.Split(v, ",")
	}
	srv := &http.Server{
		Addr:              ":" + env("HTTP_PORT", "8080"),
		Handler:           api.New(m, origins),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second, // learn waits up to ~20 s
		IdleTimeout:       120 * time.Second,
	}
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
