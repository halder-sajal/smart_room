"use client";

import { useCallback, useEffect, useState } from "react";

export type ThemePref = "system" | "light" | "dark";
import { THEME_KEY as KEY } from "./theme-script";

function systemDark() {
  return typeof window !== "undefined" && window.matchMedia("(prefers-color-scheme: dark)").matches;
}

export function useTheme() {
  const [pref, setPrefState] = useState<ThemePref>("system");
  const [sysDark, setSysDark] = useState(false);

  useEffect(() => {
    const saved = localStorage.getItem(KEY);
    if (saved === "light" || saved === "dark") setPrefState(saved);
    setSysDark(systemDark());
    const mq = window.matchMedia("(prefers-color-scheme: dark)");
    const on = (e: MediaQueryListEvent) => setSysDark(e.matches);
    mq.addEventListener("change", on);
    // Keep several open tabs (and the side menu and Settings) in step.
    const sync = (e: StorageEvent) => {
      if (e.key !== KEY) return;
      const v = e.newValue === "light" || e.newValue === "dark" ? e.newValue : "system";
      apply(v);
      setPrefState(v);
    };
    const local = (e: Event) => setPrefState((e as CustomEvent<ThemePref>).detail);
    window.addEventListener("storage", sync);
    window.addEventListener(KEY, local);
    return () => {
      mq.removeEventListener("change", on);
      window.removeEventListener("storage", sync);
      window.removeEventListener(KEY, local);
    };
  }, []);

  const setPref = useCallback((v: ThemePref) => {
    if (v === "system") localStorage.removeItem(KEY);
    else localStorage.setItem(KEY, v);
    apply(v);
    setPrefState(v);
    window.dispatchEvent(new CustomEvent(KEY, { detail: v }));
  }, []);

  const dark = pref === "dark" || (pref === "system" && sysDark);
  return { pref, setPref, dark };
}

function apply(v: ThemePref) {
  const el = document.documentElement;
  if (v === "system") delete el.dataset.theme;
  else el.dataset.theme = v;
}
