export function escapeHtml(value) {
  return String(value).replace(/[&<>"']/g, (c) => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
  }[c]));
}

export function duration(seconds) {
  if (seconds < 60) return Math.floor(seconds) + "s";
  const minutes = Math.floor(seconds / 60);
  return minutes < 60 ? minutes + "m" : Math.floor(minutes / 60) + "h " + minutes % 60 + "m";
}

export function deviceName(name) {
  return name.toLowerCase() === "ac" ? "AC" : name;
}

export function deviceSummary(d, active) {
  if (!d?.tracked) return "State unknown";
  if (d.verification === "WARNING") return "Check device";
  if (!d.enabled) return "Disabled";
  if (!active) return "Monitoring paused";
  if (d.verification === "OFF_WARNING") return "Cooling continued after OFF · Check AC";
  if (d.verification === "OFF_RETRYING") return "OFF resent · Checking again in " + duration(d.off_check_s);
  if (d.verification === "OFF_CHECKING") return "Checking for continued cooling · " + duration(d.off_check_s) + " left";
  if (d.verification === "OFF_SETTLING") return d.early_stop ? "Stopped early · Allowing for residual cooling" : "Allowing for residual cooling";
  if (d.observing) return "Measuring after stop";
  if (!d.assumed_on) return d.early_stop ? "Stopped ahead of target" : "Standby";
  if (d.thermal_effect === "circulates") return d.speed ? "Speed " + d.speed + " sent" : "Speed unknown";
  const heating = d.thermal_effect === "heats";
  const state = {
    OPPOSITE: heating ? "Temperature falling · Check heater" : "Temperature rising · Check AC",
    NO_RESPONSE: heating ? "No warming detected yet" : "No cooling detected yet",
    IMPROVING: heating ? "Starting to warm" : "Starting to cool",
    WORKING: d.thermal_effect === "heats" ? "Warming detected" : "Cooling detected",
    STARTING: heating ? "Checking for warming" : "Checking for cooling", RETRYING: "Checking ON retry", AT_TARGET: "Target reached",
    SUSPECT: "Weak response", MONITORING: "Watching trend", UNVERIFIED: "Unverified",
  };
  const eta = d.eta_min && d.eta_min <= 180 ? " · ~" + Math.ceil(d.eta_min) + " min to target" : "";
  return (state[d.verification] || "Unverified") + eta;
}

export function estimate(d) {
  if (!d?.tracked) return "Unknown";
  return (d.assumed_on ? "Est. on" : "Est. off") + " · " + duration(d.duration_s);
}

// Use the original power-state baseline. The rolling graph may include
// readings before startup, and the verification window can reset on retry.
export function sinceStart(d, current) {
  if (!d || current == null || !["cools", "heats"].includes(d.thermal_effect)) return "";
  const baseline = d.assumed_on ? d.start_c : d.off_temp_c;
  if (baseline == null || (!d.assumed_on && !d.verification.startsWith("OFF_"))) return "";
  const start = baseline.toFixed(1);
  const end = current.toFixed(1);
  const delta = Number(end) - Number(start);
  const change = (delta > 0 ? "+" : "") + delta.toFixed(1);
  return `${start}° → ${end}° (${change}°C since ${d.assumed_on ? "start" : "OFF"})`;
}
