"use client";

import { useMemo, useState } from "react";

export type Series = { name: string; color: string; points: [number, number | null][]; dash?: string; width?: number };
export type Span = { from: number; to: number };

const W = 1000, PAD_L = 44, PAD_B = 28;

/** Averages points into at most n buckets so long ranges stay light to draw. */
export function downsample(points: [number, number | null][], n = 400): [number, number | null][] {
  if (points.length <= n) return points;
  const out: [number, number | null][] = [];
  const step = points.length / n;
  for (let i = 0; i < n; i++) {
    const chunk = points.slice(Math.floor(i * step), Math.floor((i + 1) * step));
    const vals = chunk.map((p) => p[1]).filter((v): v is number => v !== null);
    out.push([chunk[Math.floor(chunk.length / 2)][0], vals.length ? vals.reduce((a, b) => a + b, 0) / vals.length : null]);
  }
  return out;
}

/**
 * A time chart: lines with gaps where data is missing, shaded spans (when
 * the AC ran), an optional dashed reference line, and a hover readout.
 */
export function TimeChart({ series, spans = [], from, to, reference, height = 260, label, ticks }: {
  series: Series[];
  spans?: Span[];
  from: number;
  to: number;
  reference?: [number, number | null][];
  height?: number;
  label: string;
  ticks: { at: number; label: string }[];
}) {
  const [hover, setHover] = useState<number | null>(null);
  const H = height, plotH = H - PAD_B;
  const { lo, hi } = useMemo(() => {
    const vals = [...series.flatMap((s) => s.points), ...(reference ?? [])].map((p) => p[1]).filter((v): v is number => v !== null);
    if (!vals.length) return { lo: 20, hi: 30 };
    let a = Math.floor(Math.min(...vals) - 0.5), b = Math.ceil(Math.max(...vals) + 0.5);
    if (b - a < 4) { const m = (a + b) / 2; a = Math.floor(m - 2); b = Math.ceil(m + 2); }
    return { lo: a, hi: b };
  }, [series, reference]);
  const x = (t: number) => PAD_L + ((t - from) / Math.max(1, to - from)) * (W - PAD_L);
  const y = (v: number) => plotH - 6 - ((v - lo) / (hi - lo)) * (plotH - 20);
  const path = (pts: [number, number | null][]) => {
    let d = "", pen = false, last = -Infinity;
    const gap = ((to - from) / pts.length) * 6;
    for (const [t, v] of pts) {
      if (v === null || t - last > Math.max(gap, 5 * 60_000)) pen = false;
      if (v !== null) {
        d += `${pen ? "L" : "M"}${x(t).toFixed(1)} ${y(v).toFixed(1)}`;
        pen = true;
      }
      last = t;
    }
    return d;
  };
  const step = hi - lo > 8 ? 2 : 1;
  const grid: number[] = [];
  for (let v = Math.ceil(lo / step) * step; v <= hi; v += step) grid.push(v);

  const at = hover === null ? null : from + ((hover - PAD_L) / (W - PAD_L)) * (to - from);
  const readout = at === null ? [] : series.map((s) => {
    let best: [number, number | null] | null = null;
    for (const p of s.points) if (!best || Math.abs(p[0] - at) < Math.abs(best[0] - at)) best = p;
    return { name: s.name, color: s.color, v: best && Math.abs(best[0] - at) < (to - from) / 50 ? best[1] : null };
  });

  return (
    <div style={{ position: "relative" }}>
      <svg viewBox={`0 0 ${W} ${H}`} width="100%" role="img" aria-label={label} style={{ display: "block", touchAction: "pan-y" }}
        onPointerMove={(e) => {
          const r = e.currentTarget.getBoundingClientRect();
          const px = ((e.clientX - r.left) / r.width) * W;
          setHover(px >= PAD_L ? px : null);
        }}
        onPointerLeave={() => setHover(null)}>
        {spans.map((s, i) => (
          <rect key={i} x={x(Math.max(from, s.from))} y={0} width={Math.max(3, x(Math.min(to, s.to)) - x(Math.max(from, s.from)))} height={plotH} fill="rgba(31,111,178,.10)" />
        ))}
        {grid.map((v) => (
          <g key={v}>
            <line x1={PAD_L} x2={W} y1={y(v)} y2={y(v)} stroke="var(--well)" />
            <text x={0} y={y(v) + 4} fontSize="13" fill="var(--muted)">{v}°</text>
          </g>
        ))}
        {reference && <path d={path(reference)} fill="none" stroke="var(--ink)" strokeWidth={1.5} strokeDasharray="6 6" />}
        <g className="reveal">
          {series.map((s) => (
            <path key={s.name} d={path(s.points)} fill="none" stroke={s.color} strokeWidth={s.width ?? 2.5} strokeDasharray={s.dash} strokeLinejoin="round" strokeLinecap="round" />
          ))}
        </g>
        {ticks.map((t) => (
          <text key={t.at} x={x(t.at)} y={H - 6} fontSize="13" fill="var(--muted)" textAnchor="middle">{t.label}</text>
        ))}
        {hover !== null && <line x1={hover} x2={hover} y1={0} y2={plotH} stroke="var(--ink-2)" strokeWidth={1} opacity={0.4} />}
      </svg>
      {at !== null && readout.some((r) => r.v !== null) && (
        <div style={{ position: "absolute", top: 4, left: `${(hover! / W) * 100}%`, transform: hover! > W * 0.7 ? "translateX(calc(-100% - 12px))" : "translateX(12px)", background: "var(--ink)", color: "#fff", borderRadius: 10, padding: "8px 12px", fontSize: 13, pointerEvents: "none", whiteSpace: "nowrap" }}>
          <div style={{ opacity: 0.75 }}>{new Date(at).toLocaleString(undefined, { weekday: "short", hour: "2-digit", minute: "2-digit" })}</div>
          {readout.filter((r) => r.v !== null).map((r) => (
            <div key={r.name} className="row" style={{ gap: 6, flexWrap: "nowrap" }}>
              <span style={{ width: 10, height: 3, background: r.color, borderRadius: 2 }} />
              {r.name} <b className="tab">{r.v!.toFixed(1)}°</b>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

/** Evenly spaced time labels across a window. */
export function timeTicks(from: number, to: number, n: number, fmt: (t: number) => string) {
  return Array.from({ length: n }, (_, i) => {
    const at = from + ((i + 0.5) / n) * (to - from);
    return { at, label: fmt(at) };
  });
}
