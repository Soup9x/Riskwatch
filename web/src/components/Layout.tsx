import { useEffect, useRef, useState, type FormEvent, type ReactNode } from "react";
import { Link, matchPath, NavLink, Outlet, useLocation, useNavigate } from "react-router";
import { useHealth, useLogout, useSecurityStatus } from "../api/queries";
import { useUser } from "../lib/user";
import {
  ActivityIcon,
  ChevronIcon,
  EyeLogo,
  GearIcon,
  ListIcon,
  LogoutIcon,
  MenuIcon,
  SearchIcon,
  ShieldIcon,
  SourceIcon,
  TvIcon,
  UserIcon,
} from "./icons";
import { CastProvider } from "./Cast";
import { DockProvider } from "./PlayerDock";
import { EventModalHost } from "./sports";

type Item = { to: string; label: string; end?: boolean };
type Section = { key: string; label: string; icon: ReactNode; admin?: boolean; items: Item[] };

const sections: Section[] = [
  {
    key: "watch",
    label: "Watch",
    icon: <TvIcon />,
    items: [
      { to: "/", label: "Live Events", end: true },
      { to: "/guide", label: "Guide", end: true },
      { to: "/redzone", label: "RedZone" },
      { to: "/sports", label: "Sports schedule", end: true },
      { to: "/calendar", label: "Calendar" },
      { to: "/teams", label: "My teams" },
      { to: "/search", label: "Search" },
    ],
  },
  {
    key: "channels",
    label: "Channels",
    icon: <ListIcon />,
    admin: true,
    items: [
      { to: "/channels", label: "Channels", end: true },
      { to: "/auto", label: "Automatic channels" },
      { to: "/fix", label: "Fix" },
      { to: "/channels/rules", label: "Sync rules" },
    ],
  },
  {
    key: "sources",
    label: "Sources",
    icon: <SourceIcon />,
    admin: true,
    items: [
      { to: "/providers", label: "Providers" },
      { to: "/guide/sources", label: "Guide sources" },
      { to: "/guide/matching", label: "Guide matching" },
      { to: "/sports/leagues", label: "Sports leagues" },
    ],
  },
  {
    key: "admin",
    label: "Admin",
    icon: <GearIcon />,
    admin: true,
    items: [
      { to: "/dashboard", label: "Dashboard" },
      { to: "/stream-health", label: "Stream health" },
      { to: "/users", label: "Users" },
      { to: "/security", label: "Security" },
      { to: "/notifications", label: "Notifications" },
      { to: "/system", label: "System", end: true },
      { to: "/system/updates", label: "Updates" },
      { to: "/api-docs", label: "API docs" },
    ],
  },
];

const OPEN_KEY = "riskwatch.nav.open";

function savedOpen(): Record<string, boolean> {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(OPEN_KEY) ?? "null");
    if (v && typeof v === "object") return v as Record<string, boolean>;
  } catch {
    // fall through to the default
  }
  return { watch: true, channels: true };
}

/** useNotificationTaps opens the page a tapped push notification links to
 * (sent by /sw.js) without reloading, so a playing stream keeps playing. */
function useNotificationTaps() {
  const navigate = useNavigate();
  useEffect(() => {
    if (typeof navigator === "undefined" || !("serviceWorker" in navigator)) return;
    const onMessage = (e: MessageEvent) => {
      const d = e.data as { type?: unknown; path?: unknown } | null;
      if (d?.type === "riskwatch:navigate" && typeof d.path === "string" && d.path.startsWith("/") && !d.path.startsWith("//")) {
        navigate(d.path);
      }
    };
    navigator.serviceWorker.addEventListener("message", onMessage);
    return () => navigator.serviceWorker.removeEventListener("message", onMessage);
  }, [navigate]);
}

export default function Layout() {
  const [menu, setMenu] = useState(false);
  const location = useLocation();
  useNotificationTaps();
  // Close the phone menu after navigating. Comparing during render avoids an
  // effect that only mirrors state.
  const [path, setPath] = useState(location.pathname);
  if (path !== location.pathname) {
    setPath(location.pathname);
    setMenu(false);
  }
  return (
    <CastProvider>
      <DockProvider>
        <div className="flex min-h-screen">
          <aside className="sticky top-0 hidden h-screen w-64 shrink-0 lg:block">
            <Sidebar />
          </aside>
          {menu && (
            <div className="fixed inset-0 z-[60] bg-black/70 lg:hidden" onMouseDown={() => setMenu(false)}>
              <aside
                className="rw-pop h-full w-72 max-w-[85vw] bg-sidebar pb-[env(safe-area-inset-bottom)] pl-[env(safe-area-inset-left)]"
                onMouseDown={(e) => e.stopPropagation()}
              >
                <Sidebar />
              </aside>
            </div>
          )}
          <div className="flex min-w-0 flex-1 flex-col">
            <header className="sticky top-0 z-30 flex items-center gap-3 border-b border-border bg-sidebar/95 px-4 py-3 backdrop-blur lg:hidden">
              <button
                type="button"
                onClick={() => setMenu(true)}
                className="rounded-lg p-1.5 text-muted hover:bg-panel-hover hover:text-strong"
                aria-label="Open menu"
              >
                <MenuIcon size={20} />
              </button>
              <Brand />
            </header>
            <main className="min-w-0 flex-1 px-5 py-6 sm:px-8 lg:px-10 lg:py-8">
              <TwoFactorBanner />
              <Outlet />
            </main>
            <EventModalHost />
          </div>
        </div>
      </DockProvider>
    </CastProvider>
  );
}

