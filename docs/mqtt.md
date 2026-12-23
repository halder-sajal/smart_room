# MQTT contract

Broker: Mosquitto in `docker-compose.yml`, port 1883, login required (`board` and `controller` users, passwords in `.env`).
Every board topic is under `mc/<board_id>/`, where `board_id` is the board's Wi-Fi MAC in lowercase hex, for example `mc/a0b1c2d3e4f5/telemetry`.

## Board → controller

| Topic | QoS / retain | Payload |
|---|---|---|
| `status` | 1, retained | `online` on connect. The broker publishes `offline` (last will) when the board drops. |
| `info` | 1, retained | `{"fw":"0.1.0","ip":"…","rssi":-55,"sensor":"sht40","heap":…,"min_heap":…,"max_block":…,"reset":"power_on","up":…,"stack":{"ir":…,"sensor":…,"mqtt":…,"event":…,"leds":…}}` on connect and every 5 min. `reset` is the last reset reason (`panic`, `brownout`, `task_wdt`, …). `heap` and `min_heap` are free heap now and at its lowest since boot; `max_block` is the largest single free block (a learned frame needs about 3 KB in one piece). `stack` is the least free stack, in bytes, each task has had since boot (-1 if not running). |
| `telemetry` | 0 | `{"ok":true,"t":24.31,"rh":52.4,"up":1234}` every 15 s. `{"ok":false,"up":…}` if the SHT40 read or CRC failed. |
| `evt/learned` | 1 | `{"id":…,"ok":true,"carrier":38000,"n":67,"symbols":"<base64>"}` or `{"id":…,"ok":false,"err":"timeout"}` |
| `evt/ack` | 1 | `{"id":…,"ok":true}` or `{"id":…,"ok":false,"err":"tx_failed"}` |

## Controller → board

| Topic | QoS | Payload | Reply |
|---|---|---|---|
| `cmd/learn` | 1 | `{"id":"…","timeout_ms":15000}` (1–30 s) | `evt/learned` |
| `cmd/send` | 1 | `{"id":"…","symbols":"<base64>","repeat":1}` (repeat 1–3) | `evt/ack` |
| `cmd/identify` | 1 | `{"id":"…"}`, alternates both LEDs for 5 s | `evt/ack` |

- `id` is required, at most 39 characters. The board remembers its last 8 ids and ignores repeats, so a QoS 1 redelivery never sends an IR frame twice.
- The board handles one job at a time, with up to 2 queued. A full queue replies `err: "busy"`.
- A learn or send job that waited more than 3 s in the queue is dropped with `err: "expired"`. The controller gives up on a send after 5 s, so a late IR send would toggle an appliance without the controller knowing.
- Other `err` values: `bad_request`, `bad_frame`, `too_long`, `no_mem`, `unknown_command`.

## IR frame format

`symbols` is base64 of raw ESP32 RMT symbol words: little-endian `uint32`, at 1 µs per tick, up to 512 words.
Each word is `duration0 | level0 << 15 | duration1 << 16 | level1 << 31`. Level 1 is a mark (carrier on), level 0 a space.
A zero duration is allowed only in the last word. The board adds the 38 kHz carrier at 33 % duty.
The controller stores frames as `ir<N>.bin` (SHA-256 + raw words) in its state directory. Boards store nothing.

## Board LEDs

- Green: fast blink while connecting to Wi-Fi, slow blink while connecting to the broker, solid when online.
- Yellow: solid while waiting for a remote during learn, short flash after each IR send or capture, three blinks on an error (failed send or learn, and every 15 s while the sensor is failing).
- Both alternating: identify.
