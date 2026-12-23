# Controller data (SQLite)

Everything the controller keeps is in `controller/data/miniclimate.db`. It runs in WAL mode, so the `-wal` and `-shm` files belong to it.
On the first start, a Python-era `settings.json` (with `learning.json` and `ir<N>.bin`) is imported. The old files are moved to `imported-json/`.

To get a copy for analysis while the controller runs:

```sh
curl -o miniclimate.db http://<host>:8080/api/export.db
```

Don't copy the live file directly. Then open the copy with `sqlite3`, pandas (`pd.read_sql`) or DuckDB.
All timestamps are `ts_ms`, Unix milliseconds (UTC). Booleans are 0/1.

## Configuration

These tables are rewritten whole on each change:

- `settings`
- `boards`
- `rooms`
- `devices`
- `commands`
- `learning`: learned cycle summaries, keyed by `device_id/effect/generation`
- `ir_frames`: raw RMT words and their SHA-256

## History

History is append-only. Rows are queued and written in batches, about once a second.

| Table | One row per | Key columns |
|---|---|---|
| `telemetry` | board message (~15 s) | `board_id, ok, temp_c, humidity_pct, raw` (full JSON payload) |
| `board_status` | online/offline change | `board_id, online` |
| `room_samples` | room per 30 s pass | `temp_c, humidity_pct, age_s, valid, target_c, effective_target_c, room_enabled, control_enabled, checking_jump` |
| `device_samples` | device per 30 s pass | `assumed_on, tracked, speed, verification, reason, rate_c_h, typical_c_h, coast_c, restart_c, eta_min, delta_c, forecast_min, cycles, retries, runtime_s, starts` |
| `transmissions` | IR send attempt | `device_id, board_id, label, role, level, source` (auto/manual), `ok, error, latency_ms, temp_c` |
| `events` | activity entry | `message` |

Join `device_samples` to `room_samples` on `room_id` and `ts_ms`. Both are written in the same pass with the same timestamp.
That gives each device state together with the temperature and target it reacted to.
For example, cooling response per AC start:

```sql
SELECT t.device_id, t.ts_ms, t.temp_c AS start_c,
       (SELECT r.temp_c FROM room_samples r
         WHERE r.room_id = t.room_id AND r.ts_ms BETWEEN t.ts_ms + 590000 AND t.ts_ms + 610000) AS after_10min_c
FROM transmissions t WHERE t.role = 'power_on' AND t.ok = 1;
```

## Size

Expect roughly 150–200 bytes per row. Rows per day:

- each board: 5,760 (telemetry)
- each room: 2,880 (room samples)
- each device: 2,880 (device samples)

A home with 5 boards, 5 rooms and 10 devices adds about 70,000 rows a day, around 12 MB.
Set `HISTORY_DAYS` to cap the size. Configuration is never pruned.

## Schema changes

`PRAGMA user_version` is the schema version. Migrations in `internal/store/store.go` only ever append.
A controller refuses a database newer than its own schema rather than damaging it.
