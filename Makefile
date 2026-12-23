# MiniClimate: one place for the everyday commands. Run `make` for the list.

PIO     ?= $(HOME)/.platformio/penv/bin/pio
PORT    ?=                       # serial port, e.g. PORT=/dev/ttyACM0 (auto-detected if empty)
BAUD    ?= 115200
COMPOSE ?= docker compose
DATA    := controller/data

PIO_PORT     = $(if $(strip $(PORT)),--upload-port $(PORT))
MONITOR_PORT = $(if $(strip $(PORT)),--port $(PORT))

.DEFAULT_GOAL := help
.PHONY: help deploy up down restart status logs web-dev build flash monitor flash-monitor erase \
        test sim clear-data passwd monitor-bg monitor-stop

help: ## Show this list
	@grep -hE '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  make %-14s %s\n", $$1, $$2}'

# ---- Server: broker, controller, web app ----

deploy: ## Build and (re)start broker, controller and web app
	$(COMPOSE) up -d --build
	@echo "App: http://localhost:3000   API: http://localhost:8080/api/"

up: ## Start everything without rebuilding
	$(COMPOSE) up -d

down: ## Stop everything (data is kept)
	$(COMPOSE) down

restart: ## Restart the controller (after editing controller/config.yml)
	$(COMPOSE) restart controller

status: ## Show what is running
	$(COMPOSE) ps

logs: ## Follow the controller log (S=web or S=mosquitto for others)
	$(COMPOSE) logs -f --tail=100 $(or $(S),controller)

web-dev: ## Run the web app in dev mode on :3000 against the running controller
	cd web && npm install && npm run dev

# ---- Board firmware ----

build: ## Build the board firmware
	$(PIO) run

flash: ## Build and flash the board (PORT=/dev/ttyACM0 to pick a port)
	$(PIO) run -t upload $(PIO_PORT)

monitor: ## Open the board's serial log (Ctrl+C to quit)
	$(PIO) device monitor -b $(BAUD) $(MONITOR_PORT) -f time -f esp32_exception_decoder

flash-monitor: ## Flash, then open the serial log
	$(PIO) run -t upload -t monitor $(PIO_PORT)

monitor-bg: ## Serial log in a background tmux session "mc-mon", also written to logs/monitor.log
	@mkdir -p logs
	@if tmux has-session -t mc-mon 2>/dev/null; then echo "mc-mon is already running"; else \
	  tmux new-session -d -s mc-mon -x 200 -y 50 -c "$(CURDIR)" && \
	  tmux pipe-pane -o -t mc-mon 'cat >> "$(CURDIR)/logs/monitor.log"' && \
	  tmux send-keys -t mc-mon '$(PIO) device monitor -b $(BAUD) $(MONITOR_PORT) -f time -f esp32_exception_decoder' Enter && \
	  echo "Started. Watch: tmux attach -t mc-mon (detach: Ctrl+B then D)   Read: tail -f logs/monitor.log"; fi

monitor-stop: ## Stop the background serial log (frees the port for flashing)
	@tmux kill-session -t mc-mon 2>/dev/null && echo "Stopped" || echo "mc-mon was not running"

erase: ## Erase the board's whole flash (asks first)
	@read -p "Erase all flash on the connected board? [y/N] " a && [ "$$a" = y ]
	$(PIO) run -t erase $(PIO_PORT)

# ---- Checks and tools ----

test: ## Run controller tests and the web type check
	cd controller && go vet ./... && go test -race -count=1 ./...
	cd web && npm run typecheck

sim: ## Run a simulated board (ID=fa4eb0a2d001 TEMP=27), Ctrl+C to stop
	cd controller && MQTT_PASSWORD=$$(grep '^BOARD_MQTT_PASSWORD=' ../.env | cut -d= -f2-) \
	  go run ./cmd/fakeboard -id $(or $(ID),fa4eb0a2d001) -temp $(or $(TEMP),27)

clear-data: ## Delete all rooms, devices, learned buttons and history (asks first)
	@echo "This deletes $(DATA)/miniclimate.db (rooms, devices, learned IR buttons, all history)"
	@echo "and the boards' last status kept by the broker. Boards re-appear as new when they reconnect."
	@read -p "Type 'delete' to continue: " a && [ "$$a" = delete ]
	$(COMPOSE) stop controller
	rm -f $(DATA)/miniclimate.db $(DATA)/miniclimate.db-wal $(DATA)/miniclimate.db-shm $(DATA)/.export-*
	@# Clear retained mc/<board>/status and info so removed boards don't come back.
	-$(COMPOSE) exec -T mosquitto mosquitto_sub -u controller \
	  -P "$$(grep '^CONTROLLER_MQTT_PASSWORD=' .env | cut -d= -f2-)" \
	  -t 'mc/+/status' -t 'mc/+/info' --remove-retained --retained-only -W 2 >/dev/null 2>&1
	$(COMPOSE) start controller
	@echo "Cleared. Open the app to start fresh."

passwd: ## Regenerate the broker password file from .env
	. ./.env && docker run --rm -v "$$PWD/broker/config:/c" eclipse-mosquitto:2 sh -c \
	  "touch /c/passwd && mosquitto_passwd -b /c/passwd controller $$CONTROLLER_MQTT_PASSWORD && \
	   mosquitto_passwd -b /c/passwd board $$BOARD_MQTT_PASSWORD && chown 1883:1883 /c/passwd && chmod 0700 /c/passwd"
	$(COMPOSE) restart mosquitto
