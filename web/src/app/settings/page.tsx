"use client";

import { post, type Options } from "@/lib/api";
import { useLive, useResource } from "@/lib/live";
import { useHome } from "@/lib/home";
import { duration } from "@/lib/format";
import { useAction, useToast } from "@/components/Toast";
import { Switch } from "@/components/Controls";
import { IconDownload } from "@/components/Icons";
import { Segmented } from "@/components/Controls";
import { useTheme, type ThemePref } from "@/lib/theme";

type Stats = { schema_version: number; rows: Record<string, number>; bytes: number };

const size = (b: number) => (b > 1e9 ? `${(b / 1e9).toFixed(1)} GB` : b > 1e6 ? `${Math.round(b / 1e6)} MB` : `${Math.max(1, Math.round(b / 1e3))} KB`);
const count = (n: number) => (n >= 1e6 ? `${(n / 1e6).toFixed(1)} million` : n.toLocaleString());

export default function Settings() {
  const home = useHome();
  const { status, refreshStatus } = useLive();
  const stats = useResource<Stats>("/api/history/stats");
  const [run] = useAction();
  const { say } = useToast();
  const cfg = home.config;
  const c = cfg?.control;
  const fan = c?.fan.speed_c ?? [];
  const opts = status?.options;
  const comfort = c?.comfort;
  const theme = useTheme();

  const defs: { key: keyof Options | "enabled"; name: string; text: string }[] = [
    { key: "enabled", name: "Auto control", text: "Turn ACs and fans on and off to hold each room at its target. Starts off after every restart. Manual buttons always work." },
    { key: "adaptive", name: "Learn each AC", text: "Watch how fast each AC cools and how far the room drifts after it stops, and stop a little early to avoid overshooting." },
    { key: "comfort", name: "Adjust for humidity", text: comfort ? `Aim ${Math.abs(comfort.muggy_offset_c ?? 0)} to ${Math.abs(comfort.humid_offset_c ?? 0)}° cooler when the air is muggy (${comfort.muggy_pct}% and up), and ${comfort.dry_offset_c}° warmer when it's dry (under ${comfort.dry_pct}%).` : "Aim a little cooler when the air is muggy, and a little warmer when it's dry." },
    { key: "coordinate", name: "Fans help the AC", text: `Run the room fan while the AC cools and for ${duration(c?.timing.fan_after_cooling_s ?? 300)} after it stops.` },
    { key: "eco", name: "Eco", text: `Run fans one speed slower when the room is within ${c?.fan.eco_near_c ?? 0.25}° of its target.` },
  ];

  const toggle = (key: string, v: boolean) =>
    run(key, async () => {
      if (key === "enabled") await post("/api/control/enabled", { enabled: v });
      else await post("/api/control/options", { [key]: v });
      refreshStatus();
      say("Saved");
    });

  const groups = c && cfg ? [
    { name: "AC cycles", rows: [["Shortest time between on and off", duration(c.timing.min_cycle_s ?? 0)], ["Restarts this far past the target", `${c.band.restart_c}°`], ["Checks for a missed off for", duration(c.timing.off_verify_s ?? 0)]] },
    { name: "Targets", rows: [["Lowest target", `${c.band.target_min_c}°`], ["Highest target", `${c.band.target_max_c}°`], ["Double-checks a sudden jump over", `${c.band.jump_c}°`]] },
    { name: "Fans", rows: [["Speed 1, 2, 3 from", fan.map((t) => `${t}°`).join(" · ")], ["One step faster at humidity", `${c.fan.humid_pct}%`], ["Keeps running after the AC", duration(c.timing.fan_after_cooling_s ?? 0)]] },
    { name: "Boards", rows: [["Ignores readings older than", duration(cfg.boards.sensor_stale_s ?? 0)], ["Waits for a send to confirm", duration(cfg.boards.send_timeout_s ?? 0)], ["Listens for a remote button", duration(cfg.boards.learn_timeout_s ?? 0)]] },
  ] : [];
  const total = stats.data ? Object.values(stats.data.rows).reduce((a, b) => a + b, 0) : null;

  return (
    <div className="page narrow" style={{ gap: 32 }}>
      <h1 className="title">Settings</h1>

      <section aria-labelledby="h-how" className="stack">
        <div>
          <h2 id="h-how" className="h2">How auto control works</h2>
          <p className="hint" style={{ marginTop: 4, fontSize: 15 }}>These apply to every room and take effect on the next 30 second pass.</p>
        </div>
        <div className="card" style={{ display: "flex", flexDirection: "column" }}>
          {defs.map((d, i) => (
            <div key={d.key} className="row" style={{ flexWrap: "nowrap", gap: 24, padding: "22px 24px", borderTop: i ? "1px solid var(--line-2)" : 0 }}>
              <div style={{ flex: 1, minWidth: 0 }}>
                <div id={`opt-${d.key}`} style={{ fontSize: 17, fontWeight: 600 }}>{d.name}</div>
                <p style={{ marginTop: 4, fontSize: 15, lineHeight: 1.45, color: "var(--ink-2)", maxWidth: "62ch" }}>{d.text}</p>
              </div>
              <Switch labelledBy={`opt-${d.key}`} disabled={!status} on={d.key === "enabled" ? !!status?.enabled : !!opts?.[d.key]} onChange={(v) => toggle(d.key, v)} />
            </div>
          ))}
        </div>
      </section>

      <section aria-labelledby="h-file" className="stack">
        <div>
          <h2 id="h-file" className="h2">Timing and limits</h2>
          <p className="hint" style={{ marginTop: 4, fontSize: 15, maxWidth: "66ch" }}>
            Set in <code style={{ fontSize: 14, padding: "1px 6px", borderRadius: 6, background: "var(--well)" }}>config.yml</code> on the controller{cfg?.source ? "" : ", which isn't there yet, so these are the defaults"}. Edit the file and restart the controller to change them.
          </p>
        </div>
        {!c && <div className="skeleton" style={{ height: 200 }} />}
        <div style={{ display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(300px, 1fr))", gap: 16 }}>
          {groups.map((g) => (
            <div key={g.name} className="panel" style={{ padding: "20px 22px", display: "flex", flexDirection: "column", gap: 12 }}>
              <h3 style={{ fontSize: 17, fontWeight: 600 }}>{g.name}</h3>
              <dl style={{ margin: 0, display: "flex", flexDirection: "column", gap: 10 }}>
                {g.rows.map(([k, v]) => (
                  <div key={k} style={{ display: "flex", justifyContent: "space-between", alignItems: "baseline", gap: 16 }}>
                    <dt style={{ fontSize: 15, color: "var(--ink-2)" }}>{k}</dt>
                    <dd className="num" style={{ margin: 0, fontSize: 22, whiteSpace: "nowrap" }}>{v}</dd>
                  </div>
                ))}
              </dl>
            </div>
          ))}
        </div>
      </section>

      <section aria-labelledby="h-look" className="stack">
        <h2 id="h-look" className="h2">Appearance</h2>
        <div className="card row between" style={{ padding: "22px 24px", gap: 16 }}>
          <div>
            <div style={{ fontSize: 17, fontWeight: 600 }}>Theme</div>
            <p className="hint" style={{ marginTop: 4, fontSize: 15 }}>System follows this device's light or dark setting. Saved in this browser.</p>
          </div>
          <Segmented<ThemePref> label="Theme" value={theme.pref} onChange={theme.setPref}
            options={[{ value: "system", label: "System" }, { value: "light", label: "Light" }, { value: "dark", label: "Dark" }]} />
        </div>
      </section>

      <section aria-labelledby="h-data" className="stack">
        <h2 id="h-data" className="h2">Data</h2>
        <div className="card" style={{ display: "flex", flexWrap: "wrap", alignItems: "center", gap: "20px 32px", padding: 24 }}>
          <dl style={{ flex: "1 1 360px", margin: 0, display: "flex", flexWrap: "wrap", gap: 28 }}>
            <Fig k="Database" v={stats.data ? size(stats.data.bytes) : "…"} />
            <Fig k="Rows recorded" v={total === null ? "…" : count(total)} />
            <Fig k="Kept" v={cfg ? (cfg.history.days ? `${cfg.history.days} days` : "Forever") : "…"} />
          </dl>
          <a href="/api/export.db" download="miniclimate.db" className="btn primary" style={{ minHeight: 48, borderRadius: 14 }}><IconDownload />Download database</a>
        </div>
        <p className="hint" style={{ maxWidth: "70ch" }}>The download is a SQLite file with every reading, IR send and change, ready for analysis or training a model.</p>
      </section>
    </div>
  );
}

const Fig = ({ k, v }: { k: string; v: string }) => (
  <div><dt style={{ fontSize: 14, color: "var(--muted)" }}>{k}</dt><dd className="num" style={{ margin: "2px 0 0", fontSize: 30 }}>{v}</dd></div>
);
