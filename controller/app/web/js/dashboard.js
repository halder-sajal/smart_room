import { api } from "./api.js";
import { icon, iconChevronRight, iconDroplet } from "./icons.js";
import { escapeHtml, deviceName, deviceSummary, duration, estimate, sinceStart } from "./util.js";

const byId = id => document.getElementById(id);
const grid = byId("room-grid");
const auto = byId("auto-control-toggle");
const details = byId("details");
const addRoom = byId("add-room");
const options = [...document.querySelectorAll("[data-option]")];
const more = byId("more");
const add = byId("add-room-btn");
const note = byId("options-note");
for (const input of options) {
  const key = input.dataset.option;
  document.querySelector(".symbol." + key).innerHTML = key === "comfort" ? iconDroplet() :
    icon(key === "coordinate" ? "circulates" : key);
}
let status, rooms, boards = [];
let selected = localStorage.getItem("climate-room");
const adopt = byId("adopt");
let online = false;
let busy = false;
let revision = 0;

function message(text = "") {
  byId("error").hidden = !text;
  byId("error").textContent = text;
}

function trend(values, interval) {
  const chart = byId("chart");
  const change = byId("change");
  change.textContent = "";
  chart.onpointermove = chart.onpointerdown = null;
  if (values.length < 2) {
    chart.textContent = values.length ? "Collecting the next reading…" : "Waiting for sensor history";
    return;
  }
  const diff = values.at(-1) - values[0];
  const minutes = (values.length - 1) * interval / 60;
  change.textContent = (diff > 0 ? "+" : "") + diff.toFixed(1) + "°C · " + minutes + " min";
  const low = Math.min(...values), high = Math.max(...values);
  const span = Math.max(1, Math.ceil((high - low) * 2) / 2);
  const top = (low + high + span) / 2;
  const coords = values.map((v, i) => [i * 600 / (values.length - 1), 6 + 88 * (top - v) / span]);
  const line = coords.map(([x, y]) => x.toFixed(1) + "," + y.toFixed(1)).join(" ");
  chart.innerHTML = `
    <div class="scale">${[top, top - span / 2, top - span].map(v => `<span>${v.toFixed(1)}°</span>`).join("")}</div>
    <svg viewBox="0 0 600 100" preserveAspectRatio="none" aria-hidden="true">
      <defs><linearGradient id="fill" x2="0" y2="1"><stop stop-color="currentColor" stop-opacity=".28"/><stop offset="1" stop-color="currentColor" stop-opacity="0"/></linearGradient></defs>
      <path d="M0 6H600M0 50H600M0 94H600" stroke="var(--border)" fill="none" stroke-dasharray="4 5"/>
      <polygon points="0,100 ${line} 600,100" fill="url(#fill)"/>
      <polyline points="${line}" stroke="currentColor" vector-effect="non-scaling-stroke" stroke-width="2.6" stroke-linejoin="round" fill="none"/>
    </svg>
    <i class="endpoint" style="top:${coords.at(-1)[1]}%"></i>
    <div class="time-axis"><span>${minutes} min ago</span><span>Latest</span></div>
    <div class="probe" hidden><span></span></div>`;
  const probe = chart.querySelector(".probe");
  chart.onpointermove = chart.onpointerdown = event => {
    const rect = chart.getBoundingClientRect();
    const ratio = Math.min(1, Math.max(0, (event.clientX - rect.left) / rect.width));
    const i = Math.round(ratio * (values.length - 1));
    const ago = interval * (values.length - 1 - i);
    probe.style.left = coords[i][0] / 6 + "%";
    probe.firstChild.style.transform = "translateX(-" + coords[i][0] / 6 + "%)";
    probe.firstChild.textContent = values[i].toFixed(2) + "°C · " + (ago ? duration(ago) + " ago" : "Latest");
    probe.hidden = false;
  };
  chart.onpointerleave = () => { probe.hidden = true; };
}

function readingOf(room) {
  const v = room?.reading;
  return v?.valid ? { current: v.temp_c, humidity: v.humidity_pct } : { current: null, humidity: null };
}

function checkingOf(room) {
  return !!status.rooms?.[room?.id]?.checking_jump;
}

function boardName(id) {
  const b = boards.find(b => b.id === id);
  return b ? (b.name || b.id) : id;
}

