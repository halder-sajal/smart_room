"use client";

import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useEffect, useRef, useState } from "react";
import { del, post, type Command, type Device, type Role, type ThermalEffect } from "@/lib/api";
import { useResource } from "@/lib/live";
import { useHome } from "@/lib/home";
import { effectWords, roleShort, roleWords, suggested, titleCase } from "@/lib/format";
import { useAction, useToast } from "@/components/Toast";
import { Back, Switch } from "@/components/Controls";
import { effectIcon, IconCheck, IconPath, IconRemote } from "@/components/Icons";

export default function DevicePage() {
  return (
    <Suspense>
      <DeviceScreen />
    </Suspense>
  );
}

type Slot = { label: string; role: Role; level: number; need: boolean; cmd?: Command };
type Step = "ready" | "listening" | "captured";

function DeviceScreen() {
  const id = Number(useSearchParams().get("id"));
  const home = useHome();
  const dev = useResource<Device>(id ? `/api/devices/${id}` : null, [`devices/${id}`]);
  const d = dev.data;
  const [sel, setSel] = useState<string | null>(null);
  const [custom, setCustom] = useState("");

  if (dev.error) {
    return (
      <div className="page">
        <Back href="/">Rooms</Back>
        <div className="empty"><h1 className="h2">This device no longer exists</h1></div>
      </div>
    );
  }
  if (!d) return <div className="page"><div className="skeleton" style={{ height: 480 }} /></div>;

  const room = home.rooms?.find((r) => r.id === d.room_id);
  const slots: Slot[] = [
    ...d.commands.map((c) => ({ label: c.label, role: c.role, level: c.level, need: false, cmd: c })),
    ...suggested(d.thermal_effect)
      .filter((s) => !d.commands.some((c) => c.label === s.label || (c.role === s.role && (s.role !== "speed" || c.level === s.level)) || (s.role.startsWith("power_") && c.role === "power")))
      .map((s) => ({ label: s.label, role: s.role, level: s.level ?? 0, need: !!s.need })),
  ];
  if (sel && !slots.some((s) => s.label === sel)) slots.push({ label: sel, role: "none", level: 0, need: false });
  const current = slots.find((s) => s.label === sel) ?? slots[0];
  const missingNeeded = slots.filter((s) => s.need && !s.cmd);

  return (
    <div className="page">
      <Back href={`/room?id=${d.room_id}`}>{room?.name ?? "Room"}</Back>
      <header>
        <h1 className="title">{d.name} buttons</h1>
        <p className="lede">
          MiniClimate copies the buttons from your own remote.
          {d.thermal_effect === "cools" || d.thermal_effect === "heats" ? ` It needs On and Off, or one Power button, to run the ${d.name} automatically.` : d.thermal_effect === "circulates" ? " It needs Off and at least one speed to run the fan automatically." : " Auto control never sends to it; these are for you."}
        </p>
      </header>
      {missingNeeded.length > 0 && d.commands.length > 0 && (
        <div className="note">Still needed for auto control: {missingNeeded.map((s) => titleCase(s.label)).join(", ")}.</div>
      )}

      <div style={{ display: "flex", flexWrap: "wrap", gap: 24, alignItems: "flex-start" }}>
        <section aria-label="Buttons" style={{ flex: "1 1 320px", minWidth: 280, display: "flex", flexDirection: "column", gap: 10 }}>
          {slots.map((s) => {
            const on = current?.label === s.label;
            return (
              <button key={s.label} aria-pressed={on} onClick={() => setSel(s.label)}
                style={{ display: "flex", alignItems: "center", gap: 14, minHeight: 64, padding: "0 18px", borderRadius: 16, border: `2px solid ${on ? "var(--blue)" : s.cmd ? "transparent" : "var(--line)"}`, borderStyle: s.cmd ? "solid" : "dashed", background: s.cmd ? "var(--card)" : "transparent", textAlign: "left", transition: "border-color .2s" }}>
                <span style={{ width: 36, height: 36, borderRadius: 10, display: "grid", placeItems: "center", background: s.cmd ? "var(--blue-soft)" : "var(--well)", color: s.cmd ? "var(--blue)" : "var(--muted)" }}>
                  {s.cmd ? <IconCheck size={18} /> : <IconPath d="M12 5v14M5 12h14" size={18} />}
                </span>
                <span style={{ flex: 1 }}>
                  <span style={{ display: "block", fontWeight: 600, fontSize: 17 }}>{titleCase(s.label)}</span>
                  <span style={{ display: "block", fontSize: 14, color: "var(--muted)" }}>
                    {s.cmd ? `Learned${roleShort(s.cmd) ? ` · used as ${roleShort(s.cmd)}` : ""}` : s.need ? "Not learned · needed for auto control" : "Not learned · optional"}
                  </span>
                </span>
              </button>
            );
          })}
          <form className="row" style={{ flexWrap: "nowrap" }} onSubmit={(e) => { e.preventDefault(); const l = custom.trim().toLowerCase(); if (l) { setSel(l); setCustom(""); } }}>
            <label className="sr" htmlFor="custom">Name of another button</label>
            <input id="custom" className="input" placeholder="Another button, e.g. swing" maxLength={31} value={custom} onChange={(e) => setCustom(e.target.value)} />
            <button className="btn" disabled={!custom.trim()}>Add</button>
          </form>
        </section>

        {current && (
          <Teach key={current.label} dev={d} slot={current} board={home.boardName(d.ir_board)} timeout={home.config?.boards.learn_timeout_s ?? 15} onChanged={dev.reload}
            onDone={() => { const next = slots.find((s) => s.need && !s.cmd && s.label !== current.label); if (next) setSel(next.label); }} />
        )}
      </div>

      <DeviceSettings dev={d} />
    </div>
  );
}