function Brand() {
  return (
    <Link to="/" className="flex items-center gap-2.5">
      <span className="flex h-8 w-8 items-center justify-center rounded-[10px] bg-[#7f1d1d] text-[#fecaca] shadow-lg shadow-accent/30 ring-1 ring-[#991b1b]">
        <EyeLogo size={17} />
      </span>
      <span className="font-display text-lg font-bold tracking-tight text-strong">Riskwatch</span>
    </Link>
  );
}

function Sidebar() {
  const user = useUser();
  const { pathname } = useLocation();
  const [open, setOpen] = useState(savedOpen);
  const visible = sections.filter((s) => !s.admin || user.role === "admin");

  const toggle = (key: string, now: boolean) => {
    const next = { ...open, [key]: !now };
    setOpen(next);
    try {
      localStorage.setItem(OPEN_KEY, JSON.stringify(next));
    } catch {
      // private mode: the choice just isn't remembered
    }
  };

  return (
    <div className="flex h-full flex-col gap-1 overflow-y-auto border-r border-border bg-sidebar px-3 py-5">
      <div className="px-2 pb-4">
        <Brand />
      </div>
      <QuickSearch />
      <nav className="mt-2 flex flex-col gap-1" aria-label="Main">
        {visible.map((s) => {
          const hasActive = s.items.some((i) => matchPath({ path: i.to, end: i.end ?? false }, pathname));
          // A section with the current page always shows it.
          const isOpen = hasActive || (open[s.key] ?? false);
          return (
            <div key={s.key} className="flex flex-col">
              <button
                type="button"
                onClick={() => toggle(s.key, isOpen)}
                aria-expanded={isOpen}
                className={`group flex items-center gap-2.5 rounded-lg px-2.5 py-2 text-left text-[13px] font-semibold transition-colors hover:bg-panel-hover ${
                  hasActive ? "text-strong" : "text-muted hover:text-fg"
                }`}
              >
                <span className={hasActive ? "text-accent-fg" : ""}>{s.icon}</span>
                <span className="flex-1">{s.label}</span>
                <span className={`transition-transform ${isOpen ? "" : "-rotate-90"}`}>
                  <ChevronIcon size={14} />
                </span>
              </button>
              {isOpen && (
                <div className="mt-0.5 mb-1.5 ml-[1.15rem] flex flex-col gap-0.5 border-l border-border pl-2.5">
                  {s.items.map((item) => (
                    <NavLink
                      key={item.to}
                      to={item.to}
                      end={item.end}
                      className={({ isActive }) =>
                        `relative rounded-lg px-3 py-1.5 text-sm transition-colors ${
                          isActive
                            ? "bg-accent-soft font-semibold text-strong ring-1 ring-accent-line before:absolute before:top-1/2 before:-left-[11px] before:h-4 before:w-0.5 before:-translate-y-1/2 before:rounded-full before:bg-live"
                            : "text-muted hover:bg-panel-hover hover:text-fg"
                        }`
                      }
                    >
                      {item.label}
                    </NavLink>
                  ))}
                </div>
              )}
            </div>
          );
        })}
      </nav>
      <div className="mt-auto pt-4">
        <UserBox />
      </div>
    </div>
  );
}

/** QuickSearch is always visible in the sidebar and opens the Search page.
 * "/" or Ctrl/Cmd+K jumps to it from anywhere. */
