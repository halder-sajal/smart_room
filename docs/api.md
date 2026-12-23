# Controller HTTP API

The machine-readable spec is `controller/internal/api/openapi.yaml`, served at `GET /api/openapi.yaml`.
The tests require every route the server registers to appear in it.
They also check every response the API tests receive against it, and fail if any operation lacks a tested success response.
To generate frontend types:

```sh
npx openapi-typescript http://<host>:8080/api/openapi.yaml -o src/api.d.ts
```

Everything is JSON under `/api/`. Send POST bodies with `Content-Type: application/json`, at most 4 KiB.

Errors come back as `{"error": "<message for the user>"}`:

- **400**: the request was rejected (validation, manual-locked room or disabled device, IR board offline, a failed manual send).
- **503**: a board timed out, the broker is down, or storage failed.
- **404**: no such route.

Ids: rooms and devices use integers from one shared sequence. Boards use 12 lowercase hex digits (the MAC).

## Reading state

| Method and path | Returns |
|---|---|
| `GET /api/health` | `{"ok": true}` |
| `GET /api/config` | the settings in effect: `{source, interval_s, history, boards, control}`, never the password |
| `GET /api/boards` | `[{id, name, adopted, online, info, reading, sensor_for: [room ids], ir_for: [device ids]}]` |
| `GET /api/rooms` | `[{id, name, enabled, target_c, manual_locked, sensor_board, reading}]` |
| `GET /api/rooms/{id}` | one room |
| `GET /api/devices[?room_id=N]` | `[{id, name, enabled, room_id, type, commands: [{label, frame, role, level, symbols}], thermal_effect, ir_board, generation}]` |
| `GET /api/devices/{id}` | one device |
| `GET /api/sensor?room_id=N` | reading |
| `GET /api/control/enabled` | `{enabled}` |
| `GET /api/control/status` | `{enabled, options, effective_targets: {room id: °C}, rooms: {room id: {history_c, checking_jump}}, interval_s, devices: [per-device view]}` |
| `GET /api/events` | `{events: [{message, ago_s}]}`, newest first |

A reading is `{valid, temp_c, humidity_pct, age_s}`. It is `valid: false` when:

- the board is offline,
- the sensor failed,
- the reading is older than 60 s, or
- the controller has lost the broker.

## Changing state

| Method and path | Body | Returns |
|---|---|---|
| `POST /api/control/enabled` | `{"enabled": bool}` | `{enabled}` |
| `POST /api/control/options` | exactly one of `{"adaptive" \| "comfort" \| "coordinate" \| "eco": bool}` | `{key: bool}` |
| `POST /api/boards/{id}/adopt` | `{"name"}` | board |
| `POST /api/boards/{id}/name` | `{"name"}` | board |
| `POST /api/boards/{id}/identify` | none | `{ok}` |
| `DELETE /api/boards/{id}` | none | `{ok}` |
| `POST /api/rooms` | `{"name", "sensor_board"}` | room (the board must be added and not another room's sensor) |
| `POST /api/rooms/{id}/enabled` | `{"enabled": bool}` | room |
| `POST /api/rooms/{id}/manual_locked` | `{"locked": bool}` | room |
| `POST /api/rooms/{id}/target` | `{"delta": ±0.5 \| ±1}` | room (target is clamped to 10–32 °C) |
| `POST /api/rooms/{id}/sensor` | `{"board": id \| null}` | room |
| `DELETE /api/rooms/{id}` | none | `{ok}` (the room must have no devices) |
| `POST /api/devices` | `{"name", "room_id", "type"?, "ir_board"?, "thermal_effect"?}` | device (`ir_board` defaults to the room's sensor board, and one of them is needed; `thermal_effect` defaults to `none`, manual only) |
| `POST /api/devices/{id}/enabled` | `{"enabled": bool}` | device |
| `POST /api/devices/{id}/ir_board` | `{"board": id \| null}` | device |
| `POST /api/devices/{id}/thermal_effect` | `{"effect": "none" \| "cools" \| "heats" \| "circulates"}` | device (a change resets learning) |
| `POST /api/devices/{id}/reset_learning` | none | device |
| `POST /api/devices/{id}/state` | `{"on": bool}` | `{ok}` (corrects the power estimate and sends no IR) |
| `POST /api/devices/{id}/learn` | `{"label"}` | `{ok}` (see below) |
| `POST /api/devices/{id}/fire` | `{"label"}` | `{ok}` (sends the command now) |
| `POST /api/devices/{id}/commands/{label}/role` | `{"role", "level"?}` | device (`level` 1–3 for `speed`) |
| `DELETE /api/devices/{id}/commands/{label}` | none | device |
| `DELETE /api/devices/{id}` | none | `{ok}` |

Roles are `none`, `power`, `power_on`, `power_off`, `speed`, `temp_up` and `temp_down`.

### Learning a command

The learn request blocks until someone presses the remote button, for up to 15 s.
Use a client timeout of about 25 s.
If the client closes the request (for example, the user cancels the dialog), the capture is thrown away.
"No remote signal received" (400) means nothing was pressed in time.

### Manual controls

These calls fail with "Manual controls locked or paused" when the room is manual-locked or the device is disabled.
Pausing a room (`enabled: false`) stops only automatic control there, so its manual controls still work:

- fire
- learn
- set a command's role
- delete a command

## History

All history is kept by default (`HISTORY_DAYS=0`). Tables and columns are described in `docs/data.md`.
Each endpoint takes `?from=&to=&limit=`:

- `from` and `to` are Unix seconds or RFC 3339. The default is the last 24 h.
- `limit` is 1 to 100000, default 5000.

They return `{from_ms, to_ms, limit, truncated, rows}`, with rows oldest first. `truncated: true` means more rows exist: page with `from`.

| Method and path | Rows |
|---|---|
| `GET /api/rooms/{id}/history` | the room's 30 s samples (reading, target, effective target) |
| `GET /api/devices/{id}/history` | the device's estimated state after each pass |
| `GET /api/devices/{id}/transmissions` | the device's IR sends |
| `GET /api/transmissions` | every IR send |
| `GET /api/boards/{id}/telemetry` | every telemetry message, with the raw payload |
| `GET /api/boards/{id}/status_history` | online/offline transitions |
| `GET /api/history/events` | the activity list |
| `GET /api/history/stats` | `{schema_version, rows: {table: count}, bytes}` |
| `GET /api/export.db` | a consistent copy of the whole database (`application/vnd.sqlite3`) |

## Live updates

`GET /api/stream` is a Server-Sent Events stream. Open it with `new EventSource("/api/stream")`. Each event has a JSON `data` line:

| Event | When | Data |
|---|---|---|
| `hello` | on connect | `{interval_s}` |
| `status` | after every 30 s pass and every manual fire or correction | same as `GET /api/control/status` |
| `activity` | an activity entry | `{message, ts_ms}` |
| `changed` | a resource was modified | `{resource}`, e.g. `rooms/1/target`: refetch it |
| `telemetry` | a board reported (~15 s) | `{board_id, ts_ms, ok, temp_c, humidity_pct}` |
| `board` | a board went online or offline | `{board_id, ts_ms, online}` |

A `: ping` comment comes every 15 s.
If a client falls behind, the server closes its stream rather than slowing others down.
EventSource reconnects after 3 s, so refetch what the page shows on every `open`.
At most 100 streams can be open at once.
