# MiniClimate

Room climate control. ESP32-C3 boards measure temperature and humidity and learn and send IR, with no logic on the chip. A Linux controller runs the control loop. They talk over MQTT.

| Path | What |
|---|---|
| `src/` | Board firmware: ESP-IDF under PlatformIO, plain C. One env: `esp32-c3-devkitc-02` |
| `controller/` | Go controller: control loop, JSON API + SSE, SQLite, MQTT bridge. Tunables in `controller/config.yml` |
| `web/` | Next.js app: static export served by nginx, which forwards `/api/` to the controller |
| `broker/` | Mosquitto config |
| `docs/` | `api.md`, `mqtt.md` (board protocol), `data.md` (database), `wiring.md` (pinout) |

## Commands

Use the Makefile. `make` lists every target.

- `make deploy`: build and start broker, controller and web app. The app is on :3000, the API on :8080.
- `make build` / `make flash`: build or flash the firmware (`PORT=/dev/ttyACM0` to pick a port).
- `make test`: `go vet`, then `go test -race` for every controller package, then the web type check. Run it after every controller or web change.
- `make sim ID=fa4eb0a2d001 TEMP=27`: simulated board for testing without hardware.
- `make clear-data`: deletes the database and the broker's retained board status. It asks the user to type `delete`. Only run it when the user asks.
- `pio` is not on PATH. The Makefile uses `~/.platformio/penv/bin/pio`.

## Reading logs

Never run `make monitor` or `make flash-monitor` from a tool call: they are interactive and block. Capture the board's serial log in tmux instead:

```sh
make monitor-bg                                   # tmux session "mc-mon"; output also appended to logs/monitor.log
tail -n 100 logs/monitor.log                      # read it (or grep it)
tmux capture-pane -p -t mc-mon -S -200            # or read the live pane, last 200 lines
make monitor-stop                                 # stop it
```

- **Flashing:** the serial port can only be open once. Run `make monitor-stop && make flash && make monitor-bg`.
- **Monitor filters:** timestamps (`time`) and crash backtrace decoding (`esp32_exception_decoder`) are on.
- **User watching live:** they can run `tmux attach -t mc-mon` and detach with Ctrl+B then D.
- **Log location:** `logs/` is git-ignored.

Server logs: `docker compose logs --tail=200 controller` (also `web`, `mosquitto`). Don't use `make logs` from a tool call; it follows the log and never returns.

## Rules

- **The PCB is assembled. Pins are fixed** (`src/config.h`, `docs/wiring.md`). Adapt firmware to the board; never suggest rewiring.
- **Secrets stay out of git:** `.env`, `src/secrets.h`, `broker/config/passwd`, `controller/data/`. The MQTT password is env-only, never in `config.yml` or `/api/config`.
- **Don't reword controller activity/log messages.** Golden tests compare them exactly against 40 recorded runs. The web app translates them into plain words in `web/src/lib/words.ts`.
- **API changes:** update `controller/internal/api/openapi.yaml` and `docs/api.md`. Then run `cd web && npm run gen:api` and `npm run typecheck`.
- **Firmware builds with `-Werror`.** Any warning fails the build.
- **Dependencies:** `espressif/mqtt` is pinned to 1.2.0 because the firmware's memory use was audited against it. Re-check the board's `info` `stack`/`max_block` readings after changing it.
- **ESP32-C3 RMT limits:**
  - There is no DMA.
  - Each direction has two 48-word blocks; TX and RX each use `mem_block_symbols = 96`.
  - The idle threshold maxes out at 32767 ticks: 32.7 ms at the 1 µs tick.
- **Commits:** short one-line messages, no Co-Authored-By line.

## Reference

`~/Documents/PlatformIO/Projects/smart_thermostat` is the earlier working ESP-IDF project this was ported from (control loop, IR). Look there for proven behaviour; its `PROGRESS.md` records real-hardware findings. The real AC is a Panasonic CS/CU-PC9MKH: about 220 IR symbols per button press, and fine with the 30 ms capture gap.
