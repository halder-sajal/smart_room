import type { Transmission } from "./api";

/**
 * When a device ran, from its confirmed power sends: on → off spans.
 * A span still open at the end runs to `to` when the device is on now.
 */
export function runSpans(sends: Transmission[], from: number, to: number, onNow: boolean) {
  const rows = sends.filter((s) => s.ok && (s.role === "power_on" || s.role === "power_off" || s.role === "power")).sort((a, b) => a.ts_ms - b.ts_ms);
  const spans: { from: number; to: number }[] = [];
  let start: number | null = null;
  let on: boolean | null = null;
  for (const s of rows) {
    const next: boolean = s.role === "power_on" ? true : s.role === "power_off" ? false : !on;
    if (next && !on) start = s.ts_ms;
    if (!next && on !== false) spans.push({ from: start ?? from, to: s.ts_ms });
    if (!next) start = null;
    on = next;
  }
  if (on && start !== null) spans.push({ from: start, to: onNow ? to : start });
  if (on === null && onNow) spans.push({ from, to });
  return spans.filter((s) => s.to > from);
}