function climate() {
  const select = byId("climate-room");
  const room = rooms.find(r => String(r.id) === selected) || rooms.find(r => r.sensor_board) || rooms[0];
  select.innerHTML = rooms.map(r => `<option value="${r.id}" ${r === room ? "selected" : ""}>${escapeHtml(r.name)}</option>`).join("") ||
    "<option>No rooms</option>";
  select.disabled = rooms.length < 2;
  const reading = readingOf(room);
  const valid = reading.current != null;
  const checking = checkingOf(room);
  byId("signal").className = valid && !checking ? "live" : "";
  byId("sensor-label").textContent = !room ? "No rooms yet" : !room.sensor_board ? "No sensor board" :
    !valid ? "Sensor unavailable" : checking ? "Checking sudden change" : boardName(room.sensor_board);
  byId("temperature").innerHTML = valid ? `${reading.current.toFixed(1)}<small>°C</small>` : "—";
  byId("humidity").innerHTML = valid && reading.humidity != null ? `${iconDroplet()} ${reading.humidity.toFixed(1)}% humidity` : "Waiting for a reading";
  trend(valid && !checking ? status.rooms?.[room.id]?.history_c || [] : [], status.interval_s);
}

function monitoring(room) {
  return room.enabled && status.enabled && readingOf(room).current != null && !checkingOf(room);
}

function deviceRow(d, room) {
  const warn = ["OPPOSITE", "NO_RESPONSE", "SUSPECT", "WARNING", "OFF_WARNING", "OFF_RETRYING"].includes(d.verification);
  const change = sinceStart(d, checkingOf(room) ? null : readingOf(room).current);
  return `<button class="device-row" data-details="${d.device_id}">
      <span class="symbol ${d.thermal_effect}">${icon(d.thermal_effect)}</span>
      <span class="device-text"><strong>${escapeHtml(deviceName(d.name))}</strong>
        <span class="${warn ? "warn" : ""}">${deviceSummary(d, monitoring(room))}</span>
        ${d.reason ? `<span>${escapeHtml(d.reason)}</span>` : ""}
        ${d.forecast ? `<span>Forecast · ${d.forecast.minutes} min to target</span>` : ""}
        ${change ? `<span class="detail">${change}</span>` : ""}
      </span>
      <span class="state ${warn ? "warn" : d.assumed_on && d.tracked ? "active" : ""}">${estimate(d)}</span>${iconChevronRight()}
    </button>`;
}

function roomCard(room) {
  const list = status.devices.filter(d => d.room_id === room.id);
  const last = status.effective_targets?.[room.id];
  const adjusted = status.options?.comfort && last != null;
  const target = adjusted ? last : room.target_c;
  const reading = readingOf(room);
  const gap = reading.current - target;
  const delta = !room.sensor_board ? "No sensor board" : reading.current == null ? "No reading" : checkingOf(room) ? "Checking reading" : Math.abs(gap) < .05 ? "At target" :
    Math.abs(gap).toFixed(1) + (gap > 0 ? "° above target" : "° below target");
  const name = escapeHtml(room.name);
  return `<article class="card room-card">
    <div class="card-row">
      <h3>${icon("room")}${name}${reading.current != null ? ` <span class="room-reading">${reading.current.toFixed(1)}°C${reading.humidity != null ? " · " + reading.humidity.toFixed(0) + "%" : ""}</span>` : ""}</h3>
      <button class="toggle-btn" data-toggle="${room.id}" aria-label="${room.enabled ? "Pause" : "Resume"} ${name}">${icon(room.enabled ? "pause" : "resume")}${room.enabled ? "Pause" : "Resume"}</button>
    </div>
    <div class="stepper">
      <div><strong>Target temperature</strong>
        <div class="hint">${room.enabled ? delta : "Room paused"}</div>
        ${room.enabled && adjusted ? `<div class="effective">Last check · ${last}°C target</div>` : ""}</div>
      <div class="stepper__controls">
        <button class="step-btn" data-dec="${room.id}" ${room.enabled && room.target_c > 10 ? "" : "disabled"} aria-label="Lower target for ${name}">−</button>
        <span class="stepper__value">${room.target_c}°C</span>
        <button class="step-btn" data-inc="${room.id}" ${room.enabled && room.target_c < 32 ? "" : "disabled"} aria-label="Raise target for ${name}">+</button>
      </div>
    </div>
    <div>${list.map(d => deviceRow(d, room)).join("") || '<p class="hint">No devices yet</p>'}</div>
    <div class="card-row room-footer"><span>Estimated device states</span><a class="footer-link" href="room.html?room=${room.id}">Room controls ${iconChevronRight()}</a></div>
  </article>`;
}

