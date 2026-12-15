import { useMemo, useState } from "react";
import { Link } from "react-router";
import { useLeagues, useMySports, useSportsEvents, useUpdateMySports } from "../api/queries";
import type { SportsEvent } from "../api/types";
import { EventCard, EventRow, NoLeagues } from "../components/sports";
import { useOpenEvent, useSpoilerFree } from "../lib/sportsHooks";
import { Empty, ErrorText, PageHeader, Toggle } from "../components/ui";
import { dayLabel, groupByDay, homeSections, isFollowed } from "../lib/sports";
import { useMinute } from "../lib/useMinute";

const ONLY_MINE_KEY = "riskwatch.home.mine";
const HOUR = 3_600_000;

function savedMine(): boolean {
  try {
    return localStorage.getItem(ONLY_MINE_KEY) === "1";
  } catch {
    return false;
  }
}


/**
 * Live Events is the home page: what is on now, what starts soon, the rest
 * of today and the next days, with where to watch each.
 */
export default function HomePage() {
  const leagues = useLeagues();
  const mine = useMySports();
  const spoilerFree = useSpoilerFree();
  const update = useUpdateMySports();
  const open = useOpenEvent();
  const [onlyMine, setOnlyMine] = useState(savedMine);
  const now = useMinute();
  // The window moves by the hour so the query key (and cache) stays stable.
  const hour = Math.floor(now.getTime() / HOUR) * HOUR;
  const win = useMemo(() => ({ from: new Date(hour - 12 * HOUR).toISOString(), to: new Date(hour + 48 * HOUR).toISOString() }), [hour]);
  const events = useSportsEvents({ ...win, watch: true, limit: 1000 });

  const follows = mine.data;
  const hasFollows = !!follows && follows.teams.length + follows.leagues.length > 0;
  const filtered = useMemo(() => {
    const all = events.data?.items ?? [];
    return onlyMine && hasFollows ? all.filter((e) => isFollowed(e, follows)) : all;
  }, [events.data, onlyMine, hasFollows, follows]);
  const s = useMemo(() => homeSections(filtered, now), [filtered, now]);
  const nextDays = useMemo(() => groupByDay(s.next), [s.next]);

  const setMine = (v: boolean) => {
    setOnlyMine(v);
    try {
      localStorage.setItem(ONLY_MINE_KEY, v ? "1" : "0");
    } catch {
      // not remembered
    }
  };

  return (
    <section className="flex flex-col gap-8">
      <PageHeader
        title="Live Events"
        subtitle="What's on now and next, and where to watch it. Times are in your time zone."
        actions={
          <>
            {hasFollows && (
              <Toggle
                options={[
                  { v: false, label: "All sports" },
                  { v: true, label: "My teams" },
                ]}
                value={onlyMine && hasFollows}
                onChange={setMine}
              />
            )}
            <button
              type="button"
              onClick={() => update.mutate({ spoiler_free: !spoilerFree })}
              disabled={update.isPending || !mine.data}
              aria-pressed={spoilerFree}
              title="Spoiler-free mode hides scores and results"
              className={`rounded-full border px-3 py-1 text-sm font-medium transition-colors ${
                spoilerFree ? "border-accent-line bg-accent-soft text-accent-fg" : "border-border text-muted hover:text-fg"
              }`}
            >
              Spoiler-free {spoilerFree ? "on" : "off"}
            </button>
          </>
        }
      />
      <ErrorText error={events.error ?? leagues.error} />
      {leagues.data?.length === 0 && <NoLeagues />}
      {mine.data && !hasFollows && leagues.data && leagues.data.length > 0 && (
        <p className="rounded-xl border border-border bg-panel px-4 py-3 text-sm text-muted">
          Follow your teams to see them first and get a calendar of their games.{" "}
          <Link to="/teams" className="font-medium text-accent-fg hover:underline">
            Choose my teams
          </Link>
        </p>
      )}

      {events.data && leagues.data?.length !== 0 && (
        <>
          <Cards title="Live now" events={s.live} spoilerFree={spoilerFree} onOpen={open} live empty="Nothing is on right now." />
          <Cards title="Starting soon" events={s.soon} spoilerFree={spoilerFree} onOpen={open} empty="Nothing starts in the next 3 hours." />
          {s.today.length > 0 && <List title="Later today" events={s.today} spoilerFree={spoilerFree} onOpen={open} />}
          {nextDays.map((g) => (
            <List key={g.day} title={dayLabel(g.day, now)} events={g.events} spoilerFree={spoilerFree} onOpen={open} />
          ))}
          {s.live.length + s.soon.length + s.today.length + s.next.length === 0 && (
            <Empty>
              Nothing scheduled in the next two days{onlyMine && hasFollows ? " for your teams" : ""}.{" "}
              <Link to="/calendar" className="underline">
                Open the calendar
              </Link>
            </Empty>
          )}
        </>
      )}
    </section>
  );
}

function Cards({
  title,
  events,
  spoilerFree,
  onOpen,
  live,
  empty,
}: {
  title: string;
  events: SportsEvent[];
  spoilerFree: boolean;
  onOpen: (id: number) => void;
  live?: boolean;
  empty: string;
}) {
  return (
    <div>
      <h2 className="mb-3 flex items-center gap-2 font-display text-lg font-bold text-strong">
        {live && events.length > 0 && <span className="h-2 w-2 animate-pulse rounded-full bg-live" />}
        {title}
        {events.length > 0 && <span className="text-sm font-normal text-muted">{events.length}</span>}
      </h2>
      {events.length === 0 ? (
        <p className="text-sm text-muted">{empty}</p>
      ) : (
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4 min-[2200px]:grid-cols-5">
          {events.map((e) => (
            <EventCard key={e.id} e={e} spoilerFree={spoilerFree} onOpen={onOpen} />
          ))}
        </div>
      )}
    </div>
  );
}

function List({ title, events, spoilerFree, onOpen }: { title: string; events: SportsEvent[]; spoilerFree: boolean; onOpen: (id: number) => void }) {
  return (
    <div>
      <h2 className="mb-2 text-xs font-semibold uppercase tracking-wide text-muted">{title}</h2>
      <div className="divide-y divide-border overflow-hidden rounded-2xl border border-border bg-panel">
        {events.map((e) => (
          <EventRow key={e.id} e={e} spoilerFree={spoilerFree} onOpen={onOpen} />
        ))}
      </div>
    </div>
  );
}
