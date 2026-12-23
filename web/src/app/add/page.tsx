"use client";

import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useState } from "react";
import { post, type Device, type Room, type ThermalEffect } from "@/lib/api";
import { useHome } from "@/lib/home";
import { deg, duration } from "@/lib/format";
import { useAction, useToast } from "@/components/Toast";
import { Back } from "@/components/Controls";
import { effectIcon, IconPath } from "@/components/Icons";

export default function AddPage() {
  return (
    <Suspense>
      <Add />
    </Suspense>
  );
}

function Add() {
  const roomParam = Number(useSearchParams().get("room")) || null;
  const home = useHome();
  const room = home.rooms?.find((r) => r.id === roomParam);
  return (
    <div className="page" style={{ maxWidth: 1160 }}>
      {room ? <Back href={`/room?id=${room.id}`}>{room.name}</Back> : <Back href="/">Rooms</Back>}
      <h1 className="title">Add to your home</h1>
      <div style={{ display: "flex", flexWrap: "wrap", gap: 24, alignItems: "flex-start" }}>
        <NewRoom />
        <NewDevice initialRoom={roomParam} />
      </div>
    </div>
  );
}

function NewRoom() {
  const home = useHome();
  const router = useRouter();
  const [run, busy] = useAction();
  const { say } = useToast();
  const free = home.boards?.filter((b) => b.adopted && b.sensor_for.length === 0) ?? [];
  const [name, setName] = useState("");
  const [board, setBoard] = useState("");
  const chosen = board || free[0]?.id || "";
  return (
    <form aria-labelledby="h-room" className="panel" style={{ flex: "1 1 320px", minWidth: 280, padding: 28, display: "flex", flexDirection: "column", gap: 18 }}
      onSubmit={(e) => { e.preventDefault(); run("room", async () => { const r = await post<Room>("/api/rooms", { name: name.trim(), sensor_board: chosen }); say(`${r.name} added`); router.push(`/room?id=${r.id}`); }); }}>
      <div>
        <h2 id="h-room" className="h2">New room</h2>
        <p style={{ marginTop: 4, fontSize: 15, color: "var(--ink-2)" }}>Each room needs its own board. It reads the room's temperature and sends IR to the room's AC and fan.</p>
      </div>
      <label className="field">
        Name
        <input className="input" required maxLength={31} placeholder="e.g. Kids room" value={name} onChange={(e) => setName(e.target.value)} />
      </label>
      {free.length > 0 ? (
        <>
          <label className="field">
            Board
            <select className="input" required value={chosen} onChange={(e) => setBoard(e.target.value)}>
              {free.map((b) => <option key={b.id} value={b.id}>{b.name}{b.reading.valid ? ` · ${deg(b.reading.temp_c)} now` : b.online ? "" : " · offline"}</option>)}
            </select>
          </label>
          <p className="hint">Only boards that aren't in another room are listed. The target starts at 22°.</p>
        </>
      ) : (
        <div className="dashed">
          {home.boards ? <>No free board. Plug a new one in and add it on <Link href="/boards" style={{ fontWeight: 600 }}>Boards</Link>. It shows up there within a few seconds.</> : "Loading boards…"}
        </div>
      )}
      <button className={`btn primary${busy === "room" ? " busy" : ""}`} style={{ alignSelf: "flex-start", minHeight: 48, padding: "0 24px", borderRadius: 14 }} disabled={!name.trim() || !chosen}>Add room</button>
    </form>
  );
}

const EFFECTS: { id: ThermalEffect; name: string; text: string; dflt: string }[] = [
  { id: "cools", name: "Cools the room", text: "An AC. Turned on above the target and off once the room is cool.", dflt: "AC" },
  { id: "circulates", name: "Moves air", text: "A fan. Speed follows the temperature and humidity, and it helps the AC.", dflt: "Fan" },
  { id: "heats", name: "Heats the room", text: "A heater. Turned on below the target and off once the room is warm.", dflt: "Heater" },
  { id: "none", name: "Manual only", text: "A TV, a light, anything else. Auto control leaves it alone.", dflt: "TV" },
];

