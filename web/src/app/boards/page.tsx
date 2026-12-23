"use client";

import { useState } from "react";
import { del, post, type BoardView } from "@/lib/api";
import { useHome } from "@/lib/home";
import { deg, duration } from "@/lib/format";
import { useAction, useToast } from "@/components/Toast";

const signal = (rssi: unknown) => {
  if (typeof rssi !== "number") return "—";
  const q = rssi >= -60 ? "Strong" : rssi >= -72 ? "Fair" : "Weak";
  return `${q} · ${rssi} dBm`;
};
const crashes: Record<string, string> = { panic: "a crash", brownout: "a power dip", task_wdt: "a freeze", int_wdt: "a freeze", wdt: "a freeze" };

export default function Boards() {
  const home = useHome();
  const boards = home.boards;
  const fresh = boards?.filter((b) => !b.adopted && b.online) ?? [];
  const adopted = boards?.filter((b) => b.adopted) ?? [];

  return (
    <div className="page" style={{ maxWidth: 1160 }}>
      <header>
        <h1 className="title">Boards</h1>
        <p className="lede">Each board reads one room's temperature and sends IR to its AC and fan. Plug in a new one and it shows up here.</p>
      </header>

      {fresh.map((b) => <NewBoard key={b.id} b={b} />)}

      {!boards && <div className="skeleton" style={{ height: 240 }} />}
      {boards && adopted.length === 0 && fresh.length === 0 && (
        <div className="empty">
          <h2 className="h2">No boards yet</h2>
          <p className="muted" style={{ maxWidth: "52ch" }}>Power up a MiniClimate board on the same Wi-Fi. Within a few seconds it appears here, ready to add.</p>
        </div>
      )}
      {adopted.length > 0 && (
        <div className="tablebox" style={{ padding: "20px 8px 8px" }}>
          <table className="t" style={{ minWidth: 820 }}>
            <thead>
              <tr>
                <th scope="col" style={{ width: "20%" }}>Board</th>
                <th scope="col" style={{ width: "15%" }}>Status</th>
                <th scope="col" style={{ width: "17%" }}>Room</th>
                <th scope="col" style={{ width: "11%" }}>Reading</th>
                <th scope="col" style={{ width: "13%" }}>Wi-Fi signal</th>
                <th scope="col" style={{ width: "10%" }}>Up for</th>
                <th scope="col" className="r" style={{ width: "14%" }}><span className="sr">Actions</span></th>
              </tr>
            </thead>
            <tbody>{adopted.map((b) => <BoardRow key={b.id} b={b} rooms={home.rooms ?? []} />)}</tbody>
          </table>
        </div>
      )}
      <p className="hint" style={{ maxWidth: "70ch" }}>An offline board pauses only its own room. When it reconnects, control picks up on the next 30 second pass.</p>
    </div>
  );
}

function NewBoard({ b }: { b: BoardView }) {
  const [name, setName] = useState("");
  const [blinking, setBlinking] = useState(false);
  const [run, busy] = useAction();
  const { say } = useToast();
  const info = b.info as Record<string, unknown>;
  return (
    <form className="card arrive" aria-label="New board" onSubmit={(e) => { e.preventDefault(); run("adopt", async () => { await post(`/api/boards/${b.id}/adopt`, { name: name.trim() }); say(`${name.trim()} board added`); }); }}
      style={{ display: "flex", flexWrap: "wrap", alignItems: "flex-end", gap: "20px 24px", padding: "24px 28px", border: "2px solid var(--blue)", boxShadow: "0 14px 40px rgba(31,111,178,.14)" }}>
      <div style={{ flex: "1 1 240px", alignSelf: "center" }}>
        <h2 className="h3" style={{ fontSize: 20 }}>New board found</h2>
        <p style={{ marginTop: 4, fontSize: 15, color: "var(--ink-2)" }}>
          {b.id}{typeof info.fw === "string" ? ` · firmware ${info.fw}` : ""}{b.reading.valid ? ` · reads ${deg(b.reading.temp_c)}` : ""}
        </p>
      </div>
      <button type="button" className={`btn${busy === "id" ? " busy" : ""}`} onClick={() => run("id", async () => { await post(`/api/boards/${b.id}/identify`); setBlinking(true); setTimeout(() => setBlinking(false), 5000); })}>
        <span className={blinking ? "blink" : ""} style={{ width: 12, height: 12, borderRadius: "50%", background: "var(--blue)" }} />
        {blinking ? "Blinking for 5 s" : "Blink its lights"}
      </button>
      <label className="field">
        Name it
        <input className="input" style={{ width: 220 }} required maxLength={31} placeholder="e.g. Kids room" value={name} onChange={(e) => setName(e.target.value)} />
      </label>
      <button className={`btn primary${busy === "adopt" ? " busy" : ""}`} disabled={!name.trim()}>Add board</button>
      <style>{`.blink{animation:blink .5s steps(2) infinite}@keyframes blink{50%{opacity:.15}}`}</style>
    </form>
  );
}

