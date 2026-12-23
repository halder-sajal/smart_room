// REST client for the MiniClimate controller (controller/app/model.py).

const API_BASE = "/api";

async function request(path, options = {}) {
  const res = await fetch(`${API_BASE}${path}`, {
    ...options,
    headers: options.body ? { "Content-Type": "application/json" } : undefined,
  });
  let data = null;
  try {
    data = await res.json();
  } catch (e) {
    // empty/non-JSON body — fall through, data stays null
  }
  if (!res.ok) {
    throw new Error((data && data.error) || `request failed: ${res.status}`);
  }
  return data;
}

function readingOf(r) {
  const v = r.reading || {};
  return v.valid ? { current: v.temp_c, humidity: v.humidity_pct } : { current: null, humidity: null };
}

function roomFromApi(r) {
  return {
    id: r.id,
    name: r.name,
    target: r.target_c,
    enabled: r.enabled,
    manualLocked: r.manual_locked,
    sensorBoard: r.sensor_board,
    ...readingOf(r),
  };
}

function deviceFromApi(d) {
  return {
    id: d.id, roomId: d.room_id, name: d.name, type: d.type, enabled: d.enabled,
    thermalEffect: d.thermal_effect, commands: d.commands, irBoard: d.ir_board,
  };
}

export const api = {
  rooms: () => request("/rooms"),
  boards: () => request("/boards"),
  adoptBoard: (id, name) => request(`/boards/${id}/adopt`, {method: "POST", body: JSON.stringify({name})}),
  renameBoard: (id, name) => request(`/boards/${id}/name`, {method: "POST", body: JSON.stringify({name})}),
  identifyBoard: id => request(`/boards/${id}/identify`, {method: "POST", body: "{}"}),
  forgetBoard: id => request(`/boards/${id}`, {method: "DELETE"}),
  setRoomSensor: async (roomId, board) => roomFromApi(await request(`/rooms/${roomId}/sensor`, {method: "POST", body: JSON.stringify({board})})),
  deleteRoom: roomId => request(`/rooms/${roomId}`, {method: "DELETE"}),
  setDeviceBoard: (deviceId, board) => request(`/devices/${deviceId}/ir_board`, {method: "POST", body: JSON.stringify({board})}),
  controlStatus: () => request("/control/status"),
  option: (key, value) => request("/control/options", {method:"POST", body:JSON.stringify({[key]:value})}),
  resetLearning: id => request(`/devices/${id}/reset_learning`, {method: "POST", body: "{}"}),
  correctState: (id, on) => request(`/devices/${id}/state`, { method: "POST", body: JSON.stringify({ on }) }),
  async createRoom(name, sensorBoard) {
    const { id } = await request("/rooms", { method: "POST", body: JSON.stringify({ name, sensor_board: sensorBoard || null }) });
    return id;
  },

  async getRoom(roomId) {
    const rooms = await request("/rooms");
    const room = rooms.find((r) => String(r.id) === String(roomId));
    return room ? roomFromApi(room) : null;
  },

  async adjustTarget(roomId, delta) {
    return roomFromApi(await request(`/rooms/${roomId}/target`, { method: "POST", body: JSON.stringify({ delta }) }));
  },

  async setRoomEnabled(roomId, enabled) {
    return roomFromApi(await request(`/rooms/${roomId}/enabled`, { method: "POST", body: JSON.stringify({ enabled }) }));
  },

  async setRoomManualLock(roomId, locked) {
    return roomFromApi(await request(`/rooms/${roomId}/manual_locked`, { method: "POST", body: JSON.stringify({ locked }) }));
  },

  async createDevice(roomId, name, type, irBoard) {
    const { id } = await request("/devices", { method: "POST", body: JSON.stringify({ room_id: Number(roomId), name, type: type || "", ir_board: irBoard || null }) });
    return id;
  },
  async listDevices(roomId) {
    const query = roomId ? `?room_id=${encodeURIComponent(roomId)}` : "";
    const devices = await request(`/devices${query}`);
    return devices.map(deviceFromApi);
  },

  async setDeviceEnabled(deviceId, enabled) {
    const d = await request(`/devices/${deviceId}/enabled`, { method: "POST", body: JSON.stringify({ enabled }) });
    return deviceFromApi(d);
  },

  async deleteDevice(deviceId) {
    await request(`/devices/${deviceId}`, { method: "DELETE" });
    return { ok: true };
  },

  // Setup/config for the automatic control loop (control_loop.h) - the
  // loop only ever acts on these tags, never on a command's label text.
  async setDeviceThermalEffect(deviceId, effect) {
    const d = await request(`/devices/${deviceId}/thermal_effect`, { method: "POST", body: JSON.stringify({ effect }) });
    return deviceFromApi(d);
  },

  async setCommandRole(deviceId, label, role, level) {
    await request(`/devices/${deviceId}/commands/${encodeURIComponent(label)}/role`, {
      method: "POST",
      body: JSON.stringify({ role, level: level || 0 }),
    });
    return { ok: true };
  },

  async fireCommand(deviceId, label) {
    await request(`/devices/${deviceId}/fire`, { method: "POST", body: JSON.stringify({ label }) });
    return { ok: true, message: `Fired "${label}"` };
  },

  async deleteCommand(deviceId, label) {
    await request(`/devices/${deviceId}/commands/${encodeURIComponent(label)}`, { method: "DELETE" });
    return { ok: true };
  },

  // Blocks on the server until the IR receiver actually captures a frame
  // (or times out) — pass an AbortSignal so the UI's "Cancel" can give up
  // on waiting.
  async learnCommand(deviceId, label, signal) {
    await request(`/devices/${deviceId}/learn`, { method: "POST", body: JSON.stringify({ label }), signal });
    return { ok: true, message: `Learned "${label}"` };
  },

  // Global automatic-control kill switch — off by default (see
  // control_loop.h). Role/thermal-effect tagging is console/REST-only
  // setup, same as "Add room"/"Add device" — not exposed here.
  async getControlEnabled() {
    const { enabled } = await request("/control/enabled");
    return enabled;
  },

  async setControlEnabled(enabled) {
    const r = await request("/control/enabled", { method: "POST", body: JSON.stringify({ enabled }) });
    return r.enabled;
  },

  // Small in-RAM event log (eventlog.h) - device fires + automatic
  // control enable/disable, most recent first. Not persisted - resets
  // on reboot, same as the control loop's own runtime state.
  async listEvents() {
    const { events } = await request("/events");
    return events;
  },
};
