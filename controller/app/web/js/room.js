import { icon, iconChevronRight } from "./icons.js";
import { api } from "./api.js";
import { escapeHtml, deviceName, deviceSummary, estimate, sinceStart } from "./util.js";

const params = new URLSearchParams(location.search);
const roomId = params.get("room");

const els = {
  roomHead: document.querySelector(".room-head"),
  roomName: document.getElementById("room-name"),
  toggle: document.getElementById("toggle-enabled-btn"),
  manualToggle: document.getElementById("toggle-manual-lock-btn"),
  current: document.getElementById("current-temp"),
  humidity: document.getElementById("humidity"),
  target: document.getElementById("target-value"),
  dec: document.getElementById("dec-btn"),
  inc: document.getElementById("inc-btn"),
  status: document.getElementById("status-banner"),
  deviceList: document.getElementById("device-list"),
  addDeviceBtn: document.getElementById("add-device-btn"),
};

let room = null;
let live;
let boards = [];
let refreshId = 0;

async function refreshStatus() {
  if (learning || !room || document.hidden) return;
  const id = ++refreshId;
  try {
    const [fresh, status, list] = await Promise.all([api.getRoom(roomId), api.controlStatus(), api.boards()]);
    if (id !== refreshId || !fresh) return;
    live = status;
    live.checking_jump = !!status.rooms?.[roomId]?.checking_jump;
    boards = list;
    Object.assign(room, fresh);
  } catch {
    if (id !== refreshId) return;
    live = null;
    room.current = room.humidity = null;
  }
  renderHeader();
  showEstimates();
}

function showEstimates() {
  for (const element of els.deviceList.querySelectorAll("[data-estimate]")) {
    const id = Number(element.dataset.estimate);
    const d = live?.devices.find(d => d.device_id === id);
    const enabled = devices.find(device => device.id === id)?.enabled;
    const active = room.enabled && live?.enabled && !live.checking_jump && room.current != null;
    element.textContent = !enabled ? "Device disabled" : !live ? "Waiting for device status" :
      !d?.tracked ? "State unknown" :
      [estimate(d), deviceSummary(d, active), sinceStart(d, live.checking_jump ? null : room.current)]
        .filter(Boolean).join(" · ");
    element.classList.toggle("warn", ["OPPOSITE", "NO_RESPONSE", "SUSPECT", "WARNING", "OFF_WARNING", "OFF_RETRYING"].includes(d?.verification));
  }
}
let devices = [];
let learning = null; // { deviceId, label, controller } while a real capture is in flight
const drafts = {}; // deviceId -> in-progress new-label text

async function load() {
  if (!roomId) {
    els.roomName.textContent = "No room selected";
    return;
  }
  [room, devices, boards] = await Promise.all([api.getRoom(roomId), api.listDevices(roomId), api.boards()]);
  if (!room) {
    els.roomName.textContent = "Room not found";
    return;
  }
  els.roomHead.inert = false;
  els.addDeviceBtn.disabled = false;
  renderHeader();
  renderDevices();
  refreshStatus();
}

function renderHeader() {
  els.roomName.textContent = room.name;
  els.current.textContent = room.current != null ? `${room.current.toFixed(1)}°C` : "—";
  els.humidity.textContent = room.humidity != null ? `${room.humidity.toFixed(1)}% humidity` : "—";
  els.target.textContent = `${room.target}°C`;
  els.toggle.textContent = room.enabled ? "Pause room" : "Resume room";
  els.toggle.classList.toggle("toggle-btn--on", !room.enabled);
  els.manualToggle.textContent = room.manualLocked ? "Unlock manual controls" : "Lock manual controls";
  els.manualToggle.classList.toggle("toggle-btn--on", room.manualLocked);
  const select = document.getElementById("sensor-select");
  if (document.activeElement !== select) {
    const taken = new Set(boards.filter(b => b.sensor_for.some(r => String(r) !== String(roomId))).map(b => b.id));
    select.innerHTML = '<option value="">No sensor</option>' + boards.filter(b => b.adopted && !taken.has(b.id))
      .map(b => `<option value="${b.id}" ${b.id === room.sensorBoard ? "selected" : ""}>${escapeHtml(b.name)}${b.online ? "" : " (offline)"}</option>`).join("");
  }
  els.dec.disabled = !room.enabled || room.target <= 10;
  els.inc.disabled = !room.enabled || room.target >= 32;
  const hint = document.getElementById("control-state");
  hint.textContent = !room.enabled ? "Room paused" : !live ? "Waiting for controller…" :
    (live.enabled ? "Auto control on" : "Auto control off") + (room.manualLocked ? " · Manual controls locked" : "");
  hint.classList.toggle("warn", !room.enabled || room.manualLocked || !live);
}

