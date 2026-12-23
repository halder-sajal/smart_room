import type { Device, Room } from "./api";

/**
 * The controller's activity lines are terse (they match the original Python
 * controller word for word). These turn them into plain sentences.
 */
const STATES: Record<string, string> = {
  OFF: "off",
  STARTING: "started",
  RETRYING: "didn't respond, sent On again",
  WORKING: "working well",
  IMPROVING: "working slowly",
  MONITORING: "holding near target",
  WARNING: "needs attention",
  SUSPECT: "working weakly · check the unit",
  NO_RESPONSE: "no effect yet",
  OPPOSITE: "room moving the wrong way",
  UNVERIFIED: "running, can't confirm with other units on",
  AT_TARGET: "reached the target",
  OFF_SETTLING: "off, settling",
  OFF_CHECKING: "off, checking it really stopped",
  OFF_RETRYING: "still running, sent Off again",
  OFF_WARNING: "may still be running · check the unit",
};

const FAULTS: [RegExp, string][] = [
  [/^Missing power_on or unknown toggle state$/, "can't be started: teach it an On button"],
  [/^Missing power_off or unknown toggle state$/, "can't be stopped: teach it an Off button"],
  [/^Missing (\w+) or unknown toggle state$/, "is missing a button auto control needs"],
  [/^Learn and tag an OFF command$/, "needs an Off button before auto control can use it"],
  [/^IR transfer failed · check power and correct estimate$/, "IR send failed · check its board, then say whether it's on"],
  [/^Toggle sent · confirm actual power state$/, "power toggled · check whether it's on"],
];

const CHANGES: [RegExp, (n: string) => string][] = [
  [/^rooms\/\d+\/target$/, (n) => `${n} target changed`],
  [/^rooms\/\d+\/enabled$/, (n) => `${n} paused or resumed`],
  [/^rooms\/\d+\/manual_locked$/, (n) => `${n} manual buttons locked or unlocked`],
  [/^rooms\/\d+\/sensor$/, (n) => `${n} board changed`],
  [/^devices\/\d+\/enabled$/, (n) => `${n} turned on or off in MiniClimate`],
  [/^devices\/\d+\/thermal_effect$/, (n) => `${n} kind changed · learning starts over`],
  [/^devices\/\d+\/reset_learning$/, (n) => `${n} learning started over`],
  [/^devices\/\d+\/ir_board$/, (n) => `${n} IR board changed`],
  [/^devices\/\d+\/commands\/(.+)\/role$/, (n) => `${n} button use changed`],
  [/^control\/enabled$/, () => "Auto control switched"],
  [/^control\/options$/, () => "Auto control options changed"],
  [/^boards\/\w+\/adopt$/, () => "Board added"],
  [/^boards\/\w+\/name$/, () => "Board renamed"],
  [/^boards\/\w+$/, () => "Board removed"],
  [/^rooms$/, () => "Room added or removed"],
  [/^devices$/, () => "Device added or removed"],
];

export function plain(message: string, rooms: Room[], devices: Device[]): { text: string; change: boolean; room?: string } {
  const dev = (id: number) => devices.find((d) => d.id === id);
  const label = (d?: Device) => {
    if (!d) return "A removed device";
    const r = rooms.find((x) => x.id === d.room_id);
    return r ? `${r.name} ${d.name}` : d.name;
  };
  let m = message.match(/^Device (\d+): (\w+)$/);
  if (m) {
    const d = dev(Number(m[1]));
    return { text: `${d?.name ?? "A removed device"} ${STATES[m[2]] ?? m[2].toLowerCase()}`, change: false, room: rooms.find((r) => r.id === d?.room_id)?.name };
  }
  m = message.match(/^Updated (.+)$/);
  if (m) {
    const res = m[1];
    const id = Number(res.split("/")[1]);
    const name = res.startsWith("rooms/") ? rooms.find((r) => r.id === id)?.name ?? "A room" : res.startsWith("devices/") ? label(dev(id)) : "";
    const room = res.startsWith("rooms/") ? name : res.startsWith("devices/") ? rooms.find((r) => r.id === dev(id)?.room_id)?.name : undefined;
    for (const [re, f] of CHANGES) if (re.test(res)) return { text: f(name), change: true, room };
    return { text: `${name || "Settings"} changed`, change: true };
  }
  m = message.match(/^(.+?) · (.+)$/);
  if (m) {
    for (const [re, f] of FAULTS) if (re.test(m[2])) return { text: `${m[1]} ${f}`, change: false };
  }
  return { text: message, change: false };
}
