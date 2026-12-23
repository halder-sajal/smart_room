"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { useLive, useResource } from "@/lib/live";
import type { BoardView } from "@/lib/api";
import { useTheme } from "@/lib/theme";
import { IconChip, IconGear, IconHome, IconMoon, IconPulse, IconSun, Logo } from "./Icons";

const links = [
  { href: "/", label: "Rooms", icon: IconHome, match: ["/", "/room", "/device", "/add"] },
  { href: "/boards", label: "Boards", icon: IconChip, match: ["/boards"] },
  { href: "/history", label: "History", icon: IconPulse, match: ["/history"] },
  { href: "/settings", label: "Settings", icon: IconGear, match: ["/settings"] },
];

export function Shell({ children }: { children: React.ReactNode }) {
  const path = (usePathname() || "/").replace(/\/$/, "") || "/";
  const { connected } = useLive();
  const boards = useResource<BoardView[]>("/api/boards", ["boards"]);
  const adopted = boards.data?.filter((b) => b.adopted) ?? [];
  const online = adopted.filter((b) => b.online).length;
  const fresh = boards.data?.filter((b) => !b.adopted && b.online).length ?? 0;
  const theme = useTheme();

  return (
    <div className="shell">
      <nav className="nav" aria-label="Main">
        <div className="brand-row">
          <Link href="/" className="brand">
            <Logo />
            MiniClimate
          </Link>
          <button type="button" className="theme-btn" onClick={() => theme.setPref(theme.dark ? "light" : "dark")}
            aria-label={theme.dark ? "Switch to light mode" : "Switch to dark mode"} title={theme.dark ? "Light mode" : "Dark mode"}>
            {theme.dark ? <IconSun /> : <IconMoon />}
          </button>
        </div>
        {links.map((l) => {
          const Icon = l.icon;
          const here = l.match.includes(path);
          return (
            <Link key={l.href} href={l.href} className="nav-link" aria-current={here ? "page" : undefined}>
              <Icon />
              {l.label}
              {l.href === "/boards" && fresh > 0 && (
                <span className="num" style={{ marginLeft: "auto", minWidth: 22, height: 22, borderRadius: 11, background: "var(--blue)", color: "var(--on-blue)", fontSize: 13, display: "grid", placeItems: "center" }} aria-label={`${fresh} new`}>
                  {fresh}
                </span>
              )}
            </Link>
          );
        })}
        <div className="nav-foot" role="status">
          <span className={`dot ${connected ? "ok" : "warn"}`} style={{ width: 8, height: 8 }} />
          {connected
            ? `Live · ${online} of ${adopted.length} board${adopted.length === 1 ? "" : "s"} online`
            : "Reconnecting to the controller…"}
        </div>
      </nav>
      <main className="main">{children}</main>
    </div>
  );
}