function showDevice(d) {
  const rows = [
    ["Estimated power", estimate(d)],
    ["Last IR command", d.last_command || "None"],
  ];
  for (const [period,usage] of [["Current",d.usage],["Previous",d.previous_usage]]) {
    if (!usage) continue;
    rows.push([period+" 24h · estimated ON",duration(usage.runtime_s)],
      ["Starts",usage.starts],["Outside ±0.75°C",duration(usage.outside_s)+" of "+duration(usage.observed_s)]);
  }
  if (d.forecast) {
    rows.push(["Forecast", d.forecast.minutes + " min to target"], ["Recent rate", d.forecast.rate + "°C/h"],
      ["Forecast advice", d.forecast.stop ? "Stop for residual movement" : "Continue toward target"]);
  }
  if (d.guard_s) rows.push(["Minimum cycle time left", duration(d.guard_s)]);
  if (d.speed) rows.push(["Fan speed", d.speed + " for " + duration(d.speed_duration_s)]);
  if (d.start_c != null) rows.push(["At startup", d.start_c.toFixed(1) + "°C"]);
  if (d.delta_c != null) rows.push(["Smoothed trend change", d.delta_c.toFixed(2) + "°C"], ["Current trend", d.rate_c_h.toFixed(1) + "°C/h"]);
  if (d.cycles != null) {
    if (d.assumed_on) rows.push(["ON retries", d.retries]);
    if (!d.assumed_on && d.off_temp_c != null) {
      rows.push(["At OFF command", d.off_temp_c.toFixed(1) + "°C"], ["OFF retries", d.off_retries]);
    }
    rows.push(["Learned cycles", d.cycles]);
    if (d.mean_on_s) rows.push(["Typical ON", duration(d.mean_on_s)]);
    if (d.mean_off_s) rows.push(["Typical OFF", duration(d.mean_off_s)], ["Rebound", d.rebound_c_h.toFixed(1)+"°C/h"]);
    if (d.restart_c) rows.push(["Restart difference", d.restart_c.toFixed(2)+"°C"]);
    if (d.cycles) rows.push(["Typical rate", d.typical_c_h.toFixed(1) + "°C/h"], ["Movement after stop", d.coast_c.toFixed(2) + "°C"]);
  }
  details.innerHTML = `<div class="card-row"><h2 id="device-title">${escapeHtml(deviceName(d.name))}</h2><button class="toggle-btn" data-close>Close</button></div>
    ${d.reason ? `<p class="hint">${escapeHtml(d.reason)}</p>` : ""}
    <p>${deviceSummary(d, monitoring(rooms.find(r => r.id === d.room_id)))}</p>
    <p>${sinceStart(d, checkingOf(rooms.find(r => r.id === d.room_id)) ? null : readingOf(rooms.find(r => r.id === d.room_id)).current)}</p>
    <dl>${rows.map(([key, value]) => `<div class="card-row"><dt>${key}</dt><dd>${escapeHtml(value)}</dd></div>`).join("")}</dl>
    ${d.cycles != null ? '<p class="hint">Early stops require two clean cycles and continued movement toward the target. Verified cycles are saved periodically.</p>' : ""}
    ${d.cycles ? '<button class="btn btn--ghost" data-reset>Reset learning</button>' : ""}
    <h3>Correct power estimate</h3><p class="hint">Use the actual power state. This updates control decisions without sending infrared.</p>
    <div class="actions">
      <button class="btn btn--ghost" data-sync="off">Mark off</button>
      <button class="btn btn--ghost" data-sync="on">Mark on</button>
    </div>`;
  details.dataset.id = d.device_id;
  details.showModal();
  details.scrollTop = 0;
}

function eventLabel(text) {
  if (text === "Updated control/options") return "Control settings updated";
  if (text === "Updated control/enabled") return "Auto control changed";
  const update = /^Updated rooms\/(\d+)\/(target|enabled|manual_locked)$/.exec(text);
  if (update) {
    const name = rooms.find(r => r.id === Number(update[1]))?.name || "Room";
    return name + " · " + ({target:"Target changed", enabled:"Room status changed", manual_locked:"Manual lock changed"})[update[2]];
  }
  const match = /^Device (\d+): ([A-Z_]+)$/.exec(text);
  if (!match) return text;
  const device = status.devices.find(d => d.device_id === Number(match[1]));
  const labels = {
    OFF_CHECKING: "Checking for continued cooling after OFF",
    OFF_RETRYING: "Still cooling below target · Resent OFF once",
    OFF_WARNING: "Cooling continued after OFF · Check AC",
    OPPOSITE: device?.thermal_effect === "heats" ? "Temperature falling during heating" : "Temperature rising during cooling",
    NO_RESPONSE: "No clear temperature response yet", IMPROVING: "Moving toward target",
    WORKING: device?.thermal_effect === "heats" ? "Warming detected" : "Cooling detected",
    STARTING: "Checking response", RETRYING: "Sent one more on command", WARNING: "Check device",
    MONITORING: "Watching temperature trend", SUSPECT: "Weak temperature response",
    AT_TARGET: "Target reached", UNVERIFIED: "Response unverified",
  };
  return device && labels[match[2]] ? deviceName(device.name) + " · " + labels[match[2]] : text;
}