function Teach({ dev, slot, board, timeout, onChanged, onDone }: { dev: Device; slot: Slot; board: string; timeout: number; onChanged: () => void; onDone: () => void }) {
  const [step, setStep] = useState<Step>("ready");
  const [secs, setSecs] = useState(timeout);
  const [learned, setLearned] = useState<Command | null>(null);
  const [run, busy] = useAction();
  const { say, fail } = useToast();
  const abort = useRef<AbortController | null>(null);
  const name = titleCase(slot.label);
  const cmd = slot.cmd ?? learned ?? undefined;

  useEffect(() => () => abort.current?.abort(), []);
  useEffect(() => {
    if (step !== "listening") return;
    const t = setInterval(() => setSecs((s) => Math.max(0, s - 1)), 1000);
    return () => clearInterval(t);
  }, [step]);

  const listen = async (replace: boolean) => {
    if (replace && slot.cmd) {
      try {
        await del(`/api/devices/${dev.id}/commands/${encodeURIComponent(slot.label)}`);
      } catch (e) {
        fail(e);
        return;
      }
    }
    const ac = new AbortController();
    abort.current = ac;
    const guard = setTimeout(() => ac.abort(), (timeout + 10) * 1000);
    setSecs(timeout);
    setStep("listening");
    try {
      await post(`/api/devices/${dev.id}/learn`, { label: slot.label }, ac.signal);
      if (slot.role !== "none") await post(`/api/devices/${dev.id}/commands/${encodeURIComponent(slot.label)}/role`, { role: slot.role, level: slot.level });
      const fresh = await (await fetch(`/api/devices/${dev.id}`, { cache: "no-store" })).json() as Device;
      setLearned(fresh.commands.find((c) => c.label === slot.label) ?? null);
      setStep("captured");
      onChanged();
    } catch (e) {
      setStep("ready");
      if (!ac.signal.aborted) fail(e);
      onChanged();
    } finally {
      clearTimeout(guard);
    }
  };

  const steps = ["Listen", "Test", "Done"];
  const at = step === "ready" ? (cmd ? 2 : 0) : step === "listening" ? 0 : 1;

  return (
    <section aria-live="polite" className="card" style={{ flex: "2 1 520px", minWidth: 300, padding: 36, display: "flex", flexDirection: "column", alignItems: "center", textAlign: "center", gap: 22 }}>
      <ol aria-label="Steps" style={{ listStyle: "none", margin: 0, padding: 0, display: "flex", gap: 8, alignSelf: "stretch" }}>
        {steps.map((s, i) => (
          <li key={s} style={{ flex: 1, display: "flex", flexDirection: "column", gap: 8, fontSize: 14, fontWeight: 500, color: at >= i ? "var(--ink)" : "var(--muted)" }}>
            <span style={{ height: 4, borderRadius: 2, background: at > i || (cmd && step === "ready") ? "var(--blue)" : at === i ? "var(--blue-pale)" : "var(--well)", transition: "background .4s" }} />
            {s}
          </li>
        ))}
      </ol>

      {step === "ready" && !cmd && (
        <>
          <div style={{ width: 168, height: 168, borderRadius: "50%", display: "grid", placeItems: "center", background: "var(--bg)", color: "var(--blue)" }}><IconRemote /></div>
          <h2 className="h2" style={{ fontSize: 26 }}>Teach the {name} button</h2>
          <p style={{ lineHeight: 1.5, color: "var(--ink-2)", maxWidth: "46ch" }}>
            Point the {dev.name} remote at the {board} board from about 30 cm away. Start, then press {name} once within {timeout} seconds.
          </p>
          <button className="btn primary big" onClick={() => listen(false)}>Start listening</button>
        </>
      )}

      {step === "listening" && (
        <>
          <div style={{ position: "relative", width: 168, height: 168, display: "grid", placeItems: "center" }}>
            <span className="ring" style={{ position: "absolute", inset: 0, borderRadius: "50%", border: "3px solid var(--blue)" }} />
            <span className="ring" style={{ position: "absolute", inset: 0, borderRadius: "50%", border: "3px solid var(--blue)", animationDelay: ".6s" }} />
            <span className="num" style={{ width: 104, height: 104, borderRadius: "50%", background: "var(--blue)", display: "grid", placeItems: "center", fontSize: 44, color: "var(--on-blue)" }}>{secs}</span>
          </div>
          <h2 className="h2" style={{ fontSize: 26 }}>Press {name} on the remote now</h2>
          <p style={{ color: "var(--ink-2)" }}>The {board} board's light is blinking while it listens.</p>
          <button className="btn quiet" onClick={() => abort.current?.abort()}>Cancel</button>
        </>
      )}

      {step === "captured" && learned && (
        <>
          <div className="pop" style={{ width: 84, height: 84, borderRadius: "50%", background: "var(--ok)", display: "grid", placeItems: "center", color: "var(--on-blue)" }}><IconCheck /></div>
          <h2 className="h2" style={{ fontSize: 26 }}>Got it: a {learned.symbols}-pulse signal</h2>
          <Wave seed={learned.frame} n={learned.symbols} />
          <p style={{ lineHeight: 1.5, color: "var(--ink-2)", maxWidth: "46ch" }}>Send it once and check that the {dev.name} reacts. If it doesn't, teach it again closer to the board.</p>
          <div className="row" style={{ justifyContent: "center" }}>
            <button className={`btn big${busy === "test" ? " busy" : ""}`} onClick={() => run("test", async () => { await post(`/api/devices/${dev.id}/fire`, { label: slot.label }); say(`Sent ${name}`); })}>Test send</button>
            <button className="btn primary big" onClick={() => { setStep("ready"); say(`${name} saved`); onDone(); }}>It works</button>
            <button className="btn quiet big" onClick={() => listen(true)}>Teach again</button>
          </div>
        </>
      )}

      {step === "ready" && cmd && (
        <>
          <div className="pop" style={{ width: 84, height: 84, borderRadius: "50%", background: "var(--blue)", display: "grid", placeItems: "center", color: "var(--on-blue)" }}><IconCheck /></div>
          <h2 className="h2" style={{ fontSize: 26 }}>{name} is learned</h2>
          <RolePicker dev={dev} cmd={cmd} onChanged={onChanged} />
          <div className="row" style={{ justifyContent: "center" }}>
            <button className={`btn${busy === "test" ? " busy" : ""}`} onClick={() => run("test", async () => { await post(`/api/devices/${dev.id}/fire`, { label: slot.label }); say(`Sent ${name}`); })}>Test send</button>
            <button className="btn" onClick={() => listen(true)}>Teach again</button>
            <button className={`btn danger${busy === "del" ? " busy" : ""}`} onClick={() => confirm(`Forget the ${name} button?`) && run("del", async () => { await del(`/api/devices/${dev.id}/commands/${encodeURIComponent(slot.label)}`); say(`${name} forgotten`); onChanged(); })}>Forget</button>
          </div>
        </>
      )}
      <style>{`.ring{animation:ring 1.8s ease-out infinite}@keyframes ring{from{transform:scale(.6);opacity:.55}to{transform:scale(1.5);opacity:0}}`}</style>
    </section>
  );
}

