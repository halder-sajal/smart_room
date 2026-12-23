"use client";

import { useEffect, useMemo, useState } from "react";
import { api, since, type BoardStatusRow, type EventRow, type Page, type RoomSample, type Transmission } from "@/lib/api";
import { useNow, useResource } from "@/lib/live";
import { useHome } from "@/lib/home";
import { clock, shortDate, titleCase, weekday, when } from "@/lib/format";
import { runSpans } from "@/lib/spans";
import { plain } from "@/lib/words";
import { Segmented } from "@/components/Controls";
import { downsample, TimeChart, timeTicks } from "@/components/Chart";
import { IconDownload } from "@/components/Icons";

const RANGES = { "24h": 86400, "7d": 7 * 86400, "30d": 30 * 86400 } as const;
type Range = keyof typeof RANGES;
const COLORS = ["var(--s1)", "var(--s2)", "var(--s3)", "var(--s4)", "var(--s5)", "var(--s6)"];
type Kind = "all" | "send" | "board" | "change" | "note";

export default function History() {
  const home = useHome();
  const now = useNow(60000);
  const [range, setRange] = useState<Range>("24h");
  const [hidden, setHidden] = useState<Record<number, boolean>>({});
  const [kind, setKind] = useState<Kind>("all");
  const [shown, setShown] = useState(30);
  const span = RANGES[range];
  const from = now - span * 1000;
  const rooms = home.rooms ?? [];
  const roomKey = rooms.map((r) => r.id).join(",");

  // One history page per room for the chart and the in-range figures.
  const [samples, setSamples] = useState<Record<number, RoomSample[]> | null>(null);
  useEffect(() => {
    if (!roomKey) return;
    let live = true;
    setSamples(null);
    const q = since(span);
    Promise.all(roomKey.split(",").map((id) => api<Page<RoomSample>>(`/api/rooms/${id}/history${q}`).then((p) => [Number(id), p.rows] as const)))
      .then((xs) => live && setSamples(Object.fromEntries(xs)), () => live && setSamples({}));
    return () => { live = false; };
  }, [roomKey, span]);

  const sends = useResource<Page<Transmission>>(`/api/transmissions${since(Math.max(span, 7 * 86400))}`, ["devices"]);
  const events = useResource<Page<EventRow>>(`/api/history/events${since(span, 2000)}`, ["rooms", "devices", "control", "boards"]);
  const boardIds = (home.boards ?? []).filter((b) => b.adopted).map((b) => b.id).join(",");
  const [status, setStatus] = useState<(BoardStatusRow & { name: string })[]>([]);
  useEffect(() => {
    if (!boardIds) return;
    const q = since(span, 2000);
    Promise.all(boardIds.split(",").map((id) => api<Page<BoardStatusRow>>(`/api/boards/${id}/status_history${q}`).then((p) => p.rows.map((r) => ({ ...r, name: home.boardName(id) })), () => [])))
      .then((xs) => setStatus(xs.flat()));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [boardIds, span]);

  const series = useMemo(() => rooms.map((r, i) => ({
    id: r.id, name: r.name, color: COLORS[i % COLORS.length],
    points: downsample((samples?.[r.id] ?? []).map((s) => [s.ts_ms, s.valid ? (s.temp_c ?? null) : null] as [number, number | null]), 500),
  })), [rooms, samples]);

  const devs = home.devices ?? [];
  const units = devs.filter((d) => d.thermal_effect === "cools" || d.thermal_effect === "heats");
  const allSends = sends.data?.rows ?? [];
  const weekFrom = now - 7 * 86400000;
  const spans = units.flatMap((d) => runSpans(allSends.filter((s) => s.device_id === d.id), weekFrom, now, home.view(d.id)?.assumed_on ?? false));

  // Running hours per day for the last 7 days, all units together.
  const days = Array.from({ length: 7 }, (_, i) => {
    const start = new Date(now); start.setHours(0, 0, 0, 0); start.setDate(start.getDate() - (6 - i));
    const a = start.getTime(), b = a + 86400000;
    const ms = spans.reduce((t, s) => t + Math.max(0, Math.min(b, s.to) - Math.max(a, s.from)), 0);
    return { label: i === 6 ? "Today" : weekday(a), hours: ms / 3600000, today: i === 6 };
  });
  const maxH = Math.max(1, ...days.map((d) => d.hours));

  const inRange = allSends.filter((s) => s.ts_ms >= from);
  const flat = Object.values(samples ?? {}).flat().filter((s) => s.valid && s.temp_c != null && s.room_enabled && s.control_enabled);
  const near = flat.length ? flat.filter((s) => Math.abs(s.temp_c! - (s.effective_target_c ?? s.target_c)) <= 0.5).length / flat.length : null;
  const starts = inRange.filter((s) => s.ok && s.source === "auto" && (s.role === "power_on" || s.role === "power")).length;
  const failed = inRange.filter((s) => !s.ok).length;

  const roomName = (id: number) => rooms.find((r) => r.id === id)?.name ?? "—";
  const devName = (id: number) => devs.find((d) => d.id === id)?.name ?? "Removed device";
  const log = [
    ...inRange.map((s) => ({ ts: s.ts_ms, kind: "send" as const, room: roomName(s.room_id), bad: !s.ok,
      text: `${devName(s.device_id)} ${titleCase(s.label)}, sent by ${s.source === "auto" ? "auto control" : "you"} · ${s.ok ? `confirmed in ${s.latency_ms} ms` : s.error || "failed"}${s.temp_c != null ? ` at ${s.temp_c.toFixed(1)}°` : ""}` })),
    ...status.filter((s) => s.ts_ms >= from).map((s) => ({ ts: s.ts_ms, kind: "board" as const, room: "—", bad: !s.online, text: `${s.name} board ${s.online ? "came online" : "went offline"}` })),
    ...(events.data?.rows ?? []).map((e) => {
      const p = plain(e.message, rooms, devs);
      return { ts: e.ts_ms, kind: p.change ? ("change" as const) : ("note" as const), room: p.room ?? "—", bad: /attention|check|can't|needs|failed/.test(p.text), text: p.text };
    }),
  ].filter((e) => kind === "all" || e.kind === kind).sort((a, b) => b.ts - a.ts);

  const fmt = span > 86400 * 2 ? (span > 8 * 86400 ? shortDate : weekday) : clock;
  const visible = series.filter((s) => !hidden[s.id]);

  return (
    <div className="page">
      <header className="head">
        <div>
          <h1 className="title">History</h1>
          <p className="lede">Every reading and IR send, kept on the controller.</p>
        </div>
        <div className="row" style={{ gap: 12 }}>
          <Segmented label="Range" value={range} onChange={(r) => { setRange(r); setShown(30); }} options={(Object.keys(RANGES) as Range[]).map((r) => ({ value: r, label: r }))} />
          <a href="/api/export.db" download="miniclimate.db" className="btn"><IconDownload />Download database</a>
        </div>
      </header>

      <section aria-labelledby="h-temp" className="card" style={{ padding: "24px 24px 16px", background: "var(--panel)", display: "flex", flexDirection: "column", gap: 16 }}>
        <div className="row between">
          <h2 id="h-temp" className="h2">Room temperatures</h2>
          <div role="group" aria-label="Rooms shown" className="row" style={{ gap: 8 }}>
            {series.map((s) => {
              const on = !hidden[s.id];
              return (
                <button key={s.id} aria-pressed={on} onClick={() => setHidden((h) => ({ ...h, [s.id]: on }))}
                  style={{ minHeight: 40, padding: "0 14px", borderRadius: 999, border: `1px solid ${on ? "var(--border)" : "var(--well)"}`, background: on ? "var(--card)" : "transparent", fontWeight: 500, display: "inline-flex", alignItems: "center", gap: 8, transition: "background .2s" }}>
                  <span style={{ width: 14, height: 4, borderRadius: 2, background: s.color, opacity: on ? 1 : 0.3 }} />{s.name}
                </button>
              );
            })}
          </div>
        </div>
        {!samples && <div className="skeleton" style={{ height: 260 }} />}
        {samples && rooms.length === 0 && <p className="muted" style={{ padding: "60px 0", textAlign: "center" }}>Add a room to start recording.</p>}
        {samples && rooms.length > 0 && (
          <TimeChart key={range + visible.length} from={from} to={now} height={280} label={`Temperature of each shown room over the last ${range}`}
            series={visible.map((s) => ({ name: s.name, color: s.color, points: s.points }))} ticks={timeTicks(from, now, 7, fmt)} />
        )}
      </section>

      <div style={{ display: "flex", flexWrap: "wrap", gap: 24 }}>
        <section aria-labelledby="h-run" className="panel" style={{ flex: "3 1 520px", minWidth: 300, padding: 24, display: "flex", flexDirection: "column", gap: 14 }}>
          <div>
            <h2 id="h-run" className="h2">AC running time per day</h2>
            <p className="hint" style={{ marginTop: 4, fontSize: 15 }}>All {units.length === 1 ? units[0].name : "units"} together, the last 7 days.</p>
          </div>
          <svg viewBox="0 0 600 220" width="100%" role="img" aria-label={`Hours running per day: ${days.map((d) => `${d.label} ${d.hours.toFixed(1)}`).join(", ")}`}>
            {days.map((d, i) => {
              const h = (d.hours / maxH) * 160;
              return (
                <g key={i}>
                  <rect className="grow" x={18 + i * 84} y={190 - h} width={56} height={Math.max(2, h)} rx={8} fill={d.today ? "var(--blue-pale)" : "var(--blue)"} />
                  <text x={46 + i * 84} y={182 - h} fontSize="15" fontWeight="600" fill="var(--ink)" textAnchor="middle">{d.hours < 0.05 ? "0" : d.hours.toFixed(1)} h</text>
                  <text x={46 + i * 84} y={214} fontSize="13" fill="var(--muted)" textAnchor="middle">{d.label}</text>
                </g>
              );
            })}
          </svg>
        </section>
        <section aria-labelledby="h-fig" className="card" style={{ flex: "1 1 260px", minWidth: 240, padding: 24, display: "flex", flexDirection: "column", gap: 18 }}>
          <h2 id="h-fig" className="h2">Last {range}</h2>
          <dl style={{ margin: 0, display: "flex", flexDirection: "column", gap: 16 }}>
            <Fig k="Time within 0.5° of target" v={near === null ? "—" : `${Math.round(near * 100)}%`} />
            <Fig k="AC starts by auto control" v={String(starts)} />
            <Fig k="IR sends that failed" v={String(failed)} warn={failed > 0} />
          </dl>
        </section>
      </div>

      <section aria-labelledby="h-log" className="stack">
        <div className="row between">
          <h2 id="h-log" className="h2">Log</h2>
          <Segmented label="Show" value={kind} onChange={(k) => { setKind(k); setShown(30); }}
            options={[{ value: "all", label: "All" }, { value: "send", label: "IR sends" }, { value: "board", label: "Boards" }, { value: "change", label: "Changes" }, { value: "note", label: "Control" }]} />
        </div>
        {log.length === 0 ? (
          <p className="muted">Nothing in this range.</p>
        ) : (
          <div className="tablebox">
            <table className="t" style={{ minWidth: 680 }}>
              <thead><tr><th scope="col" style={{ width: "18%" }}>When</th><th scope="col" style={{ width: "16%" }}>Room</th><th scope="col" style={{ width: "14%" }}>Kind</th><th scope="col" style={{ width: "52%" }}>What happened</th></tr></thead>
              <tbody>
                {log.slice(0, shown).map((e, i) => (
                  <tr key={`${e.ts}-${i}`}>
                    <td className="tab" style={{ color: "var(--ink-2)" }}>{when(e.ts, now)}</td>
                    <td>{e.room}</td>
                    <td><span className="row" style={{ gap: 8, flexWrap: "nowrap" }}><span className={`dot ${e.bad ? "warn" : e.kind === "send" ? "on" : e.kind === "board" ? "ok" : "muted"}`} style={{ width: 8, height: 8 }} />{{ send: "IR send", board: "Board", change: "Change", note: "Control" }[e.kind]}</span></td>
                    <td style={{ color: e.bad ? "var(--warn)" : undefined }}>{e.text}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {log.length > shown && <button className="btn" style={{ alignSelf: "center" }} onClick={() => setShown((s) => s + 50)}>Show older</button>}
      </section>
      <style>{`.grow{transform-origin:bottom;transform-box:fill-box;animation:grow .7s var(--ease)}@keyframes grow{from{transform:scaleY(0)}}`}</style>
    </div>
  );
}

const Fig = ({ k, v, warn }: { k: string; v: string; warn?: boolean }) => (
  <div><dt style={{ fontSize: 14, color: "var(--muted)" }}>{k}</dt><dd className="num" style={{ margin: "2px 0 0", fontSize: 40, lineHeight: 1, color: warn ? "var(--warn)" : undefined }}>{v}</dd></div>
);
