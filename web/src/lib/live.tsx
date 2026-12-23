"use client";

import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
import { api, type ControlStatus } from "./api";

export type Activity = { message: string; ts_ms: number };
export type Telemetry = { board_id: string; ts_ms: number; ok: boolean; temp_c: number | null; humidity_pct: number | null };

type Live = {
  /** Latest control status, pushed after every pass. */
  status: ControlStatus | null;
  activity: Activity[];
  /** The stream is open. */
  connected: boolean;
  /** Bumps on every (re)connect, so views refetch what they show. */
  epoch: number;
  subscribe: (f: (resource: string) => void) => () => void;
  refreshStatus: () => void;
};

const Ctx = createContext<Live | null>(null);

export function LiveProvider({ children }: { children: React.ReactNode }) {
  const [status, setStatus] = useState<ControlStatus | null>(null);
  const [activity, setActivity] = useState<Activity[]>([]);
  const [connected, setConnected] = useState(false);
  const [epoch, setEpoch] = useState(0);
  const listeners = useRef(new Set<(r: string) => void>());

  const emit = useCallback((r: string) => listeners.current.forEach((f) => f(r)), []);
  const refreshStatus = useCallback(() => {
    api<ControlStatus>("/api/control/status").then(setStatus, () => {});
  }, []);

  useEffect(() => {
    let es: EventSource | null = null;
    let retry: ReturnType<typeof setTimeout> | undefined;
    let closed = false;
    const open = () => {
      es = new EventSource("/api/stream");
      es.onopen = () => {
        setConnected(true);
        setEpoch((e) => e + 1);
        refreshStatus();
        api<{ events: { message: string; ago_s: number }[] }>("/api/events").then(
          (r) => setActivity(r.events.map((e) => ({ message: e.message, ts_ms: Date.now() - e.ago_s * 1000 }))),
          () => {},
        );
      };
      es.onerror = () => {
        setConnected(false);
        // The browser retries by itself unless the server closed the stream for good.
        if (es?.readyState === EventSource.CLOSED && !closed) {
          retry = setTimeout(open, 3000);
        }
      };
      es.addEventListener("status", (e) => setStatus(JSON.parse((e as MessageEvent).data)));
      es.addEventListener("activity", (e) => {
        const a = JSON.parse((e as MessageEvent).data) as Activity;
        setActivity((xs) => [a, ...xs].slice(0, 100));
      });
      es.addEventListener("changed", (e) => emit(JSON.parse((e as MessageEvent).data).resource));
      es.addEventListener("board", () => emit("boards"));
      es.addEventListener("telemetry", () => emit("telemetry"));
    };
    open();
    return () => {
      closed = true;
      clearTimeout(retry);
      es?.close();
    };
  }, [emit, refreshStatus]);

  const subscribe = useCallback((f: (r: string) => void) => {
    listeners.current.add(f);
    return () => void listeners.current.delete(f);
  }, []);

  const value = useMemo(
    () => ({ status, activity, connected, epoch, subscribe, refreshStatus }),
    [status, activity, connected, epoch, subscribe, refreshStatus],
  );
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useLive(): Live {
  const v = useContext(Ctx);
  if (!v) throw new Error("useLive outside LiveProvider");
  return v;
}

/**
 * Fetches path and keeps it fresh: refetched on reconnect and whenever a
 * changed resource starts with one of watch (e.g. "rooms", "devices/3").
 * A null path fetches nothing.
 */
export function useResource<T>(path: string | null, watch: string[] = []) {
  const { epoch, subscribe } = useLive();
  const [data, setData] = useState<T | undefined>(undefined);
  const [error, setError] = useState<string | null>(null);
  const [tick, setTick] = useState(0);
  const reload = useCallback(() => setTick((t) => t + 1), []);
  const key = watch.join("|");

  useEffect(() => {
    if (!path) return;
    let live = true;
    api<T>(path).then(
      (d) => {
        if (live) {
          setData(d);
          setError(null);
        }
      },
      (e: Error) => live && setError(e.message),
    );
    return () => {
      live = false;
    };
  }, [path, epoch, tick]);

  useEffect(() => {
    if (!key) return;
    const prefixes = key.split("|");
    let timer: ReturnType<typeof setTimeout> | undefined;
    const off = subscribe((r) => {
      if (prefixes.some((p) => r === p || r.startsWith(p + "/") || p.startsWith(r + "/"))) {
        clearTimeout(timer);
        timer = setTimeout(reload, 150); // one refetch for a burst of changes
      }
    });
    return () => {
      clearTimeout(timer);
      off();
    };
  }, [key, subscribe, reload]);

  return { data, error, reload, loading: data === undefined && !error };
}

/** A clock that re-renders every period ms, for "8 s ago" labels. */
export function useNow(period = 1000) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), period);
    return () => clearInterval(t);
  }, [period]);
  return now;
}
