/**
 * The room's temperature on a fixed scale: the target as a tick, the restart
 * band beside it, the latest readings as a fading trail and the current one
 * as a ring that glides to each new reading.
 */
export function Gauge({ temp, target, band, trail, tone, big, note }: {
  temp: number | null;
  target: number;
  /** Signed: + above the target for cooling, − below for heating, 0 for none. */
  band: number;
  trail: number[];
  tone: "on" | "warm" | "idle" | "none";
  big?: boolean;
  note: string;
}) {
  const lo = 16, hi = 32;
  const pct = (t: number) => `${((Math.max(lo, Math.min(hi, t)) - lo) / (hi - lo)) * 100}%`;
  const color = { on: "var(--blue)", warm: "var(--warn)", idle: "var(--ink-2)", none: "var(--off)" }[tone];
  const h = big ? 48 : 34;
  const mid = h / 2;
  const ring = big ? 24 : 18;
  const bandFrom = band >= 0 ? target : target + band;
  const width = `${(Math.abs(band) / (hi - lo)) * 100}%`;
  return (
    <div style={{ flex: "3 1 260px", minWidth: 220 }}>
      <div style={{ position: "relative", height: h }} aria-hidden="true">
        <div style={{ position: "absolute", left: 0, right: 0, top: mid - (big ? 3 : 2), height: big ? 6 : 4, borderRadius: 3, background: "var(--line)" }} />
        {band !== 0 && <div style={{ position: "absolute", top: mid - (big ? 9 : 6), height: big ? 18 : 12, borderRadius: 9, background: "var(--blue-band)", left: pct(bandFrom), width, transition: "left .6s var(--ease)" }} />}
        <div style={{ position: "absolute", top: mid - (big ? 18 : 11), width: big ? 3 : 2, height: big ? 36 : 22, borderRadius: 1, background: "var(--ink)", left: pct(target), transition: "left .6s var(--ease)" }} />
        {temp !== null &&
          trail.map((t, i) => (
            <div key={i} style={{ position: "absolute", top: mid - 3, width: 6, height: 6, marginLeft: -3, borderRadius: "50%", background: color, opacity: 0.12 + (i * 0.4) / Math.max(1, trail.length), left: pct(t), transition: "left .9s var(--ease)" }} />
          ))}
        <div style={{ position: "absolute", top: mid - ring / 2, width: ring, height: ring, marginLeft: -ring / 2, borderRadius: "50%", background: "var(--card)", border: `${big ? 5 : 4}px solid ${color}`, left: pct(temp ?? target), transition: "left .9s var(--ease), border-color .3s" }} />
      </div>
      <div className="tab" style={{ display: "flex", justifyContent: "space-between", gap: 8, fontSize: big ? 13 : 12, color: "var(--muted)" }}>
        <span>{lo}°</span>
        <span style={{ textAlign: "center" }}>{note}</span>
        <span>{hi}°</span>
      </div>
    </div>
  );
}
