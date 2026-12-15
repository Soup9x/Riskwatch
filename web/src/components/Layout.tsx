import { useState, type FormEvent } from "react";
import { Link, NavLink, Outlet, useNavigate } from "react-router";
import { useHealth, useLogout } from "../api/queries";
import { useUser } from "../lib/user";

const nav = [
  { to: "/", label: "Live Events", end: true },
  { to: "/search", label: "Search" },
  { to: "/guide", label: "Guide", end: true },
  { to: "/sports", label: "Sports schedule", end: true },
  { to: "/dashboard", label: "Dashboard", admin: true },
  { to: "/channels", label: "Channels", end: true, admin: true },
  { to: "/auto", label: "Automatic channels", admin: true },
  { to: "/fix", label: "Fix", admin: true },
  { to: "/channels/rules", label: "Sync rules", admin: true },
  { to: "/providers", label: "Providers", admin: true },
  { to: "/guide/matching", label: "Guide matching", admin: true },
  { to: "/guide/sources", label: "Guide sources", admin: true },
  { to: "/sports/leagues", label: "Sports leagues", admin: true },
  { to: "/users", label: "Users", admin: true },
  { to: "/notifications", label: "Notifications", admin: true },
  { to: "/system", label: "System", admin: true },
];

export default function Layout() {
  const user = useUser();
  const items = nav.filter((n) => !n.admin || user.role === "admin");
  return (
    <div className="flex min-h-screen">
      <aside className="sticky top-0 flex h-screen w-52 shrink-0 flex-col border-r border-border bg-panel">
        <div className="flex items-center gap-2 px-4 py-4">
          <img src="/favicon.svg" alt="" className="h-6 w-6" />
          <span className="text-lg font-semibold tracking-tight">Riskwatch</span>
        </div>
        <QuickSearch />
        <nav className="flex flex-col gap-0.5 px-2">
          {items.map((item) => (
            <NavLink
              key={item.to}
              to={item.to}
              end={item.end}
              className={({ isActive }) =>
                `rounded-md px-3 py-1.5 text-sm ${
                  isActive ? "bg-panel-hover text-fg" : "text-muted hover:bg-panel-hover hover:text-fg"
                }`
              }
            >
              {item.label}
            </NavLink>
          ))}
        </nav>
        <div className="mt-auto flex flex-col gap-2 px-4 py-3">
          <UserBox />
          <HealthDot />
        </div>
      </aside>
      <main className="min-w-0 flex-1 px-6 py-5">
        <Outlet />
      </main>
    </div>
  );
}

/** QuickSearch is always visible in the sidebar and opens the Search page. */
function QuickSearch() {
  const [q, setQ] = useState("");
  const navigate = useNavigate();
  const submit = (e: FormEvent) => {
    e.preventDefault();
    navigate(q.trim() ? `/search?q=${encodeURIComponent(q.trim())}` : "/search");
    setQ("");
  };
  return (
    <form onSubmit={submit} className="px-3 pb-3">
      <input
        type="search"
        value={q}
        onChange={(e) => setQ(e.target.value)}
        placeholder="Search…"
        aria-label="Search channels and streams"
        className="w-full rounded-md border border-border bg-surface px-2.5 py-1 text-sm placeholder:text-muted/70 focus:border-muted focus:outline-none"
      />
    </form>
  );
}

function UserBox() {
  const user = useUser();
  const logout = useLogout();
  return (
    <div className="flex items-center justify-between gap-2 text-sm">
      <Link to="/account" className="min-w-0 truncate text-muted hover:text-fg" title="Your account and client URLs">
        {user.username}
        {user.role === "admin" && <span className="ml-1 text-[10px] uppercase tracking-wide">admin</span>}
      </Link>
      <button type="button" onClick={() => logout.mutate()} className="text-xs text-muted hover:text-fg">
        Sign out
      </button>
    </div>
  );
}

function HealthDot() {
  const { data, isError } = useHealth();
  const ok = data?.status === "ok" && !isError;
  const label = isError ? "Server unreachable" : !data ? "Checking…" : ok ? "Server healthy" : "Server degraded";
  return (
    <div className="flex items-center gap-2 text-xs text-muted">
      <span className={`h-2 w-2 rounded-full ${ok ? "bg-ok" : data || isError ? "bg-warn" : "bg-muted"}`} />
      {label}
    </div>
  );
}