async function adjust(delta) {
  room = await api.adjustTarget(roomId, delta);
  renderHeader();
}

async function toggleEnabled() {
  room = await api.setRoomEnabled(roomId, !room.enabled);
  renderHeader();
  renderDevices();
}

async function toggleManualLock() {
  room = await api.setRoomManualLock(roomId, !room.manualLocked);
  renderHeader();
  renderDevices();
}

function roomAction(button, action) {
  button.onclick = async () => {
    const restore = document.activeElement === button;
    els.roomHead.inert = true;
    try { await action(); }
    finally {
      els.roomHead.inert = !!learning;
      if (restore && document.activeElement === document.body) button.focus({preventScroll:true});
    }
  };
}
roomAction(els.dec, () => adjust(-1));
roomAction(els.inc, () => adjust(1));
roomAction(els.toggle, toggleEnabled);
roomAction(els.manualToggle, toggleManualLock);
document.getElementById("sensor-select").onchange = async event => {
  try {
    room = await api.setRoomSensor(roomId, event.target.value || null);
    setStatus("Sensor board updated");
  } catch (err) { setStatus(err.message, true); }
  renderHeader();
  refreshStatus();
};
document.getElementById("delete-room-btn").onclick = async () => {
  if (!confirm(`Remove room "${room.name}"?`)) return;
  try {
    await api.deleteRoom(roomId);
    location.href = "index.html";
  } catch (err) { setStatus(err.message, true); }
};

function boardOptions(current) {
  return '<option value="">No IR board</option>' + boards.filter(b => b.adopted)
    .map(b => `<option value="${b.id}" ${b.id === current ? "selected" : ""}>${escapeHtml(b.name)}${b.online ? "" : " (offline)"}</option>`).join("");
}

const addDevice = document.getElementById("add-device");
els.addDeviceBtn.onclick = () => {
  addDevice.querySelector("[name=board]").innerHTML = boardOptions(room.sensorBoard);
  addDevice.showModal();
};
document.getElementById("cancel-device").onclick = () => addDevice.close();
addDevice.querySelector("form").onsubmit = async event => {
  event.preventDefault();
  const fields = event.target.elements;
  const name = fields.name.value.trim();
  if (!name) return;
  addDevice.close();
  try {
    await api.createDevice(roomId, name, fields.type.value.trim(), fields.board.value);
  } catch (err) { setStatus(err.message, true); return; }
  event.target.reset();
  devices = await api.listDevices(roomId);
  renderDevices();
  setStatus("Added " + name);
  refreshStatus();
};

function setStatus(message, failed = false) {
  els.status.classList.toggle("error", failed);
  els.status.textContent = message;
  els.status.hidden = !message;
}

async function fire(deviceId, label) {
  try {
    setStatus("Sending “" + label + "”…");
    await api.fireCommand(deviceId, label);
    setStatus("Sent “" + label + "” by infrared");
    refreshStatus();
  } catch (err) {
    setStatus(err.message, true);
  }
}

function startScan(deviceId) {
  const label = (drafts[deviceId] || "").trim();
  if (!label) {
    setStatus("Enter a command label before scanning.", true);
    return;
  }
  setStatus("");
  const controller = new AbortController();
  learning = { deviceId: Number(deviceId), label, controller };
  renderDevices();

  api.learnCommand(deviceId, label, controller.signal)
    .then(async () => {
      const updated = await api.listDevices(roomId);
      if (learning?.controller !== controller) return;
      devices = updated;
      drafts[deviceId] = "";
      learning = null;
      setStatus(`Learned "${label}"`);
      renderDevices();
    })
    .catch((err) => {
      if (learning?.controller !== controller) return;
      learning = null;
      if (err.name !== "AbortError") {
        setStatus(`Learn failed: ${err.message}`, true);
      }
      renderDevices();
    });
}

function cancelScan() {
  if (learning) learning.controller.abort();
  setStatus("Stopped waiting for the remote.");
  learning = null;
  renderDevices();
}

async function deleteCommand(deviceId, label) {
  try {
    await api.deleteCommand(deviceId, label);
    devices = await api.listDevices(roomId);
    setStatus(`Removed "${label}"`);
    renderDevices();
  } catch (err) {
    setStatus(err.message, true);
  }
}

async function toggleDevice(deviceId, currentlyEnabled) {
  await api.setDeviceEnabled(deviceId, !currentlyEnabled);
  devices = await api.listDevices(roomId);
  renderDevices();
  refreshStatus();
}