function showSettings() {
  auto.disabled = add.disabled = !online || busy;
  if (!busy) auto.setAttribute("aria-checked", String(!!status?.enabled));
  for (const el of options) {
    if (!busy) el.checked = !!status?.options?.[el.dataset.option];
    el.disabled = !online || busy || !(el.dataset.option in (status?.options || {}));
  }
  byId("option-count").textContent = online ? options.filter(el => el.checked).length + " of " + options.length + " on" : "";
  note.textContent = !online ? "Waiting for connection…" : busy ? "Saving changes…" : status.enabled ?
    "Changes apply on the next 30-second check." :
    "Auto control is off. Turn it on to send automatic commands.";
  note.classList.toggle("warn", online && !status.enabled);
}

function render(events) {
  climate();
  online = true;
  showSettings();
  byId("summary").textContent = rooms.length;
  renderBoards();
  const focused = grid.contains(document.activeElement) && document.activeElement;
  grid.innerHTML = rooms.map(roomCard).join("") || '<div class="card hint">Add a room to set a target and connect devices.</div>';
  if (focused) {
    const key = Object.keys(focused.dataset)[0];
    const selector = key ? `[data-${key}="${focused.dataset[key]}"]` : "a[href='" + focused.getAttribute("href") + "']";
    grid.querySelector(selector)?.focus({preventScroll:true});
  }
  more.hidden = events.length <= 4;
  byId("activity-list").innerHTML = events.map(e => `
    <li class="activity-row">${icon("event")}<span>${escapeHtml(eventLabel(e.message))}</span>
      <time>${duration(e.ago_s)} ago</time></li>`).join("") || '<li class="hint">No recent activity</li>';
}

function renderBoards() {
  byId("board-count").textContent = boards.filter(b => b.adopted).length;
  byId("board-list").innerHTML = boards.map(b => {
    const v = b.reading;
    const uses = [...b.sensor_for.map(id => "Sensor · " + (rooms.find(r => r.id === id)?.name || "room")),
      b.ir_for.length ? "IR · " + b.ir_for.length + " device" + (b.ir_for.length > 1 ? "s" : "") : ""].filter(Boolean);
    const detail = [b.online ? "Online" : "Offline", v?.valid ? v.temp_c.toFixed(1) + "°C" : "",
      b.info?.rssi ? b.info.rssi + " dBm" : "", b.info?.ip || "", b.info?.fw ? "fw " + b.info.fw : ""].filter(Boolean).join(" · ");
    return `<div class="board-row">
      <i class="${b.online ? "live" : ""}"></i>
      <span class="device-text"><strong>${escapeHtml(b.name || "New board")}</strong>
        <span>${escapeHtml(b.id)} · ${escapeHtml(detail)}</span>
        ${uses.length ? `<span class="detail">${escapeHtml(uses.join(" · "))}</span>` : ""}</span>
      <span class="board-actions">
        <button class="toggle-btn" data-identify="${b.id}" ${b.online ? "" : "disabled"}>Identify</button>
        ${b.adopted ? `<button class="toggle-btn" data-rename="${b.id}">Rename</button>` :
          `<button class="toggle-btn toggle-btn--on" data-adopt="${b.id}">Add</button>`}
        ${!uses.length && (b.adopted || !b.online) ? `<button class="toggle-btn danger" data-forget="${b.id}">Remove</button>` : ""}
      </span>
    </div>`;
  }).join("") || '<p class="hint">No boards yet. Power one on and it appears here once it reaches the broker.</p>';
}

async function refresh() {
  const requestId = ++revision;
  try {
    const data = await Promise.all([api.rooms(), api.boards(), api.controlStatus(), api.listEvents()]);
    if (revision !== requestId || details.open || addRoom.open || adopt.open) return;
    [rooms, boards, status] = data;
    render(data[3]);
    message();
  } catch {
    if (revision !== requestId) return;
    online = false;
    showSettings();
    byId("signal").className = "";
    byId("sensor-label").textContent = "Offline";
    grid.inert = true;
    message("Connection lost. Readings may be out of date. Retrying automatically.");
    return;
  }
  grid.inert = false;
}

