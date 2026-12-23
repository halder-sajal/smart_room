# MiniClimate

ESP32-C3 boards (`src/`) that read temperature and humidity and learn and send IR. They have no control logic.
A Linux controller (`controller/`, Go) runs the control loop and a JSON API. They talk over MQTT (`docs/mqtt.md`).
The web app (`web/`, Next.js) only talks to that API, described in `docs/api.md`, with live updates over Server-Sent Events.
The OpenAPI spec is served at `/api/openapi.yaml`.
Board wiring: `docs/wiring.md`.

## Everyday commands

`make` lists them all. The common ones:

```sh
make deploy          # build and start broker, controller and web app
make flash-monitor   # flash a board and watch its log (PORT=/dev/ttyACM0 to choose the port)
make logs            # follow the controller log
make clear-data      # delete rooms, devices, learned buttons and history (asks first)
make test            # controller tests and web type check
```

## Run it

```sh
docker compose up -d --build     # app on http://<host>:3000, API on :8080, Mosquitto on :1883
```

Open `http://<host>:3000`. The app is a static build served by nginx, which forwards `/api/` to the controller, so it needs no CORS setup.

`.env` holds the MQTT passwords plus HOST_UID/HOST_GID, and is git-ignored. Mosquitto's `broker/config/passwd` is generated from it:

```sh
source .env
docker run --rm -v "$PWD/broker/config:/c" eclipse-mosquitto:2 sh -c \
  "touch /c/passwd && mosquitto_passwd -b /c/passwd controller $CONTROLLER_MQTT_PASSWORD && \
   mosquitto_passwd -b /c/passwd board $BOARD_MQTT_PASSWORD && chown 1883:1883 /c/passwd && chmod 0700 /c/passwd"
```

Tunables live in `controller/config.yml`. Edit it, then run `docker compose restart controller`. Every value is listed at its default with its allowed range:
- control timing: minimum cycle, off-verification and IR gap,
- the restart band and jump filter,
- the comfort humidity steps and the fan ladder,
- board timeouts, history retention, ports and CORS.

A typo or an out-of-range value stops the controller with a message naming the key.
The 30 s loop interval is fixed. `GET /api/config` shows the values in effect.

To call the API from a browser on another origin (e.g. a Next.js dev server), set `http.cors_origins`, or set `CORS_ORIGINS=http://localhost:3000` in `.env`.

Controller state lives in one SQLite database, `controller/data/miniclimate.db` (`docs/data.md`).
It holds configuration, learned IR frames, learned cycle summaries, and the full history of readings,
decisions and IR sends, kept for inspection and model training.
Download a consistent copy with `curl -o miniclimate.db http://<host>:8080/api/export.db`.
Set `history.days` (or `HISTORY_DAYS` in `.env`) to cap how long history is kept. The default keeps everything.
Auto control always starts off after a restart.

## Flash a board

1. Copy `src/secrets.example.h` to `src/secrets.h`. Fill in Wi-Fi, the broker address and `BOARD_MQTT_PASSWORD`.
2. Unplug the carrier's J1 and remove JP1, then connect the SuperMini's own USB-C port (see `docs/wiring.md`).
3. `~/.platformio/penv/bin/pio run -t upload -t monitor`

The board appears in `GET /api/boards`. Use `POST /api/boards/<id>/identify` to find it: both LEDs alternate for 5 s.
In the app it shows up under Boards as a new board: blink its lights, name it, and add it.
Then add a room for it, add the room's AC or fan, and teach it the remote's buttons.
Each device sends IR through one board. By default that's its room's board.

## Work on the web app

```sh
cd web
npm install
npm run dev              # http://localhost:3000, forwards /api to CONTROLLER_URL (default http://localhost:8080)
npm run gen:api          # regenerate src/lib/api-types.ts after changing the OpenAPI spec
npm run typecheck
```

## Tests

```sh
cd controller
go test -race ./...     # control loop (bit-exact against 40 recorded runs), IR, bridge, model, API
go run ./cmd/fakeboard -id fa4eb0a2d001   # simulated board; needs MQTT_PASSWORD=$BOARD_MQTT_PASSWORD
```

The bridge also has a test against the real broker:

```sh
source .env && MQTT_TEST_BROKER=tcp://localhost:1883 MQTT_TEST_USER=controller \
  MQTT_TEST_PASSWORD=$CONTROLLER_MQTT_PASSWORD MQTT_TEST_BOARD_PASSWORD=$BOARD_MQTT_PASSWORD \
  go test -run Integration ./internal/bridge
```

`controller/tools/oracle/` holds the reference Python control loop. `gen_golden.py` regenerates `testdata/golden/`.