function RolePicker({ dev, cmd, onChanged }: { dev: Device; cmd: Command; onChanged: () => void }) {
  const [run] = useAction();
  const { say } = useToast();
  const value = cmd.role === "speed" ? `speed:${cmd.level}` : cmd.role;
  const opts: { v: string; l: string }[] = [
    { v: "none", l: roleWords.none },
    ...(dev.thermal_effect === "circulates" ? [] : [{ v: "power_on", l: "On" }]),
    { v: "power_off", l: "Off" },
    { v: "power", l: roleWords.power },
    ...(dev.thermal_effect === "circulates" ? [1, 2, 3].map((l) => ({ v: `speed:${l}`, l: `Speed ${l}` })) : []),
    { v: "temp_up", l: roleWords.temp_up },
    { v: "temp_down", l: roleWords.temp_down },
  ];
  return (
    <label className="field" style={{ alignSelf: "stretch", maxWidth: 420, margin: "0 auto", width: "100%", textAlign: "left" }}>
      Auto control uses it as
      <select className="input" value={value} onChange={(e) => {
        const [role, level] = e.target.value.split(":");
        run("role", async () => { await post(`/api/devices/${dev.id}/commands/${encodeURIComponent(cmd.label)}/role`, { role, level: Number(level ?? 0) }); say("Saved"); onChanged(); });
      }}>
        {opts.map((o) => <option key={o.v} value={o.v}>{o.l}</option>)}
      </select>
    </label>
  );
}