function NewDevice({ initialRoom }: { initialRoom: number | null }) {
  const home = useHome();
  const router = useRouter();
  const [run, busy] = useAction();
  const { say } = useToast();
  const [effect, setEffect] = useState<ThermalEffect>("cools");
  const [name, setName] = useState<string | null>(null);
  const [roomId, setRoomId] = useState<number | null>(initialRoom);
  const [irBoard, setIrBoard] = useState<string | null>(null);
  const rooms = home.rooms ?? [];
  const room = rooms.find((r) => r.id === roomId) ?? rooms[0];
  const adopted = home.boards?.filter((b) => b.adopted) ?? [];
  const board = irBoard ?? room?.sensor_board ?? "";
  const cur = EFFECTS.find((e) => e.id === effect)!;
  const devName = name ?? cur.dflt;
  const minCycle = duration(home.config?.control.timing.min_cycle_s ?? 300);
  const after = duration(home.config?.control.timing.fan_after_cooling_s ?? 300);
  const notes: Record<ThermalEffect, string> = {
    cools: `Auto control will run it to hold the target, never switching it more than once in ${minCycle}. It needs On and Off buttons, or one Power button.`,
    circulates: `Auto control sets speed 1, 2 or 3 from the room temperature, one step faster when it's humid, and keeps it running ${after} after the AC stops. Teach it Off and each speed.`,
    heats: `Auto control will run it to hold the target from below, with the same ${minCycle} minimum between switches. It needs On and Off buttons, or one Power button.`,
    none: "It gets buttons you can press from the app, and auto control never sends to it.",
  };

  if (home.rooms && rooms.length === 0) {
    return (
      <div className="card" style={{ flex: "2 1 560px", padding: 28 }}>
        <h2 className="h2">New device</h2>
        <p className="muted" style={{ marginTop: 6 }}>Add a room first. Devices belong to a room and use its board.</p>
      </div>
    );
  }

  return (
    <form aria-labelledby="h-dev" className="card arrive" style={{ flex: "2 1 560px", minWidth: 300, padding: 28, display: "flex", flexDirection: "column", gap: 22 }}
      onSubmit={(e) => {
        e.preventDefault();
        if (!room) return;
        run("dev", async () => {
          const d = await post<Device>("/api/devices", { room_id: room.id, name: devName.trim(), type: effect === "cools" ? "ac" : effect === "circulates" ? "fan" : effect === "heats" ? "heater" : "", ir_board: board || null, thermal_effect: effect });
          say(`${d.name} added · now teach its buttons`);
          router.push(`/device?id=${d.id}`);
        });
      }}>
      <div className="row between" style={{ alignItems: "flex-start" }}>
        <div>
          <h2 id="h-dev" className="h2">New device{room ? ` in ${room.name}` : ""}</h2>
          <p style={{ marginTop: 4, fontSize: 15, color: "var(--ink-2)" }}>Anything with an IR remote: an AC, a fan, a heater.</p>
        </div>
        {rooms.length > 1 && (
          <label className="field" style={{ minWidth: 180 }}>
            Room
            <select className="input" value={room?.id ?? ""} onChange={(e) => { setRoomId(Number(e.target.value)); setIrBoard(null); }}>
              {rooms.map((r) => <option key={r.id} value={r.id}>{r.name}</option>)}
            </select>
          </label>
        )}
      </div>
      <fieldset style={{ margin: 0, padding: 0, border: 0 }}>
        <legend style={{ padding: "0 0 10px", fontSize: 16, fontWeight: 600 }}>What does it do to the room?</legend>
        <div role="radiogroup" style={{ display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(220px, 1fr))", gap: 10 }}>
          {EFFECTS.map((e) => {
            const sel = e.id === effect;
            return (
              <button key={e.id} type="button" role="radio" aria-checked={sel} onClick={() => { setEffect(e.id); setName(null); }}
                style={{ display: "flex", gap: 14, alignItems: "flex-start", padding: 16, borderRadius: 16, border: `2px solid ${sel ? "var(--blue)" : "var(--well)"}`, background: sel ? "var(--blue-faint)" : "var(--card)", textAlign: "left", transition: "border-color .2s, background .2s" }}>
                <span style={{ width: 40, height: 40, flex: "0 0 auto", borderRadius: 12, display: "grid", placeItems: "center", background: sel ? "var(--blue)" : "var(--bg)", color: sel ? "var(--on-blue)" : "var(--ink-2)", transition: "background .2s" }}>
                  <IconPath d={effectIcon[e.id]} />
                </span>
                <span>
                  <span style={{ display: "block", fontWeight: 600 }}>{e.name}</span>
                  <span style={{ display: "block", marginTop: 2, fontSize: 14, lineHeight: 1.4, color: "var(--ink-2)" }}>{e.text}</span>
                </span>
              </button>
            );
          })}
        </div>
      </fieldset>
      <div className="row" style={{ gap: 16, alignItems: "flex-start" }}>
        <label className="field" style={{ flex: "1 1 220px" }}>
          Name
          <input className="input" required maxLength={31} value={devName} onChange={(e) => setName(e.target.value)} />
        </label>
        <label className="field" style={{ flex: "1 1 220px" }}>
          IR sent from
          <select className="input" required value={board} onChange={(e) => setIrBoard(e.target.value)}>
            {!board && <option value="">Choose a board</option>}
            {adopted.map((b) => <option key={b.id} value={b.id}>{b.name}{b.id === room?.sensor_board ? " (this room)" : ""}{b.online ? "" : " · offline"}</option>)}
          </select>
        </label>
      </div>
      <div key={effect} className="note arrive">{notes[effect]}</div>
      <div className="row" style={{ gap: 12 }}>
        <button className={`btn primary${busy === "dev" ? " busy" : ""}`} style={{ minHeight: 48, padding: "0 24px", borderRadius: 14 }} disabled={!room || !devName.trim() || !board}>Add and teach its buttons</button>
        <span className="hint">You can change what it does later in the device's settings.</span>
      </div>
    </form>
  );
}