function BoardRow({ b, rooms }: { b: BoardView; rooms: { id: number; name: string }[] }) {
  const [run, busy] = useAction();
  const { say } = useToast();
  const [editing, setEditing] = useState(false);
  const [name, setName] = useState(b.name ?? "");
  const info = b.info as Record<string, unknown>;
  const room = b.sensor_for.map((id) => rooms.find((r) => r.id === id)?.name).filter(Boolean).join(", ");
  const crash = typeof info.reset === "string" ? crashes[info.reset] : undefined;
  return (
    <tr>
      <th scope="row">
        {editing ? (
          <form className="row" style={{ flexWrap: "nowrap", gap: 6 }} onSubmit={(e) => { e.preventDefault(); run("name", async () => { await post(`/api/boards/${b.id}/name`, { name: name.trim() }); setEditing(false); say("Renamed"); }); }}>
            <label className="sr" htmlFor={`n-${b.id}`}>Board name</label>
            <input id={`n-${b.id}`} className="input" style={{ minHeight: 40, width: 140 }} autoFocus maxLength={31} value={name} onChange={(e) => setName(e.target.value)} />
            <button className="btn small primary" disabled={!name.trim()}>Save</button>
          </form>
        ) : (
          <button onClick={() => setEditing(true)} style={{ border: 0, background: "none", padding: 0, textAlign: "left", fontWeight: 600 }} aria-label={`Rename ${b.name}`}>
            {b.name}
            <div style={{ fontWeight: 400, fontSize: 13, color: "var(--muted)" }}>{b.id}</div>
          </button>
        )}
      </th>
      <td>
        <span className="row" style={{ gap: 8, flexWrap: "nowrap", fontWeight: 600, color: b.online ? "var(--ok)" : "var(--warn)" }}>
          <span className={`dot ${b.online ? "ok" : "warn"}`} style={{ width: 8, height: 8 }} />{b.online ? "Online" : "Offline"}
        </span>
        {crash && b.online && <div style={{ fontSize: 13, color: "var(--warn)" }}>Restarted after {crash}</div>}
      </td>
      <td>{room || <span className="muted">Not in a room</span>}{b.ir_for.length > 0 && <div className="hint" style={{ fontSize: 13 }}>Sends IR for {b.ir_for.length} device{b.ir_for.length === 1 ? "" : "s"}</div>}</td>
      <td className="tab">{b.reading.valid ? `${deg(b.reading.temp_c)} · ${Math.round(b.reading.humidity_pct ?? 0)}%` : <span className="muted">—</span>}</td>
      <td style={{ color: b.online ? undefined : "var(--muted)" }}>{signal(info.rssi)}</td>
      <td className="tab">{b.online && typeof info.up === "number" ? duration(info.up) : "—"}</td>
      <td className="r">
        <div className="row" style={{ justifyContent: "flex-end", flexWrap: "nowrap", gap: 6 }}>
          {b.online && <button className={`btn small${busy === "id" ? " busy" : ""}`} onClick={() => run("id", async () => { await post(`/api/boards/${b.id}/identify`); say(`${b.name} is blinking`); })}>Blink lights</button>}
          {!b.online && (
            <button className={`btn small danger${busy === "rm" ? " busy" : ""}`} onClick={() => confirm(`Remove ${b.name}? Its room and devices lose their board.`) && run("rm", async () => { await del(`/api/boards/${b.id}`); say(`${b.name} removed`); })}>Remove</button>
          )}
        </div>
      </td>
    </tr>
  );
}
