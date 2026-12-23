"use client";

import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useMemo, useState } from "react";
import { del, post, since, type Device, type DeviceView, type Page, type RoomSample, type Transmission } from "@/lib/api";
import { useLive, useNow, useResource } from "@/lib/live";
import { roomBand, useHome } from "@/lib/home";
import { clock, deg, describe, duration, findRole, roleShort, titleCase, weekday } from "@/lib/format";
import { runSpans } from "@/lib/spans";
import { useAction, useToast } from "@/components/Toast";
import { Back, Segmented, TargetStepper } from "@/components/Controls";
import { Gauge } from "@/components/Gauge";
import { downsample, timeTicks, TimeChart } from "@/components/Chart";

export default function RoomPage() {
  return (
    <Suspense>
      <Room />
    </Suspense>
  );
}

const RANGES = { "6h": 6 * 3600, "24h": 86400, "7d": 7 * 86400 } as const;
type Range = keyof typeof RANGES;

function Room() {
  const id = Number(useSearchParams().get("id"));
  const router = useRouter();
  const home = useHome();
  const { refreshStatus } = useLive();
  const [run, busy] = useAction();
  const { say } = useToast();
  const now = useNow(5000);
  const [range, setRange] = useState<Range>("24h");
  const [picking, setPicking] = useState(false);

  const room = home.rooms?.find((r) => r.id === id);
  const devs = home.devices?.filter((d) => d.room_id === id) ?? [];
  const auto = home.status?.enabled ?? false;

  // Chart data: the room's samples and its sends, for the chosen range.
  const span = RANGES[range];
  const hist = useResource<Page<RoomSample>>(room ? `/api/rooms/${id}/history${since(span)}` : null, [`rooms/${id}`]);
  const sends = useResource<Page<Transmission>>(room ? `/api/transmissions${since(Math.max(span, 86400), 20000)}` : null, ["devices"]);

  if (home.loading) return <div className="page"><div className="skeleton" style={{ height: 480 }} /></div>;
  if (!room) {
    return (
      <div className="page">
        <Back href="/">Rooms</Back>
        <div className="empty"><h1 className="h2">This room no longer exists</h1><Link href="/" className="btn">Back to rooms</Link></div>
      </div>
    );
  }

  const t = room.reading.valid ? room.reading.temp_c : null;
  const aim = home.status?.effective_targets[String(id)];
  const goal = aim ?? room.target_c;
  const restart = home.config?.control.band.restart_c ?? 0.75;
  const band = roomBand(devs, restart);
  const histC = home.status?.rooms[String(id)]?.history_c ?? [];
  const trend = histC.length >= 4 ? histC[histC.length - 1] - histC[Math.max(0, histC.length - 29)] : null;
  const trendMin = Math.round((Math.min(histC.length, 29) - 1) / 2);
  const running = devs.some((d) => home.view(d.id)?.assumed_on && (d.thermal_effect === "cools" || d.thermal_effect === "heats"));
  const free = home.boards?.filter((b) => b.adopted && (b.sensor_for.length === 0 || b.id === room.sensor_board)) ?? [];

  const setRoom = (what: string, body: object, done?: string) =>
    run(what, async () => {
      await post(`/api/rooms/${id}/${what}`, body);
      if (done) say(done);
    });

  return (
    <div className="page">
      <Back href="/">Rooms</Back>
      <header className="head">
        <div>
          <h1 className="title">{room.name}</h1>
          <p className="lede">
            {room.sensor_board
              ? `${home.boardName(room.sensor_board)} board · ${room.reading.valid && room.reading.age_s !== undefined ? `read ${room.reading.age_s} s ago` : "no reading right now"}`
              : "No board · choose one to read the temperature"}
            {" · "}
            <button className="btn quiet small" style={{ minHeight: 32, padding: "0 8px" }} onClick={() => setPicking((p) => !p)}>Change board</button>
          </p>
        </div>
        <div className="row">
          <Link href={`/add?room=${id}`} className="btn primary">Add device</Link>
          <button className={`btn${busy === "enabled" ? " busy" : ""}`} onClick={() => setRoom("enabled", { enabled: !room.enabled }, room.enabled ? "Room paused · manual buttons still work" : "Room resumed")}>
            {room.enabled ? "Pause this room" : "Resume this room"}
          </button>
          <button className={`btn${busy === "manual_locked" ? " busy" : ""}`} onClick={() => setRoom("manual_locked", { locked: !room.manual_locked }, room.manual_locked ? "Manual buttons unlocked" : "Manual buttons locked")}>
            {room.manual_locked ? "Unlock manual buttons" : "Lock manual buttons"}
          </button>
        </div>
      </header>

      {picking && (
        <div className="card pad arrive row" style={{ gap: 16 }}>
          <label className="field" style={{ flex: "1 1 260px" }}>
            Board for this room
            <select className="input" defaultValue={room.sensor_board ?? ""} onChange={(e) => setRoom("sensor", { board: e.target.value || null }, "Board changed").then(() => setPicking(false))}>
              {free.map((b) => <option key={b.id} value={b.id}>{b.name} {b.reading.valid ? `· ${deg(b.reading.temp_c)} now` : b.online ? "" : "· offline"}</option>)}
              <option value="">No board</option>
            </select>
          </label>
          <p className="hint" style={{ flex: "2 1 300px" }}>Only boards that aren't in another room are listed. Devices that send IR from the old board keep using it until you change them.</p>
          {devs.length === 0 && (
            <button className="btn danger" onClick={() => { if (confirm(`Delete ${room.name}?`)) run("delete", async () => { await del(`/api/rooms/${id}`); say("Room deleted"); router.push("/"); }); }}>Delete room</button>
          )}
        </div>
      )}

      {(!room.enabled || room.manual_locked) && (
        <div className="note" role="status">
          {!room.enabled && "Paused: auto control leaves this room alone. Manual buttons still work. "}
          {room.manual_locked && "Manual buttons are locked, so only auto control sends IR here."}
        </div>
      )}

      <section aria-label="Now" className="card" style={{ display: "flex", flexWrap: "wrap", alignItems: "center", gap: "28px 48px", padding: 32, background: "var(--panel)" }}>
        <div className="row" style={{ alignItems: "baseline", gap: 14, flexWrap: "nowrap" }}>
          <span className="num" style={{ fontSize: 112, lineHeight: 0.9, color: t === null ? "var(--faint)" : "var(--ink)" }}>{deg(t)}</span>
          <div style={{ display: "flex", flexDirection: "column", gap: 4, color: "var(--ink-2)" }}>
            {room.reading.humidity_pct !== null && t !== null && <span>{Math.round(room.reading.humidity_pct)}% humidity</span>}
            {trend !== null && t !== null && Math.abs(trend) >= 0.1 && (
              <span style={{ color: trend < 0 ? "var(--blue)" : "var(--warn)", fontWeight: 600 }}>
                {trend < 0 ? "Falling" : "Rising"} {Math.abs(trend).toFixed(1)}° in {trendMin} min
              </span>
            )}
            {trend !== null && t !== null && Math.abs(trend) < 0.1 && <span>Steady</span>}
          </div>
        </div>
        <Gauge big temp={t} target={goal} band={band} trail={histC.slice(-4, -1)} tone={t === null ? "none" : running ? "on" : "idle"}
          note={`Target ${goal.toFixed(1)}°${band ? ` · restarts ${band > 0 ? "above" : "below"} ${(goal + band).toFixed(1)}°` : ""}`} />
        <TargetStepper size="big" name={room.name} target={room.target_c} aim={aim} onStep={(d) => run("t", () => post(`/api/rooms/${id}/target`, { delta: d }))} />
      </section>

      <RoomHistory range={range} setRange={setRange} samples={hist.data?.rows} sends={sends.data?.rows ?? []} devs={devs} views={home.view} now={now} span={span} />

      <section aria-label="Devices" style={{ display: "flex", flexWrap: "wrap", gap: 20 }}>
        {devs.length === 0 && (
          <div className="empty" style={{ flex: 1 }}>
            <h2 className="h2">No devices yet</h2>
            <p className="muted">Add the room's AC or fan, then teach MiniClimate its remote buttons.</p>
            <Link href={`/add?room=${id}`} className="btn primary">Add device</Link>
          </div>
        )}
        {devs.map((d) => (
          <DeviceCard key={d.id} dev={d} view={home.view(d.id)} auto={auto} roomOn={room.enabled} locked={room.manual_locked} after={home.config?.control.timing.fan_after_cooling_s ?? 300}
            coordinate={home.status?.options.coordinate ?? false} onFired={refreshStatus} />
        ))}
      </section>

      <Sends rows={(sends.data?.rows ?? []).filter((s) => s.room_id === id)} devs={devs} />
    </div>
  );
}