async function deleteDevice(deviceId, name) {
  if (!confirm(`Remove device "${name}" and all its learned commands?`)) return;
  try {
    await api.deleteDevice(deviceId);
    devices = await api.listDevices(roomId);
    setStatus(`Removed "${name}"`);
    renderDevices();
  } catch (err) {
    setStatus(err.message, true);
  }
}

const effects = {none: "Manual only", cools: "Cooling", heats: "Heating", circulates: "Circulation"};
const dialog = document.getElementById("role-dialog");
const form = dialog.querySelector("form");
const action = form.elements.namedItem("action");
const level = form.elements.namedItem("speed");
document.getElementById("cancel-role").onclick = () => dialog.close();
action.onchange = () => {
  level.disabled = action.value !== "speed";
  level.required = !level.disabled;
  document.getElementById("speed-field").hidden = level.disabled;
};

function tagRole(deviceId, label) {
  const cmd = devices.find(d => d.id === Number(deviceId)).commands.find(c => c.label === label);
  document.getElementById("command-name").textContent = label;
  action.value = cmd.role || "none";
  level.value = cmd.level || 1;
  action.onchange();
  form.onsubmit = async event => {
    event.preventDefault();
    const role = action.value;
    dialog.close();
    await api.setCommandRole(deviceId, label, role, level.disabled ? 0 : Number(level.value));
    devices = await api.listDevices(roomId);
    setStatus("Updated role for " + label);
    renderDevices();
  };
  dialog.showModal();
}

async function tagThermalEffect(select) {
  try {
    await api.setDeviceThermalEffect(select.dataset.tagThermal, select.value);
    devices = await api.listDevices(roomId);
  } finally {
    renderDevices();
  }
}

function renderDevices() {
  const open = new Set([...els.deviceList.querySelectorAll("details[open]")].map(el => el.dataset.setup));
  els.deviceList.innerHTML = devices.map(deviceHtml).join("") ||
    '<div class="card hint">Add your first device to start learning remote commands.</div>';
  for (const panel of els.deviceList.querySelectorAll("details")) {
    panel.open = open.has(panel.dataset.setup) || Number(panel.dataset.setup) === learning?.deviceId;
  }
  els.roomHead.inert = !!learning;
  els.addDeviceBtn.disabled = !!learning;
  wireDeviceEvents();
  showEstimates();
}

const roles = {power:"Power toggle", power_on:"Power on", power_off:"Power off",
  speed:"Speed", temp_up:"Warmer", temp_down:"Cooler", none:"Manual only"};

function commandName(cmd) {
  if (cmd.role === "speed" && String(cmd.level) === cmd.label) return "Speed " + cmd.level;
  if (cmd.label === cmd.role && cmd.role !== "none") return roles[cmd.role] || cmd.label;
  return cmd.label;
}

