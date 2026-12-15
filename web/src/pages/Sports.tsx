import { useMemo, useState } from "react";
import { Link } from "react-router";
import { useLeagues, useSportsEvents } from "../api/queries";
import type { SportsEvent } from "../api/types";
import { Badge, Empty, ErrorText, Input, Logo, PageHeader, Select } from "../components/ui";
import { dayLabel, eventSubtitle, eventTitle, groupByDay, startLabel } from "../lib/sports";
import { useDebounced } from "../lib/useDebounced";
import { useUser } from "../lib/user";
import { WatchLink } from "../components/WatchButton";

const ranges = [
  { v: "upcoming", label: "Next 7 days" },
  { v: "today", label: "Today" },
  { v: "month", label: "Next 30 days" },
  { v: "past", label: "Past 3 days" },
] as const;
type Range = (typeof ranges)[number]["v"];

function rangeWindow(range: Range, now: Date): { from: string; to: string } {
  const h = 3_600_000;
  const startOfDay = new Date(now);
  startOfDay.setHours(0, 0, 0, 0);
  switch (range) {
    case "today":
      return { from: startOfDay.toISOString(), to: new Date(startOfDay.getTime() + 24 * h).toISOString() };
    case "month":
      return { from: new Date(now.getTime() - 6 * h).toISOString(), to: new Date(now.getTime() + 30 * 24 * h).toISOString() };
    case "past":
      return { from: new Date(now.getTime() - 72 * h).toISOString(), to: now.toISOString() };
    default:
      return { from: new Date(now.getTime() - 6 * h).toISOString(), to: new Date(now.getTime() + 7 * 24 * h).toISOString() };
  }
}

export default function SportsPage() {
  const user = useUser();
  const leagues = useLeagues();
  const [range, setRange] = useState<Range>("upcoming");
  const [leagueId, setLeagueId] = useState<number | "">("");
  const [q, setQ] = useState("");
  const query = useDebounced(q.trim());
  // Fixed per range change so the query key (and cache) stays stable.
  const win = useMemo(() => {
    const now = new Date();
    now.setSeconds(0, 0);
    return rangeWindow(range, now);
  }, [range]);
  const events = useSportsEvents({ ...win, league_id: leagueId || undefined, q: query || undefined, limit: 1000 });
  const groups = useMemo(() => groupByDay(events.data?.items ?? []), [events.data]);

  return (
    <section>
      <PageHeader
        title="Sports schedule"
        subtitle="Games and race sessions of the leagues Riskwatch follows, in your time zone."
        actions={
          user.role === "admin" && (
            <Link to="/sports/leagues" className="text-sm text-muted underline decoration-border underline-offset-2 hover:text-fg">
              Manage leagues
            </Link>
          )
        }
      />
      <div className="mb-4 flex flex-wrap items-center gap-2">
        <Select value={range} onChange={(e) => setRange(e.target.value as Range)} aria-label="Time range">
          {ranges.map((r) => (
            <option key={r.v} value={r.v}>
              {r.label}
            </option>
          ))}
        </Select>
        <Select value={leagueId} onChange={(e) => setLeagueId(e.target.value ? Number(e.target.value) : "")} aria-label="League">
          <option value="">All leagues</option>
          {leagues.data?.map((l) => (
            <option key={l.id} value={l.id}>
              {l.name}
            </option>
          ))}
        </Select>
        <Input value={q} onChange={(e) => setQ(e.target.value)} type="search" placeholder="Team, race, league…" className="w-64" />
        {events.data && (
          <span className="text-xs text-muted">
            {events.data.total.toLocaleString()} event{events.data.total === 1 ? "" : "s"}
          </span>
        )}
      </div>
      <ErrorText error={events.error ?? leagues.error} />
      {leagues.data?.length === 0 && (
        <Empty>
          No leagues followed yet.{" "}
          {user.role === "admin" ? (
            <Link to="/sports/leagues" className="underline">
              Add some
            </Link>
          ) : (
            "Ask an admin to add some."
          )}
        </Empty>
      )}
      {leagues.data?.length !== 0 && events.data?.items.length === 0 && <Empty>No events in this range.</Empty>}
      <div className="flex flex-col gap-5">
        {groups.map((g) => (
          <div key={g.day}>
            <h2 className="mb-1.5 text-xs font-medium uppercase tracking-wide text-muted">{dayLabel(g.day)}</h2>
            <div className="divide-y divide-border rounded-2xl border border-border bg-panel">
              {g.events.map((e) => (
                <EventRow key={e.id} e={e} />
              ))}
            </div>
          </div>
        ))}
      </div>
    </section>
  );
}

const statusTone = { live: "bad", final: "muted", postponed: "warn", canceled: "warn", scheduled: "muted" } as const;

function EventRow({ e }: { e: SportsEvent }) {
  const [open, setOpen] = useState(false);
  const sub = eventSubtitle(e);
  const feeds = e.streams.length;
  return (
    <div className="px-3 py-2">
      <div className="flex items-center gap-3">
        <span className="w-16 shrink-0 text-sm tabular-nums text-muted">{startLabel(e)}</span>
        {e.home && e.away && e.source !== "provider" ? (
          <span className="flex shrink-0 gap-1">
            <Logo src={e.away.logo_url} name={e.away.abbreviation || e.away.name} />
            <Logo src={e.home.logo_url} name={e.home.abbreviation || e.home.name} />
          </span>
        ) : null}
        <div className="min-w-0 flex-1">
          <div className="truncate text-sm">
            <span className="font-medium">{eventTitle(e)}</span>
            {sub && <span className="ml-2 text-muted">{sub}</span>}
          </div>
          <div className="truncate text-xs text-muted">
            {e.league_abbreviation || e.league_name}
            {e.venue && ` · ${e.venue}`}
            {e.city && ` · ${e.city}`}
          </div>
        </div>
        {e.status !== "scheduled" && (
          <Badge tone={statusTone[e.status]} title={e.status_detail}>
            {e.status === "live" ? "Live" : e.status_detail || e.status}
          </Badge>
        )}
        {feeds > 0 && (
          <button type="button" className="text-xs text-muted hover:text-fg" onClick={() => setOpen(!open)}>
            {feeds} stream{feeds === 1 ? "" : "s"} {open ? "▴" : "▾"}
          </button>
        )}
      </div>
      {open && (
        <ul className="mt-1.5 ml-19 flex flex-col gap-0.5 text-xs text-muted">
          {e.streams.map((s) => (
            <li key={s.stream_id} className="truncate" title={s.name}>
              {s.feed && <Badge>{s.feed}</Badge>} <span className="font-mono">{s.name}</span> · {s.provider_name}{" "}
              <WatchLink target={{ kind: "stream", id: s.stream_id, title: s.feed ? `${eventTitle(e)} · ${s.feed}` : eventTitle(e) }} className="text-accent-fg hover:underline">
                Watch
              </WatchLink>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