function RoomHistory({ range, setRange, samples, sends, devs, views, now, span }: {
  range: Range; setRange: (r: Range) => void; samples?: RoomSample[]; sends: Transmission[]; devs: Device[];
  views: (id: number) => DeviceView | undefined; now: number; span: number;
}) {
  const from = now - span * 1000;
  const data = useMemo(() => {
    const rows = samples ?? [];
    return {
      temp: downsample(rows.map((r) => [r.ts_ms, r.valid ? (r.temp_c ?? null) : null] as [number, number | null])),
      target: downsample(rows.map((r) => [r.ts_ms, r.effective_target_c ?? r.target_c] as [number, number | null]), 200),
    };
  }, [samples]);
  const units = devs.filter((d) => d.thermal_effect === "cools" || d.thermal_effect === "heats");
  const spans = units.flatMap((d) => runSpans(sends.filter((s) => s.device_id === d.id), from, now, views(d.id)?.assumed_on ?? false));
  const fmt = span > 86400 ? weekday : clock;
  return (
    <section aria-labelledby="h-chart" className="stack">
      <div className="row between">
        <h2 id="h-chart" className="h2">Temperature</h2>
        <Segmented label="Range" value={range} onChange={setRange} options={(Object.keys(RANGES) as Range[]).map((r) => ({ value: r, label: r }))} />
      </div>
      <div className="panel" style={{ padding: "20px 20px 12px" }}>
        {!samples && <div className="skeleton" style={{ height: 240 }} />}
        {samples && samples.length === 0 && <p className="muted" style={{ padding: "60px 0", textAlign: "center" }}>No readings in this range yet. They're recorded every 30 seconds.</p>}
        {samples && samples.length > 0 && (
          <TimeChart key={range} from={from} to={now} label={`Room temperature over the last ${range}, with the target and when the ${units[0]?.name ?? "AC"} ran`}
            series={[{ name: "Room", color: "var(--ink)", points: data.temp }]} reference={data.target} spans={spans}
            ticks={timeTicks(from, now, span > 86400 ? 7 : 6, fmt)} />
        )}
        <div className="row" style={{ gap: 20, padding: "6px 0 4px 44px", fontSize: 14, color: "var(--ink-2)" }}>
          <span className="row" style={{ gap: 8 }}><span style={{ width: 18, height: 3, background: "var(--ink)", borderRadius: 2 }} />Room</span>
          <span className="row" style={{ gap: 8 }}><span style={{ width: 18, borderTop: "2px dashed var(--ink)" }} />Target</span>
          {units.length > 0 && <span className="row" style={{ gap: 8 }}><span style={{ width: 14, height: 14, background: "var(--span-strong)", borderRadius: 3 }} />{units.map((u) => u.name).join(" or ")} running</span>}
        </div>
      </div>
    </section>
  );
}

function DeviceCard({ dev, view, auto, roomOn, locked, coordinate, after, onFired }: {
  dev: Device; view?: DeviceView; auto: boolean; roomOn: boolean; locked: boolean; coordinate: boolean; after: number; onFired: () => void;
}) {
  const [run, busy] = useAction();
  const { say } = useToast();
  const [flash, setFlash] = useState<string | null>(null);
  const st = describe(view, dev, auto, roomOn);
  const blocked = locked || !dev.enabled;
  const fire = (label: string, name: string) =>
    run(label, async () => {
      await post(`/api/devices/${dev.id}/fire`, { label });
      setFlash(label);
      setTimeout(() => setFlash(null), 700);
      say(`Sent ${name} to ${dev.name}`);
      onFired();
    });
  const btn = (label: string, name: string, extra = "") => (
    <button key={label} className={`btn${busy === label ? " busy" : ""}${flash === label ? " sent" : ""}${extra}`} disabled={blocked} onClick={() => fire(label, name)} style={{ background: "var(--panel)" }}>{name}</button>
  );
  const unit = dev.thermal_effect === "cools" || dev.thermal_effect === "heats";
  const on = findRole(dev, "power_on"), off = findRole(dev, "power_off"), power = findRole(dev, "power");
  const used = new Set([on, off, power].filter(Boolean).map((c) => c!.label));
  const speeds = [1, 2, 3].map((l) => findRole(dev, "speed", l));
  if (dev.thermal_effect === "circulates") speeds.forEach((c) => c && used.add(c.label));
  const others = dev.commands.filter((c) => !used.has(c.label));

  return (
    <article className="card" style={{ flex: "1 1 440px", minWidth: 300, padding: 26, display: "flex", flexDirection: "column", gap: 20 }}>
      <div className="row" style={{ gap: 14, flexWrap: "nowrap" }}>
        <span className={`dot ${st.tone}${st.on && auto && roomOn ? " breathe" : ""}`} style={{ width: 14, height: 14 }} />
        <div style={{ flex: 1, minWidth: 0 }}>
          <h3 className="h3" style={{ fontSize: 20 }}>{dev.name}</h3>
          <div style={{ fontSize: 15, fontWeight: 500, color: st.tone === "warn" ? "var(--warn)" : st.tone === "on" ? "var(--blue)" : "var(--ink-2)" }}>{st.text}</div>
        </div>
        <Link href={`/device?id=${dev.id}`} style={{ fontWeight: 500, minHeight: 44, display: "inline-flex", alignItems: "center", whiteSpace: "nowrap" }}>Buttons and settings</Link>
      </div>

      {unit && view && view.tracked && (
        <dl style={{ margin: 0, display: "grid", gridTemplateColumns: "repeat(3, minmax(0, 1fr))", gap: 16 }}>
          <Stat k={view.assumed_on ? "Running for" : "Off for"} v={duration(view.duration_s)} />
          <Stat k={dev.thermal_effect === "heats" ? "Heating at" : "Cooling at"} v={view.rate_c_h > 0 ? `${view.rate_c_h.toFixed(1)}°/h` : view.typical_c_h > 0 ? `~${view.typical_c_h.toFixed(1)}°/h` : "—"} />
          <Stat k="At target in" v={view.assumed_on && view.eta_min > 0 ? `~${Math.round(view.eta_min)} min` : "—"} />
        </dl>
      )}
      {unit && view && view.cycles > 0 && (
        <p style={{ fontSize: 15, lineHeight: 1.5, color: "var(--ink-2)", maxWidth: "60ch" }}>
          Learned from {view.cycles} cycle{view.cycles === 1 ? "" : "s"}
          {view.coast_c > 0.05 ? `: the room keeps ${dev.thermal_effect === "heats" ? "warming" : "cooling"} about ${view.coast_c.toFixed(1)}° after it stops, so it stops a little early.` : "."}
        </p>
      )}
      {dev.thermal_effect === "circulates" && (
        <>
          <div role="group" aria-label={`${dev.name} speed`} style={{ display: "flex", gap: 8 }}>
            {[(off ?? power) && { c: (off ?? power)!, name: "Off", lvl: 0 }, ...speeds.map((c, i) => c && { c, name: String(i + 1), lvl: i + 1 })].filter(Boolean).map((x) => {
              const { c, name, lvl } = x as { c: { label: string }; name: string; lvl: number };
              const sel = !!view?.tracked && view.speed === lvl && (lvl > 0 || !view.assumed_on);
              return (
                <button key={c.label} aria-pressed={sel} disabled={blocked} onClick={() => fire(c.label, lvl ? `speed ${lvl}` : "Off")}
                  className={busy === c.label ? "btn busy" : "btn"}
                  style={{ flex: 1, minHeight: 56, borderRadius: 14, fontSize: 16, background: sel ? "var(--blue)" : "var(--panel)", color: sel ? "var(--on-blue)" : "var(--ink)", borderColor: sel ? "var(--blue)" : "var(--border)" }}>
                  {name}
                </button>
              );
            })}
          </div>
          <p style={{ fontSize: 15, lineHeight: 1.5, color: "var(--ink-2)", maxWidth: "60ch" }}>
            {coordinate ? `Helps the AC while it cools, then keeps circulating for ${duration(after)} after it stops.` : "Speed follows the room temperature and humidity."}
          </p>
        </>
      )}

      {dev.commands.length === 0 ? (
        <Link href={`/device?id=${dev.id}`} className="btn primary" style={{ alignSelf: "flex-start" }}>Teach its buttons</Link>
      ) : (
        <div className="row">
          {unit && on && btn(on.label, "On")}
          {unit && off && btn(off.label, "Off")}
          {(unit || dev.thermal_effect === "none") && power && btn(power.label, "Power")}
          {others.map((c) => btn(c.label, titleCase(c.label) + (roleShort(c) && roleShort(c).toLowerCase() !== c.label.toLowerCase() ? ` (${roleShort(c)})` : "")))}
          {view && view.tracked && (unit || dev.thermal_effect === "none") && (
            <button className={`btn quiet${busy === "state" ? " busy" : ""}`} onClick={() => run("state", async () => { await post(`/api/devices/${dev.id}/state`, { on: !view.assumed_on }); say(`Noted: ${dev.name} is ${view.assumed_on ? "off" : "on"}`); onFired(); })}>
              It's actually {view.assumed_on ? "off" : "on"}
            </button>
          )}
        </div>
      )}
      {blocked && dev.commands.length > 0 && <p className="hint">{!dev.enabled ? "This device is turned off in MiniClimate." : "Manual buttons are locked for this room."}</p>}
    </article>
  );
}

const Stat = ({ k, v }: { k: string; v: string }) => (
  <div><dt style={{ fontSize: 13, color: "var(--muted)" }}>{k}</dt><dd className="num" style={{ margin: "2px 0 0", fontSize: 30 }}>{v}</dd></div>
);

function Sends({ rows, devs }: { rows: Transmission[]; devs: Device[] }) {
  const recent = [...rows].sort((a, b) => b.ts_ms - a.ts_ms).slice(0, 8);
  const name = (id: number) => devs.find((d) => d.id === id)?.name ?? "Removed device";
  return (
    <section aria-labelledby="h-sent" className="stack">
      <h2 id="h-sent" className="h2">Recent IR sends</h2>
      {recent.length === 0 ? (
        <p className="muted">Nothing sent in the last day.</p>
      ) : (
        <div className="tablebox">
          <table className="t" style={{ minWidth: 640 }}>
            <thead><tr><th scope="col" style={{ width: "14%" }}>Time</th><th scope="col" style={{ width: "14%" }}>Device</th><th scope="col" style={{ width: "20%" }}>Button</th><th scope="col" style={{ width: "16%" }}>Sent by</th><th scope="col" style={{ width: "22%" }}>Result</th><th scope="col" className="r" style={{ width: "14%" }}>Took</th></tr></thead>
            <tbody>
              {recent.map((s, i) => (
                <tr key={`${s.ts_ms}-${i}`}>
                  <td className="tab">{clock(s.ts_ms)}</td>
                  <td>{name(s.device_id)}</td>
                  <td>{titleCase(s.label)}</td>
                  <td>{s.source === "auto" ? "Auto control" : "You"}</td>
                  <td>{s.ok ? <span style={{ color: "var(--ok)", fontWeight: 600 }}>Confirmed</span> : <span className="warn" style={{ fontWeight: 600 }}>{s.error || "Failed"}</span>}</td>
                  <td className="r tab">{s.latency_ms >= 1000 ? `${(s.latency_ms / 1000).toFixed(1)} s` : `${s.latency_ms} ms`}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}
