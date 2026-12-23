"use client";

import { createContext, useCallback, useContext, useState } from "react";

type Toast = { id: number; text: string; error: boolean };
type Ctx = { say: (text: string) => void; fail: (e: unknown) => void };
const C = createContext<Ctx>({ say: () => {}, fail: () => {} });

export function Toaster({ children }: { children: React.ReactNode }) {
  const [items, setItems] = useState<Toast[]>([]);
  const push = useCallback((text: string, error: boolean) => {
    const id = Date.now() + Math.random();
    setItems((xs) => [...xs.slice(-2), { id, text, error }]);
    setTimeout(() => setItems((xs) => xs.filter((x) => x.id !== id)), error ? 7000 : 3000);
  }, []);
  const say = useCallback((t: string) => push(t, false), [push]);
  const fail = useCallback(
    (e: unknown) => {
      if (e instanceof DOMException && e.name === "AbortError") return;
      push(e instanceof Error ? e.message : String(e), true);
    },
    [push],
  );
  return (
    <C.Provider value={{ say, fail }}>
      {children}
      <div className="toasts" role="status" aria-live="polite">
        {items.map((t) => (
          <div key={t.id} className={`toast${t.error ? " error" : ""}`}>
            {t.text}
            <button onClick={() => setItems((xs) => xs.filter((x) => x.id !== t.id))}>Dismiss</button>
          </div>
        ))}
      </div>
    </C.Provider>
  );
}

export const useToast = () => useContext(C);

/**
 * Wraps an action: tracks which one is running (for a busy button) and turns
 * a failure into a toast. Returns [run, busyKey].
 */
export function useAction() {
  const { fail } = useToast();
  const [busy, setBusy] = useState<string | null>(null);
  const run = useCallback(
    async <T,>(key: string, f: () => Promise<T>): Promise<T | undefined> => {
      setBusy(key);
      try {
        return await f();
      } catch (e) {
        fail(e);
        return undefined;
      } finally {
        setBusy((b) => (b === key ? null : b));
      }
    },
    [fail],
  );
  return [run, busy] as const;
}
