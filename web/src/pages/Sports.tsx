import { useMemo, useState } from "react";
import { Link } from "react-router";
import { useLeagues, useMySports, useSportsEvents } from "../api/queries";
import { EventRow } from "../components/sports";
import { useOpenEvent, useSpoilerFree } from "../lib/sportsHooks";
import { Empty, ErrorText, Input, PageHeader, Select, Toggle } from "../components/ui";
import { dayLabel, groupByDay } from "../lib/sports";
import { useDebounced } from "../lib/useDebounced";
import { useUser } from "../lib/user";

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
  const [onlyMine, setOnlyMine] = useState(false);
  const mine = useMySports();
  const hasFollows = !!mine.data && mine.data.teams.length + mine.data.leagues.length > 0;
  const spoilerFree = useSpoilerFree();
  const open = useOpenEvent();
  const query = useDebounced(q.trim());
  // Fixed per range change so the query key (and cache) stays stable.
  const win = useMemo(() => {
    const now = new Date();
    now.setSeconds(0, 0);
    return rangeWindow(range, now);
  }, [range]);
  const events = useSportsEvents({
    ...win,
    league_id: leagueId || undefined,
    q: query || undefined,
    followed: (onlyMine && hasFollows) || undefined,
    limit: 1000,
  });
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
        {hasFollows && (
          <Toggle
            options={[
              { v: false, label: "All" },
              { v: true, label: "My teams" },
            ]}
            value={onlyMine}
            onChange={setOnlyMine}
          />
        )}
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
            <div className="divide-y divide-border overflow-hidden rounded-2xl border border-border bg-panel">
              {g.events.map((e) => (
                <EventRow key={e.id} e={e} spoilerFree={spoilerFree} onOpen={open} />
              ))}
            </div>
          </div>
        ))}
      </div>
    </section>
  );
}
