import type { Command, Device, DeviceView, Role, ThermalEffect } from "./api";

export const deg = (c: number | null | undefined, digits = 1) =>
  c === null || c === undefined || Number.isNaN(c) ? "—" : `${c.toFixed(digits)}°`;

export function duration(s: number): string {
  s = Math.max(0, Math.round(s));
  if (s < 60) return `${s} s`;
  const m = Math.round(s / 60);
  if (m < 60) return `${m} min`;
  const h = Math.floor(m / 60);
  if (h < 48) return `${h} h ${m % 60} m`;
  return `${Math.floor(h / 24)} d ${h % 24} h`;
}

export function ago(ts_ms: number, now = Date.now()): string {
  const s = Math.max(0, (now - ts_ms) / 1000);
  if (s < 45) return "now";
  if (s < 3600) return `${Math.round(s / 60)} min`;
  if (s < 86400) return `${Math.floor(s / 3600)} h`;
  return `${Math.floor(s / 86400)} d`;
}

const dayFmt = new Intl.DateTimeFormat(undefined, { weekday: "short" });
const timeFmt = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit" });
const dateFmt = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short" });

export const clock = (ts: number) => timeFmt.format(ts);
export function when(ts: number, now = Date.now()): string {
  const d = new Date(ts);
  const today = new Date(now);
  if (d.toDateString() === today.toDateString()) return `Today ${clock(ts)}`;
  const y = new Date(now - 86400000);
  if (d.toDateString() === y.toDateString()) return `Yesterday ${clock(ts)}`;
  return `${dateFmt.format(ts)} ${clock(ts)}`;
}
export const weekday = (ts: number) => dayFmt.format(ts);
export const shortDate = (ts: number) => dateFmt.format(ts);

export const effectWords: Record<ThermalEffect, { noun: string; verb: string }> = {
  cools: { noun: "AC", verb: "Cooling" },
  heats: { noun: "Heater", verb: "Heating" },
  circulates: { noun: "Fan", verb: "Running" },
  none: { noun: "Device", verb: "On" },
};

/** One plain line for what a device is doing now, and whether it needs attention. */
export function describe(v: DeviceView | undefined, dev: Device, autoOn: boolean, roomOn: boolean) {
  if (!dev.enabled) return { text: "Turned off in MiniClimate", tone: "muted" as const, on: false };
  if (!v) return { text: "Waiting for the first pass", tone: "muted" as const, on: false };
  const verb = effectWords[dev.thermal_effect].verb;
  const extra = !autoOn ? "auto control off" : !roomOn ? "room paused" : "";
  const join = (...xs: (string | false | undefined)[]) => xs.filter(Boolean).join(" · ");
  if (v.ir_error) return { text: join("Last send failed", v.reason), tone: "warn" as const, on: v.assumed_on };
  if (!v.tracked) {
    const hint = dev.thermal_effect === "circulates" ? "Speed unknown until the next send" : "State unknown · press On or Off once";
    return { text: join(hint, extra), tone: "muted" as const, on: false };
  }

  if (dev.thermal_effect === "circulates") {
    if (v.speed <= 0 && !v.assumed_on) return { text: join("Off", v.reason, extra), tone: "muted" as const, on: false };
    return { text: join(v.speed > 0 ? `Speed ${v.speed}` : "On", v.reason, extra), tone: "on" as const, on: true };
  }
  if (dev.thermal_effect === "none") {
    return { text: v.assumed_on ? "On · manual only" : "Off · manual only", tone: v.assumed_on ? ("on" as const) : ("muted" as const), on: v.assumed_on };
  }
  const states: Record<string, [string, "on" | "muted" | "warn"]> = {
    OFF: ["Off", "muted"],
    STARTING: [`${verb} · just started`, "on"],
    RETRYING: ["No response, sent On again", "warn"],
    WORKING: [`${verb} and working well`, "on"],
    IMPROVING: [`${verb}, slowly`, "on"],
    MONITORING: ["Holding near target", "on"],
    WARNING: [`Not ${verb.toLowerCase()} · check the unit`, "warn"],
    SUSPECT: [`${verb} weakly · check the unit`, "warn"],
    NO_RESPONSE: ["No effect yet", "warn"],
    OPPOSITE: [dev.thermal_effect === "heats" ? "Room getting colder" : "Room getting warmer", "warn"],
    UNVERIFIED: [`${verb} · can't confirm with other units running`, "on"],
    AT_TARGET: ["At target", "on"],
    OFF_SETTLING: ["Off · settling", "muted"],
    OFF_CHECKING: ["Off · checking it really stopped", "muted"],
    OFF_RETRYING: ["Still running, sent Off again", "warn"],
    OFF_WARNING: ["May still be running · check the unit", "warn"],
  };
  const [text, tone] = states[v.verification] ?? [v.assumed_on ? verb : "Off", v.assumed_on ? "on" : "muted"];
  const parts = [text];
  if (v.assumed_on && v.duration_s > 0 && tone !== "warn") parts.push(duration(v.duration_s));
  if (v.assumed_on && v.eta_min > 0 && v.eta_min < 600 && tone !== "warn") parts.push(`about ${Math.round(v.eta_min)} min left`);
  if (!v.assumed_on && v.guard_s > 0 && autoOn && roomOn) parts.push(`can restart in ${duration(v.guard_s)}`);
  const reason = v.reason && !parts.includes(v.reason) && tone !== "warn" ? v.reason : "";
  return { text: join(...parts, reason, extra), tone, on: v.assumed_on };
}

export const roleWords: Record<Role, string> = {
  none: "Not used by auto control",
  power: "Power (toggles on and off)",
  power_on: "On",
  power_off: "Off",
  speed: "Fan speed",
  temp_up: "Temperature up",
  temp_down: "Temperature down",
};

export const roleShort = (c: Command) =>
  c.role === "speed" ? `Speed ${c.level}` : c.role === "none" ? "" : roleWords[c.role].split(" (")[0];

/** Buttons each kind of device needs, as label + role to suggest. */
export function suggested(effect: ThermalEffect): { label: string; role: Role; level?: number; need?: boolean }[] {
  switch (effect) {
    case "circulates":
      return [
        { label: "off", role: "power_off", need: true },
        { label: "speed 1", role: "speed", level: 1, need: true },
        { label: "speed 2", role: "speed", level: 2 },
        { label: "speed 3", role: "speed", level: 3 },
      ];
    case "none":
      return [{ label: "power", role: "none" }];
    default:
      return [
        { label: "on", role: "power_on", need: true },
        { label: "off", role: "power_off", need: true },
      ];
  }
}

export const findRole = (d: Device, role: Role, level = 0) =>
  d.commands.find((c) => c.role === role && (role !== "speed" || c.level === level));

export const titleCase = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
