# MiniClimate

ESP32-C3 boards (`src/`) that read temperature and humidity and learn and send IR. They have no control logic.
A Linux controller (`controller/`) runs the control loop and the web UI. They talk over MQTT (`docs/mqtt.md`).
Board wiring: `docs/wiring.md`.

## Run the broker and controller

```sh
docker compose up -d --build     # Mosquitto on :1883, web UI on http://<host>:8080
```

`.env` holds the MQTT passwords plus HOST_UID/HOST_GID, and is git-ignored. Mosquitto's `broker/config/passwd` is generated from it:

```sh
source .env
docker run --rm -v "$PWD/broker/config:/c" eclipse-mosquitto:2 sh -c \
  "touch /c/passwd && mosquitto_passwd -b /c/passwd controller $CONTROLLER_MQTT_PASSWORD && \
   mosquitto_passwd -b /c/passwd board $BOARD_MQTT_PASSWORD && chown 1883:1883 /c/passwd && chmod 0700 /c/passwd"
```

Controller state (settings, learned IR frames, learned cycle summaries) lives in `controller/data/`.
Auto control always starts off after a restart.

## Flash a board

1. Copy `src/secrets.example.h` to `src/secrets.h`. Fill in Wi-Fi, the broker address and `BOARD_MQTT_PASSWORD`.
2. Unplug the carrier's J1 and remove JP1, then connect the SuperMini's own USB-C port (see `docs/wiring.md`).
3. `~/.platformio/penv/bin/pio run -t upload -t monitor`

The board shows up under **Boards** on the dashboard. Click **Identify** to find it, then **Add** it and pick it as a room's sensor board.
Each device sends IR through one board. By default that's its room's sensor board.

## Tests

```sh
controller/tests/run.sh                                     # control loop, 48 h replay, model
MQTT_PASSWORD=$BOARD_MQTT_PASSWORD python3 controller/tools/fake_board.py   # simulated board (needs paho-mqtt)
```