function QuickSearch() {
  const [q, setQ] = useState("");
  const navigate = useNavigate();
  const ref = useRef<HTMLInputElement>(null);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement | null;
      const typing = !!el && (el.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(el.tagName));
      if ((e.key === "k" && (e.ctrlKey || e.metaKey)) || (e.key === "/" && !typing)) {
        // Only the visible copy of the sidebar takes the shortcut.
        if (!ref.current || ref.current.offsetParent === null) return;
        e.preventDefault();
        ref.current.focus();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    navigate(q.trim() ? `/search?q=${encodeURIComponent(q.trim())}` : "/search");
    setQ("");
    ref.current?.blur();
  };
  return (
    <form onSubmit={submit} className="px-1">
      <label className="flex items-center gap-2 rounded-xl border border-border bg-field px-3 py-2 text-muted transition-colors focus-within:border-accent-fg/60">
        <SearchIcon size={15} />
        <input
          ref={ref}
          type="search"
          value={q}
          onChange={(e) => setQ(e.target.value)}
          placeholder="Search…"
          aria-label="Search channels and streams"
          className="min-w-0 flex-1 bg-transparent text-sm text-fg placeholder:text-muted/70 focus:outline-none"
        />
        <kbd className="rounded-md bg-panel-hover px-1.5 py-0.5 font-sans text-[10px] text-muted">/</kbd>
      </label>
    </form>
  );
}

/** UserBox is the account button at the bottom of the sidebar; it opens a
 * menu of the account pages and sign-out. */
function UserBox() {
  const user = useUser();
  const logout = useLogout();
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpen(false);
    };
    document.addEventListener("mousedown", onDown);
    window.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      window.removeEventListener("keydown", onKey);
    };
  }, [open]);
  const item = "flex w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-left text-sm text-fg transition-colors hover:bg-panel-hover hover:text-strong";
  const close = () => setOpen(false);
  return (
    <div ref={ref} className="relative">
      {open && (
        <div role="menu" aria-label="Account" className="rw-pop absolute inset-x-0 bottom-full z-50 mb-2 rounded-xl border border-[#2a2a30] bg-panel p-1.5 shadow-2xl shadow-black/70">
          <Link role="menuitem" to="/account" className={item} onClick={close}>
            <UserIcon /> Profile and apps
          </Link>
          <Link role="menuitem" to="/account/security" className={item} onClick={close}>
            <ShieldIcon /> <span className="flex-1">Security</span>
            {!user.two_factor && <span className="rounded-full bg-warn/15 px-1.5 py-0.5 text-[10px] font-medium text-warn">2FA off</span>}
          </Link>
          <Link role="menuitem" to="/account/activity" className={item} onClick={close}>
            <ActivityIcon /> Activity and devices
          </Link>
          {user.role === "admin" && (
            <Link role="menuitem" to="/security" className={item} onClick={close}>
              <ListIcon /> Everyone's sign-ins
            </Link>
          )}
          <div className="my-1 border-t border-border" />
          <button role="menuitem" type="button" className={item} onClick={() => logout.mutate()}>
            <LogoutIcon /> Sign out
          </button>
        </div>
      )}
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        aria-expanded={open}
        aria-haspopup="menu"
        className={`flex w-full items-center gap-2.5 rounded-xl border bg-panel p-2.5 text-left transition-colors ${open ? "border-raised-line" : "border-border hover:border-raised-line"}`}
        title="Your account"
      >
        <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-[#450a0a] text-sm font-bold text-[#fecaca] uppercase">
          {user.username.slice(0, 1)}
        </span>
        <span className="min-w-0 flex-1">
          <span className="block truncate text-sm font-semibold text-strong">{user.username}</span>
          <HealthLine role={user.role} />
        </span>
        <span className={`text-muted transition-transform ${open ? "" : "rotate-180"}`}>
          <ChevronIcon />
        </span>
      </button>
    </div>
  );
}

/** TwoFactorBanner tells an admin the server requires 2FA they don't have. */
function TwoFactorBanner() {
  const user = useUser();
  const status = useSecurityStatus();
  const { pathname } = useLocation();
  if (user.role !== "admin" || !status.data?.setup_required || pathname === "/account/security") return null;
  return (
    <div className="mb-5 flex flex-wrap items-center justify-between gap-3 rounded-xl border border-warn/40 bg-warn/10 px-4 py-3 text-sm text-warn">
      <span>This server requires two-factor sign-in for admins. Admin pages stay locked until you turn it on.</span>
      <Link to="/account/security" className="rounded-lg border border-warn/50 px-3 py-1 font-medium hover:bg-warn/10">
        Turn it on
      </Link>
    </div>
  );
}

function HealthLine({ role }: { role: string }) {
  const { data, isError } = useHealth();
  const ok = data?.status === "ok" && !isError;
  const label = isError ? "server unreachable" : !data ? "checking…" : ok ? "healthy" : "degraded";
  return (
    <span className="flex items-center gap-1.5 text-xs text-muted">
      <span className={`h-1.5 w-1.5 rounded-full ${ok ? "bg-ok" : data || isError ? "bg-warn" : "bg-muted"}`} />
      <span className="truncate">
        {role === "admin" ? "Admin" : "Viewer"} · {label}
      </span>
    </span>
  );
}