async function update(action) {
  if (busy) return;
  const focused = document.activeElement;
  busy = true;
  showSettings();
  grid.setAttribute("aria-busy", "true");
  revision++;
  try {
    await action();
    await refresh();
  } catch (err) { message(err.message); }
  finally {
    busy = false;
    grid.removeAttribute("aria-busy");
    showSettings();
    if (document.activeElement === document.body && focused?.isConnected) focused.focus({preventScroll:true});
  }
}

for (const el of options) {
  el.onchange = () => update(() => api.option(el.dataset.option, el.checked));
}
auto.onclick = () => {
  auto.setAttribute("aria-checked", String(!status.enabled));
  update(() => api.setControlEnabled(!status.enabled));
};
more.onclick = () => {
  const expanded = byId("activity-list").classList.toggle("expanded");
  more.setAttribute("aria-expanded", String(expanded));
  more.textContent = expanded ? "Show less" : "Show all activity";
};
add.onclick = () => {
  const taken = new Set(rooms.map(r => r.sensor_board).filter(Boolean));
  addRoom.querySelector("[name=sensor]").innerHTML = '<option value="">No sensor yet</option>' +
    boards.filter(b => b.adopted && !taken.has(b.id)).map(b => `<option value="${b.id}">${escapeHtml(b.name)}</option>`).join("");
  addRoom.showModal();
};
addRoom.querySelector("form").onsubmit = event => {
  event.preventDefault();
  const name = event.target.elements.name.value.trim();
  const sensor = event.target.elements.sensor.value;
  if (!name) return;
  addRoom.close();
  update(async () => { await api.createRoom(name, sensor); event.target.reset(); });
};
byId("climate-room").onchange = event => {
  selected = event.target.value;
  localStorage.setItem("climate-room", selected);
  climate();
};
adopt.querySelector("form").onsubmit = event => {
  event.preventDefault();
  const name = event.target.elements.name.value.trim();
  const id = adopt.dataset.id;
  const rename = adopt.dataset.mode === "rename";
  adopt.close();
  update(async () => { await (rename ? api.renameBoard(id, name) : api.adoptBoard(id, name)); event.target.reset(); });
};
byId("board-list").onclick = event => {
  const data = event.target.closest("button")?.dataset;
  if (!data || busy) return;
  if (data.identify) update(() => api.identifyBoard(data.identify));
  if (data.adopt || data.rename) {
    const id = data.adopt || data.rename;
    adopt.dataset.id = id;
    adopt.dataset.mode = data.adopt ? "adopt" : "rename";
    byId("adopt-title").textContent = data.adopt ? "Add board" : "Rename board";
    byId("adopt-id").textContent = "Board " + id + " · Use Identify to blink its LEDs.";
    adopt.querySelector("button.btn--accent").textContent = data.adopt ? "Add board" : "Save";
    adopt.querySelector("[name=name]").value = boards.find(b => b.id === id)?.name || "";
    adopt.showModal();
  }
  if (data.forget && confirm("Remove board " + data.forget + "?")) update(() => api.forgetBoard(data.forget));
};

for (const dialog of [addRoom, details, adopt]) {
  dialog.onclick = e => {
    if (e.target.hasAttribute("data-close")) dialog.close();
    if (e.target.hasAttribute("data-reset") && confirm("Reset learned cycles for this device?")) {
      dialog.close();
      update(() => api.resetLearning(details.dataset.id));
    }
    if (e.target.dataset.sync) {
      dialog.close();
      update(() => api.correctState(details.dataset.id, e.target.dataset.sync === "on"));
    }
  };
}
grid.onclick = event => {
  const data = event.target.closest("button")?.dataset;
  if (!data || busy) return;
  if (data.details) showDevice(status.devices.find(d => d.device_id === Number(data.details)));
  if (data.toggle) update(() => api.setRoomEnabled(data.toggle, !rooms.find(r => r.id === Number(data.toggle)).enabled));
  if (data.dec || data.inc) update(() => api.adjustTarget(data.dec || data.inc, data.dec ? -1 : 1));
};

refresh();
setInterval(() => {
  if (!busy && !document.hidden && !details.open && !addRoom.open && !adopt.open) refresh();
}, 15000);
