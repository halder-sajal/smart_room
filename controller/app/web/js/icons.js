// Small inline-SVG icon helpers, decorative only (aria-hidden) — the
// adjacent text always carries the meaning.

export function iconPlus() {
  return `<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" aria-hidden="true"><path d="M12 5v14M5 12h14"/></svg>`;
}

export function iconChevronRight() {
  return `<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M9 18l6-6-6-6"/></svg>`;
}

export function iconArrowLeft() {
  return `<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M19 12H5M12 19l-7-7 7-7"/></svg>`;
}

export function iconDroplet() {
  return `<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 2s7 7.5 7 12a7 7 0 1 1-14 0c0-4.5 7-12 7-12z"/></svg>`;
}

export function icon(kind) {
  const paths = {
    cools: "M12 2v20M3.34 7l17.32 10M3.34 17l17.32-10M9 4l3 3 3-3M9 20l3-3 3 3M4 10l4-1-1-4M17 19l-1-4 4-1M4 14l4 1-1 4M17 5l-1 4 4 1",
    heats: "M12 2C12 8 4 10 5 16a7 7 0 0 0 14-1c0-4-2-6-3-7 0 2-1 3-2 3 1-4 0-6-2-9Z",
    circulates: "M10 12a2 2 0 1 0 4 0 2 2 0 0 0-4 0M10 11C6 4 14 0 16 5c1 2-2 3-3 5M14 11c9 0 8 9 3 9-2 0-2-4-4-6M11 14c-4 8-12 2-8-2 2-2 4 1 7 0",
    room: "M3 10l9-7 9 7v10H3zM10 20v-6h4v6",
    none: "M12 3v9M7 6a8 8 0 1 0 10 0",
    event: "M3 12h5l3-8 4 16 3-8h3",
    adaptive: "M3 9a9 9 0 0 1 16-3l2 3m0-5v5h-5M21 15a9 9 0 0 1-16 3l-2-3m0 5v-5h5",
    eco: "M5 18C0 6 14 7 20 3c2 14-5 20-15 15ZM3 21l11-10",
    pause: "M8 5v14m8-14v14",
    resume: "M6 4l13 8-13 8z",
    clock: "M12 3a9 9 0 1 0 0 18 9 9 0 1 0 0-18M12 7v5l3 2",
    settings: "M3 7h4m4 0h10M3 17h10m4 0h4M7 7a2 2 0 1 0 4 0 2 2 0 1 0-4 0m6 10a2 2 0 1 0 4 0 2 2 0 1 0-4 0",
  };
  return `<svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${paths[kind] || paths.none}"/></svg>`;
}
