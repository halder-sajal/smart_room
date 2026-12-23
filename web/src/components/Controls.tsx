"use client";

import Link from "next/link";
import { IconBack } from "./Icons";

export function Switch({ on, onChange, label, labelledBy, disabled }: { on: boolean; onChange: (v: boolean) => void; label?: string; labelledBy?: string; disabled?: boolean }) {
  return (
    <button type="button" role="switch" className="switch" aria-checked={on} aria-label={label} aria-labelledby={labelledBy} disabled={disabled} onClick={() => onChange(!on)}>
      <span />
    </button>
  );
}

export function Segmented<T extends string>({ value, options, onChange, label }: { value: T; options: { value: T; label: string }[]; onChange: (v: T) => void; label: string }) {
  return (
    <div className="seg" role="tablist" aria-label={label}>
      {options.map((o) => (
        <button key={o.value} role="tab" type="button" aria-selected={o.value === value} onClick={() => onChange(o.value)}>
          {o.label}
        </button>
      ))}
    </div>
  );
}

export function Back({ href, children }: { href: string; children: React.ReactNode }) {
  return (
    <Link href={href} className="back">
      <IconBack />
      {children}
    </Link>
  );
}

/** − target + with the comfort-adjusted aim underneath when it differs. */
export function TargetStepper({ target, aim, onStep, size = "normal", name, disabled }: { target: number; aim?: number; onStep: (d: number) => void; size?: "normal" | "big"; name: string; disabled?: boolean }) {
  const big = size === "big";
  const b = { width: big ? 52 : 44, height: big ? 52 : 44, borderRadius: big ? 14 : 12, border: "1px solid var(--border)", background: "var(--card)", fontSize: big ? 26 : 22, lineHeight: 1 } as const;
  const adjusted = aim !== undefined && Math.abs(aim - target) >= 0.05;
  return (
    <div className="row" style={{ gap: big ? 6 : 4, flexWrap: "nowrap" }} role="group" aria-label={`${name} target`}>
      <button type="button" style={b} aria-label="Lower target by 0.5 degrees" onClick={() => onStep(-0.5)} disabled={disabled}>−</button>
      <div style={{ minWidth: big ? 88 : 68, textAlign: "center" }}>
        <div className="num" style={{ fontSize: big ? 36 : 26, lineHeight: 1.1 }} aria-live="polite">{target.toFixed(1)}°</div>
        <div style={{ fontSize: 12, color: "var(--muted)" }}>{adjusted ? `aiming ${aim!.toFixed(1)}°` : "target"}</div>
      </div>
      <button type="button" style={b} aria-label="Raise target by 0.5 degrees" onClick={() => onStep(0.5)} disabled={disabled}>+</button>
    </div>
  );
}
