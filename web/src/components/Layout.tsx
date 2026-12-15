import { useState, type FormEvent } from "react";
import { NavLink, Outlet, useNavigate } from "react-router";
import { useHealth } from "../api/queries";

const nav = [
  { to: "/", label: "Live Events", end: true },
  { to: "/search", label: "Search" },
  { to: "/channels", label: "Channels", end: true },
  { to: "/channels/rules", label: "Sync rules" },
  { to: "/providers", label: "Providers" },
  { to: "/guide", label: "Guide", end: true },
  { to: "/guide/matching", label: "Guide matching" },
  { to: "/guide/sources", label: "Guide sources" },
  { to: "/system", label: "System" },
];

export default function Layout() {
  return (
    <div className="flex min-h-screen">
      <aside className="sticky top-0 flex h-screen w-52 shrink-0 flex-col border-r border-border bg-panel">
        <div className="flex items-center gap-2 px-4 py-4">
          <img src="/favicon.svg" alt="" className="h-6 w-6" />
          <span className="text-lg font-semibold tracking-tight">Riskwatch</span>
        </div>
        <QuickSearch />
        <nav className="flex flex-col gap-0.5 px-2">
          {nav.map((item) => (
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
        <div className="mt-auto px-4 py-3">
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