/** A drawing of an IR burst, shaped by the frame so each button looks its own. */
function Wave({ seed, n }: { seed: number; n: number }) {
  let x = 0, d = "M0 60", r = seed * 9301 + 49297;
  const rnd = () => ((r = (r * 9301 + 49297) % 233280) / 233280);
  for (let i = 0; i < Math.min(n / 2, 60) && x < 600; i++) {
    const w = i < 1 ? 34 : rnd() > 0.55 ? 16 : 6;
    d += ` L${x} 14 L${x + w} 14 L${x + w} 60`;
    x += w + (i < 1 ? 16 : 5);
    d += ` L${x} 60`;
  }
  return (
    <svg viewBox="0 0 600 70" width="100%" style={{ maxWidth: 560 }} role="img" aria-label="Captured infrared signal">
      <path className="reveal" d={d} fill="none" stroke="var(--blue)" strokeWidth={2} />
    </svg>
  );
}

function DeviceSettings({ dev }: { dev: Device }) {
  const home = useHome();
  const router = useRouter();
  const [run, busy] = useAction();
  const { say } = useToast();
  const adopted = home.boards?.filter((b) => b.adopted) ?? [];
  const set = (what: string, body: object, done: string) => run(what, async () => { await post(`/api/devices/${dev.id}/${what}`, body); say(done); });
  const effects: ThermalEffect[] = ["cools", "circulates", "heats", "none"];
  const effectName: Record<ThermalEffect, string> = { cools: "Cools the room (AC)", circulates: "Moves air (fan)", heats: "Heats the room (heater)", none: "Manual only" };

  return (
    <section aria-labelledby="h-set" className="stack">
      <h2 id="h-set" className="h2">Device settings</h2>
      <div className="card" style={{ display: "flex", flexDirection: "column" }}>
        <div className="set-row">
          <div style={{ flex: 1 }}>
            <div id="dev-on" style={{ fontWeight: 600, fontSize: 17 }}>Use this device</div>
            <p className="hint">When off, MiniClimate never sends to it, not even from the buttons.</p>
          </div>
          <Switch on={dev.enabled} labelledBy="dev-on" onChange={(v) => set("enabled", { enabled: v }, v ? `${dev.name} turned on` : `${dev.name} turned off`)} />
        </div>
        <div className="set-row">
          <label className="field" style={{ flex: "1 1 260px" }}>
            What it does
            <select className="input" value={dev.thermal_effect} onChange={(e) => {
              if (!confirm("Changing what it does resets what MiniClimate has learned about it. Continue?")) return;
              set("thermal_effect", { effect: e.target.value }, "Saved · learning starts over");
            }}>
              {effects.map((x) => <option key={x} value={x}>{effectName[x]}</option>)}
            </select>
          </label>
          <span style={{ width: 40, height: 40, borderRadius: 12, display: "grid", placeItems: "center", background: "var(--bg)", alignSelf: "flex-end" }} aria-hidden="true"><IconPath d={effectIcon[dev.thermal_effect]} /></span>
          <label className="field" style={{ flex: "1 1 260px" }}>
            IR sent from
            <select className="input" value={dev.ir_board ?? ""} onChange={(e) => set("ir_board", { board: e.target.value || null }, "Saved")}>
              {adopted.map((b) => <option key={b.id} value={b.id}>{b.name}{b.online ? "" : " · offline"}</option>)}
              {!dev.ir_board && <option value="">No board</option>}
            </select>
          </label>
        </div>
        {(dev.thermal_effect === "cools" || dev.thermal_effect === "heats") && (
          <div className="set-row">
            <div style={{ flex: 1 }}>
              <div style={{ fontWeight: 600, fontSize: 17 }}>Start learning over</div>
              <p className="hint">Forget how fast this {effectWords[dev.thermal_effect].noun} {dev.thermal_effect === "heats" ? "heats" : "cools"} and how far the room drifts. Use it after moving or servicing the unit.</p>
            </div>
            <button className={`btn${busy === "reset_learning" ? " busy" : ""}`} onClick={() => confirm("Forget what was learned?") && set("reset_learning", {}, "Learning starts over")}>Start over</button>
          </div>
        )}
        <div className="set-row">
          <div style={{ flex: 1 }}>
            <div style={{ fontWeight: 600, fontSize: 17 }}>Remove {dev.name}</div>
            <p className="hint">Its learned buttons are deleted. History stays.</p>
          </div>
          <button className={`btn danger${busy === "delete" ? " busy" : ""}`} onClick={() => confirm(`Remove ${dev.name}?`) && run("delete", async () => { await del(`/api/devices/${dev.id}`); say(`${dev.name} removed`); router.push(`/room?id=${dev.room_id}`); })}>Remove</button>
        </div>
      </div>
      <style>{`.set-row{display:flex;flex-wrap:wrap;align-items:center;gap:16px 24px;padding:20px 24px}.set-row+.set-row{border-top:1px solid var(--line-2)}`}</style>
    </section>
  );
}