function deviceHtml(device) {
  const id = device.id;
  const locked = room.manualLocked || !room.enabled || !device.enabled;
  const disabled = locked || learning ? "disabled" : "";
  const commands = [...device.commands];
  // Sort only speed slots so custom buttons keep their original positions.
  const speeds = commands.filter(c => c.role === "speed").sort((a,b) => a.level - b.level);
  let speedIndex = 0;
  const buttons = commands.map(c => c.role === "speed" ? speeds[speedIndex++] : c).map(cmd => `
    <button class="chip" ${disabled} data-fire="${id}" data-label="${escapeHtml(cmd.label)}">
      ${cmd.role?.startsWith("power") ? icon("none") : ""}${escapeHtml(commandName(cmd))}
    </button>`).join("");

  const rows = commands.map(cmd => {
    const label = escapeHtml(cmd.label);
    const role = roles[cmd.role] || "Manual only";
    return `<div class="command">
      <span>${label}</span>
      <button class="toggle-btn" ${disabled} data-tag-role="${id}" data-label="${label}" aria-label="Edit role for ${label}, ${role}">${role}${cmd.level ? " " + cmd.level : ""}</button>
      <button class="toggle-btn danger" ${disabled} data-delete-cmd="${id}" data-label="${label}" aria-label="Remove ${label}">Remove</button>
    </div>`;
  }).join("");
  const learn = learning?.deviceId === id ? `
    <div class="learn-panel" role="status">
      <i class="pulse-dot"></i><span>Point the remote at the receiver and press <strong>“${escapeHtml(learning.label)}”</strong>…</span>
      <button class="btn" data-cancel-scan>Cancel</button>
    </div>` : `
    <div class="learn-row">
      <label>New command
        <input class="text-input" placeholder="e.g. power" maxlength="31" ${disabled}
               value="${escapeHtml(drafts[id] || "")}" data-draft="${id}">
      </label>
      <button class="btn btn--accent" ${disabled} data-start-scan="${id}">Start scan</button>
    </div>`;
  const name = escapeHtml(deviceName(device.name));
  const busy = learning ? "disabled" : "";
  return `<article class="card device-card">
    <div class="device-card__head">
      <span class="symbol ${escapeHtml(device.thermalEffect)}">${icon(device.thermalEffect)}</span>
      <div>
        <h3 class="device-name">${name}</h3>
        <p class="hint" data-estimate="${id}"></p>
      </div>
      <button class="toggle-btn" ${busy} data-device-toggle="${id}" data-enabled="${device.enabled}" aria-label="${device.enabled ? "Disable" : "Enable"} ${name}">${device.enabled ? "Disable" : "Enable"}</button>
    </div>
    <div class="chip-row">${buttons || '<span class="hint">Open device setup to learn the first command.</span>'}</div>
    <details data-setup="${id}">
      <summary>${icon("settings")} Device setup ${iconChevronRight()}</summary>
      <div class="setup">
        <label>Auto control
          <select data-tag-thermal="${id}" ${busy} aria-label="Thermal effect for ${name}">
            ${Object.entries(effects).map(([key, value]) => `<option value="${key}" ${key === device.thermalEffect ? "selected" : ""}>${value}</option>`).join("")}
          </select>
        </label>
        <span class="hint">${escapeHtml(device.type)}</span>
      </div>
      <div class="setup">
        <label>IR board
          <select data-ir-board="${id}" ${busy} aria-label="IR board for ${name}">${boardOptions(device.irBoard)}</select>
        </label>
      </div>
      ${rows ? '<p class="hint">Select a role to change how a command is used.</p>' + rows : ""}
      ${learn}
      <div class="setup"><button class="danger" ${busy} data-delete-device="${id}" data-name="${name}">Remove device</button></div>
    </details>
  </article>`;
}

function wireDeviceEvents() {
  els.deviceList.querySelectorAll("[data-fire]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      btn.disabled = true;
      try { await fire(btn.dataset.fire, btn.dataset.label); }
      finally { btn.disabled = !room.enabled || room.manualLocked; }
    });
  });
  els.deviceList.querySelectorAll("[data-delete-cmd]").forEach((btn) => {
    btn.addEventListener("click", () => {
      if (confirm(`Remove learned command "${btn.dataset.label}"?`)) {
        deleteCommand(btn.dataset.deleteCmd, btn.dataset.label);
      }
    });
  });
  els.deviceList.querySelectorAll("[data-tag-role]").forEach((btn) => {
    btn.addEventListener("click", () => tagRole(btn.dataset.tagRole, btn.dataset.label));
  });
  els.deviceList.querySelectorAll("[data-tag-thermal]").forEach((btn) => {
    btn.addEventListener("change", () => tagThermalEffect(btn));
  });
  els.deviceList.querySelectorAll("[data-ir-board]").forEach((select) => {
    select.addEventListener("change", async () => {
      try {
        await api.setDeviceBoard(select.dataset.irBoard, select.value || null);
        devices = await api.listDevices(roomId);
        setStatus("IR board updated");
      } catch (err) { setStatus(err.message, true); }
      renderDevices();
    });
  });
  els.deviceList.querySelectorAll("[data-draft]").forEach((input) => {
    input.addEventListener("input", (e) => {
      drafts[input.dataset.draft] = e.target.value;
    });
  });
  els.deviceList.querySelectorAll("[data-start-scan]").forEach((btn) => {
    btn.addEventListener("click", () => startScan(btn.dataset.startScan));
  });
  els.deviceList.querySelectorAll("[data-device-toggle]").forEach((btn) => {
    btn.addEventListener("click", () => toggleDevice(btn.dataset.deviceToggle, btn.dataset.enabled === "true"));
  });
  els.deviceList.querySelectorAll("[data-delete-device]").forEach((btn) => {
    btn.addEventListener("click", () => deleteDevice(btn.dataset.deleteDevice, btn.dataset.name));
  });
  const cancelBtn = els.deviceList.querySelector("[data-cancel-scan]");
  if (cancelBtn) cancelBtn.addEventListener("click", cancelScan);
}

window.addEventListener("unhandledrejection", event => {
  setStatus(event.reason?.message || "Could not reach the controller", true);
});
load();
setInterval(refreshStatus, 15000);
