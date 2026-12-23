"use client";

import Link from "next/link";
import { post } from "@/lib/api";
import { useLive, useNow } from "@/lib/live";
import { roomBand, useHome } from "@/lib/home";
import { ago, deg, describe } from "@/lib/format";
import { plain } from "@/lib/words";
import { useAction } from "@/components/Toast";
import { Switch, TargetStepper } from "@/components/Controls";
import { Gauge } from "@/components/Gauge";
import { IconPlus } from "@/components/Icons";

export default function Overview() {
  const home = useHome();
  const { activity, refreshStatus } = useLive();
  const [run] = useAction();
  const now = useNow(15000);
  const auto = home.status?.enabled ?? false;
  const restart = home.config?.control.band.restart_c ?? 0.75;

  const setAuto = (on: boolean) =>
    run("auto", async () => {
      await post("/api/control/enabled", { enabled: on });
      refreshStatus();
    });

  return (
    <div className="page" style={{ flexDirection: "row", flexWrap: "wrap", gap: 32, alignItems: "flex-start" }}>
      <section aria-label="Rooms" style={{ flex: "999 1 640px", minWidth: 0 }} className="stack">
        <header className="head" style={{ alignItems: "center" }}>
          <div className="row" style={{ gap: 16 }}>
            <h1 className="title" style={{ fontSize: 34 }}>Rooms</h1>
            <Link href="/add" className="btn"><IconPlus />Add room</Link>
          </div>
          <div className="row" style={{ gap: 14, padding: "8px 8px 8px 18px", borderRadius: 999, background: auto ? "var(--blue-soft)" : "var(--card)", transition: "background .3s" }}>
            <span id="auto-label" style={{ fontWeight: 500, color: auto ? "var(--blue-dark)" : "var(--ink-2)" }}>
              {auto ? "Auto control on" : "Auto control off"}
            </span>
            <Switch on={auto} onChange={setAuto} labelledBy="auto-label" disabled={!home.status} />
          </div>
        </header>
        {home.status && !auto && (
          <p className="muted" style={{ marginTop: -4, maxWidth: "62ch" }}>
            Auto control starts off after every restart, so nothing is sent until you turn it on. Manual buttons still work.
          </p>
        )}

        {home.error && <div className="dashed warn">{home.error}</div>}
        {home.loading && !home.error && <div className="skeleton" style={{ height: 320 }} />}
        {home.rooms && home.rooms.length === 0 && (
          <div className="empty">
            <h2 className="h2">Add your first room</h2>
            <p className="muted" style={{ maxWidth: "48ch" }}>
              Each room needs a board for its temperature and IR. Plug one in, add it on Boards, then add the room.
            </p>
            <div className="row" style={{ justifyContent: "center" }}>
              <Link href="/boards" className="btn">Go to Boards</Link>
              <Link href="/add" className="btn primary">Add room</Link>
            </div>
          </div>
        )}

        {home.rooms && home.rooms.length > 0 && home.devices && (
          <div className="card" style={{ display: "flex", flexDirection: "column", background: "var(--panel)" }}>
            {home.rooms.map((r, i) => {
              const devs = home.devices!.filter((d) => d.room_id === r.id);
              const t = r.reading.valid ? r.reading.temp_c : null;
              const aim = home.status?.effective_targets[String(r.id)];
              const band = roomBand(devs, restart);
              const descs = devs.map((d) => ({ d, ...describe(home.view(d.id), d, auto, r.enabled) }));
              const running = descs.some((x) => x.on && x.d.thermal_effect !== "circulates" && x.d.thermal_effect !== "none");
              const trail = (home.status?.rooms[String(r.id)]?.history_c ?? []).slice(-6, -1);
              const goal = aim ?? r.target_c;
              const off = t !== null && band !== 0 && (band > 0 ? t > goal + band : t < goal + band);
              const sub = t === null
                ? r.sensor_board ? "No reading from its board" : "No board · choose one in the room"
                : !r.enabled ? "Paused · manual only"
                : running ? `${band < 0 ? "Heating" : "Cooling"} to ${goal.toFixed(1)}°`
                : `Holding near ${goal.toFixed(1)}°`;
              return (
                <article key={r.id} className="room-row" style={{ display: "flex", flexWrap: "wrap", alignItems: "center", gap: "20px 28px", padding: "22px 24px", borderTop: i ? "1px solid var(--line-2)" : 0 }}>
                  <Link href={`/room?id=${r.id}`} style={{ flex: "1 1 150px", minWidth: 140, textDecoration: "none", color: "var(--ink)" }}>
                    <div style={{ fontSize: 18, fontWeight: 600 }}>{r.name}</div>
                    <div style={{ fontSize: 14, marginTop: 2, color: t === null ? "var(--warn)" : "var(--muted)" }}>{sub}</div>
                  </Link>
                  <div className="row" style={{ alignItems: "baseline", flexWrap: "nowrap", minWidth: 150 }}>
                    <span key={t ?? "none"} className="num tick" style={{ fontSize: 52, lineHeight: 1, color: t === null ? "var(--faint)" : "var(--ink)" }}>{deg(t)}</span>
                    {t !== null && r.reading.humidity_pct !== null && <span style={{ fontSize: 15, color: "var(--muted)" }}>{Math.round(r.reading.humidity_pct)}% humidity</span>}
                  </div>
                  <Gauge temp={t} target={goal} band={band} trail={trail} tone={t === null ? "none" : running ? "on" : off ? "warm" : "idle"}
                    note={band ? `${band > 0 ? "restarts above" : "restarts below"} ${(goal + band).toFixed(1)}°` : "no AC or heater"} />
                  <TargetStepper name={r.name} target={r.target_c} aim={aim}
                    onStep={(d) => run(`t${r.id}`, () => post(`/api/rooms/${r.id}/target`, { delta: d }))} />
                  <div style={{ flex: "2 1 220px", minWidth: 200, display: "flex", flexDirection: "column", gap: 8 }}>
                    {descs.length === 0 && <Link href={`/add?room=${r.id}`} style={{ fontWeight: 500 }}>Add an AC or fan</Link>}
                    {descs.map(({ d, text, tone, on }) => (
                      <div key={d.id} className="row" style={{ flexWrap: "nowrap", alignItems: "baseline" }}>
                        <span className={`dot ${tone}${on && auto && r.enabled ? " breathe" : ""}`} style={{ alignSelf: "center" }} />
                        <span style={{ fontWeight: 600, fontSize: 15, whiteSpace: "nowrap" }}>{d.name}</span>
                        <span style={{ fontSize: 14, color: tone === "warn" ? "var(--warn)" : "var(--ink-2)" }}>{text}</span>
                      </div>
                    ))}
                  </div>
                </article>
              );
            })}
          </div>
        )}
      </section>

      <aside aria-label="Activity" style={{ flex: "1 1 280px", minWidth: 260, maxWidth: 380 }} className="stack">
        <h2 className="h2" style={{ fontSize: 20, marginTop: 8 }}>Activity</h2>
        {activity.length === 0 && <p className="muted">Nothing yet. Changes and IR sends show up here as they happen.</p>}
        <ol style={{ listStyle: "none", margin: 0, padding: 0 }}>
          {activity
            .map((e) => ({ ...e, ...plain(e.message, home.rooms ?? [], home.devices ?? []) }))
            .filter((e) => !e.change)
            .slice(0, 12)
            .map((e, i) => (
            <li key={`${e.ts_ms}-${i}`} className={i === 0 ? "arrive" : undefined} style={{ display: "flex", gap: 12, padding: "12px 0", borderBottom: "1px solid var(--line)" }}>
              <span className="tab" style={{ width: 52, flex: "0 0 auto", fontSize: 13, color: "var(--muted)", paddingTop: 2 }}>{ago(e.ts_ms, now)}</span>
              <span style={{ fontSize: 15, lineHeight: 1.4 }}>{e.room ? `${e.room} ${e.text}` : e.text}</span>
            </li>
          ))}
        </ol>
        <Link href="/history" style={{ fontWeight: 500 }}>Open full history</Link>
      </aside>
      <style>{`.room-row{transition:background .2s}.room-row:hover{background:var(--card)}.tick{animation:tick .6s ease-out}@keyframes tick{from{color:var(--blue)}}`}</style>
    </div>
  );
}
