import { useMemo, useState } from "react";
import { Link, useSearchParams } from "react-router";
import { useLeagues, useMySports, useSportsEvents, useUpdateMySports } from "../api/queries";
import type { SportsEvent } from "../api/types";
import { EventCard, EventRow, GameLayout, NoLeagues } from "../components/sports";
import { useDetailsPane, useOpenGame, useSpoilerFree } from "../lib/sportsHooks";
import { useWide } from "../lib/useWide";
import { Chip, Empty, ErrorText, PageHeader, Toggle } from "../components/ui";
import { dayLabel, groupByDay, groupByLeague, homeSections, hourBuckets, isFollowed, isWatchable, leagueCounts, leagueLabel } from "../lib/sports";
import { useMinute } from "../lib/useMinute";

const ONLY_MINE_KEY = "riskwatch.home.mine";
const VIEW_KEY = "riskwatch.home.view";
const HOUR = 3_600_000;

function savedMine(): boolean {
  try {
    return localStorage.getItem(ONLY_MINE_KEY) === "1";
  } catch {
    return false;
  }
}

/** The page's filters, remembered between visits. */
type View = { leagues: string[]; watchable: boolean; byLeague: boolean; collapsed: string[] };

function savedView(): View {
  const def: View = { leagues: [], watchable: false, byLeague: false, collapsed: [] };
  try {
    return { ...def, ...(JSON.parse(localStorage.getItem(VIEW_KEY) ?? "{}") as Partial<View>) };
  } catch {
    return def;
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
  const open = useOpenGame();
  const wide = useWide();
  const [pane, setPane] = useDetailsPane();
  const [params] = useSearchParams();
  const selected = Number(params.get("game")) || null;
  const [onlyMine, setOnlyMine] = useState(savedMine);
  const [view, setViewState] = useState(savedView);
  const setView = (patch: Partial<View>) =>
    setViewState((v) => {
      const next = { ...v, ...patch };
      try {
        localStorage.setItem(VIEW_KEY, JSON.stringify(next));
      } catch {
        // not remembered
      }
      return next;
    });
  const now = useMinute();
  // The window moves by the hour so the query key (and cache) stays stable.
  const hour = Math.floor(now.getTime() / HOUR) * HOUR;
  const win = useMemo(() => ({ from: new Date(hour - 12 * HOUR).toISOString(), to: new Date(hour + 48 * HOUR).toISOString() }), [hour]);
  const events = useSportsEvents({ ...win, watch: true, limit: 1000 });

  const follows = mine.data;
  const hasFollows = !!follows && follows.teams.length + follows.leagues.length > 0;
  // Mine and watchable first: the league chips count what is left after them.
  const base = useMemo(() => {
    let all = events.data?.items ?? [];
    if (onlyMine && hasFollows) all = all.filter((e) => isFollowed(e, follows));
    if (view.watchable) all = all.filter(isWatchable);
    return all;
  }, [events.data, onlyMine, hasFollows, follows, view.watchable]);
  const upcoming = useMemo(() => {
    const s = homeSections(base, now);
    return [...s.live, ...s.soon, ...s.today, ...s.next];
  }, [base, now]);
  const chips = useMemo(() => leagueCounts(upcoming), [upcoming]);
  // A remembered league that has nothing now doesn't hide everything else.
  const picked = view.leagues.filter((l) => chips.some((c) => c.label === l));
  const filtered = useMemo(() => (picked.length > 0 ? base.filter((e) => picked.includes(leagueLabel(e))) : base), [base, picked]);
  const s = useMemo(() => homeSections(filtered, now), [filtered, now]);
  const withinHour = s.soon.filter((e) => new Date(e.start_at).getTime() - now.getTime() <= HOUR).length;
  const buckets = useMemo(() => hourBuckets(filtered, now, 24), [filtered, now]);
  const followedFn = (e: SportsEvent) => isFollowed(e, follows);
  const toggleLeague = (l: string) => setView({ leagues: picked.includes(l) ? picked.filter((x) => x !== l) : [...picked, l] });
  const toggleCollapsed = (key: string) =>
    setView({ collapsed: view.collapsed.includes(key) ? view.collapsed.filter((x) => x !== key) : [...view.collapsed, key] });
  const listProps = {
    spoilerFree,
    onOpen: open,
    byLeague: view.byLeague,
    followed: followedFn,
    collapsed: view.collapsed,
    onToggle: toggleCollapsed,
    selected,
  };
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
    <GameLayout>
      <section className="@container flex flex-col gap-8">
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
              {wide && (
                <Toggle
                  options={[
                    { v: true, label: "Details beside" },
                    { v: false, label: "In a window" },
                  ]}
                  value={pane}
                  onChange={setPane}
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
            <div className="flex flex-col gap-4 rounded-2xl border border-border bg-panel p-4">
              <div className="flex flex-wrap items-center gap-x-6 gap-y-2">
                <Stat label="Live now" value={s.live.length} live />
                <Stat label="Within the hour" value={withinHour} />
                <Stat label="Later today" value={s.soon.length - withinHour + s.today.length} />
                <Stat label="Next days" value={s.next.length} />
                <div className="ml-auto flex flex-wrap items-center gap-2">
                  <Chip on={view.watchable} onClick={() => setView({ watchable: !view.watchable })} title="Hide games no channel or feed carries">
                    Watchable only
                  </Chip>
                  <Toggle
                    options={[
                      { v: false, label: "By time" },
                      { v: true, label: "By league" },
                    ]}
                    value={view.byLeague}
                    onChange={(v) => setView({ byLeague: v })}
                  />
                </div>
              </div>
              {chips.length > 1 && (
                <div className="flex flex-wrap gap-1.5">
                  <Chip on={picked.length === 0} onClick={() => setView({ leagues: [] })}>
                    All <span className="text-muted">{upcoming.length}</span>
                  </Chip>
                  {chips.map((c) => (
                    <Chip key={c.label} on={picked.includes(c.label)} onClick={() => toggleLeague(c.label)}>
                      {c.label} <span className="text-muted">{c.count}</span>
                    </Chip>
                  ))}
                </div>
              )}
              <Timeline buckets={buckets} />
            </div>
            <Cards title="Live now" events={s.live} spoilerFree={spoilerFree} onOpen={open} selected={selected} live empty="Nothing is on right now." />
            <Cards title="Starting soon" events={s.soon} spoilerFree={spoilerFree} onOpen={open} selected={selected} empty="Nothing starts in the next 3 hours." />
            {s.today.length > 0 && <List id="today" title="Later today" events={s.today} {...listProps} />}
            {nextDays.map((g) => (
              <List key={g.day} id={g.day} title={dayLabel(g.day, now)} events={g.events} {...listProps} />
            ))}
            {s.live.length + s.soon.length + s.today.length + s.next.length === 0 && (
              <Empty>
                Nothing scheduled in the next two days{onlyMine && hasFollows ? " for your teams" : ""}
                {view.watchable || picked.length > 0 ? " with these filters" : ""}.{" "}
                <Link to="/calendar" className="underline">
                  Open the calendar
                </Link>
              </Empty>
            )}
          </>
        )}
      </section>
    </GameLayout>
  );
}

function Cards({
  title,
  events,
  spoilerFree,
  onOpen,
  selected,
  live,
  empty,
}: {
  title: string;
  events: SportsEvent[];
  spoilerFree: boolean;
  onOpen: (id: number) => void;
  selected: number | null;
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
        <div className="grid gap-3 @xl:grid-cols-2 @4xl:grid-cols-3 @[96rem]:grid-cols-4 @[128rem]:grid-cols-5 @[160rem]:grid-cols-6">
          {events.map((e) => (
            <div key={e.id} id={`ev-${e.id}`} className={`scroll-mt-4 ${e.id === selected ? "rounded-2xl ring-2 ring-accent-line" : ""}`}>
              <EventCard e={e} spoilerFree={spoilerFree} onOpen={onOpen} />
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

function List({
  id,
  title,
  events,
  spoilerFree,
  onOpen,
  byLeague,
  followed,
  collapsed,
  onToggle,
  selected,
}: {
  id: string;
  title: string;
  events: SportsEvent[];
  spoilerFree: boolean;
  onOpen: (id: number) => void;
  byLeague: boolean;
  followed: (e: SportsEvent) => boolean;
  collapsed: string[];
  onToggle: (key: string) => void;
  selected: number | null;
}) {
  // Rows flow into columns when the page is wide (an ultrawide monitor),
  // filling down each column first so time order still reads top to bottom.
  const rows = (list: SportsEvent[], columns: boolean) => (
    <div
      className={`overflow-hidden rounded-2xl border border-border bg-panel ${
        columns && list.length > 6 ? "gap-0 @[90rem]:columns-2 @[140rem]:columns-3 [column-rule:1px_solid_var(--color-border)]" : ""
      }`}
    >
      {list.map((e) => (
        <div
          key={e.id}
          id={`ev-${e.id}`}
          className={`scroll-mt-4 break-inside-avoid border-b border-border last:border-b-0 ${e.id === selected ? "bg-accent-soft" : ""}`}
        >
          <EventRow e={e} spoilerFree={spoilerFree} onOpen={onOpen} />
        </div>
      ))}
    </div>
  );
  return (
    <div>
      <h2 className="mb-2 text-xs font-semibold uppercase tracking-wide text-muted">
        {title} <span className="font-normal normal-case">· {events.length}</span>
      </h2>
      {!byLeague ? (
        rows(events, true)
      ) : (
        <div className="grid items-start gap-x-4 gap-y-2 @[90rem]:grid-cols-2 @[140rem]:grid-cols-3">
          {groupByLeague(events, followed).map((g) => {
            // Collapsed leagues are remembered by name, for every day.
            const shut = collapsed.includes(g.label);
            return (
              <div key={`${id}-${g.label}`}>
                <button
                  type="button"
                  onClick={() => onToggle(g.label)}
                  aria-expanded={!shut}
                  className="mb-1 flex w-full items-center gap-2 rounded-lg px-1 py-1 text-left text-sm font-medium text-strong hover:bg-panel-hover"
                >
                  <span className={`inline-block w-3 text-muted transition-transform ${shut ? "" : "rotate-90"}`}>›</span>
                  {g.label}
                  <span className="text-xs font-normal text-muted">{g.events.length}</span>
                  {g.followed && <span className="text-xs text-accent-fg">★ your teams</span>}
                </button>
                {!shut && rows(g.events, false)}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}

function Stat({ label, value, live }: { label: string; value: number; live?: boolean }) {
  return (
    <div className="flex items-baseline gap-2">
      <span className={`font-display text-2xl font-bold tabular-nums ${live && value > 0 ? "text-live" : "text-strong"}`}>{value}</span>
      <span className="text-xs uppercase tracking-wide text-muted">{label}</span>
    </div>
  );
}

/** Timeline: games starting in each of the next 24 hours; a bar jumps to that hour's first game. */
function Timeline({ buckets }: { buckets: { start: Date; count: number; firstId: number | null }[] }) {
  const max = Math.max(1, ...buckets.map((b) => b.count));
  if (buckets.every((b) => b.count === 0)) return null;
  return (
    <div className="flex h-16 items-end gap-0.5" aria-label="Games starting per hour, next 24 hours">
      {buckets.map((b, i) => {
        const label = b.start.toLocaleTimeString(undefined, { hour: "numeric" });
        return (
          <button
            key={b.start.getTime()}
            type="button"
            disabled={b.firstId === null}
            onClick={() => b.firstId !== null && document.getElementById(`ev-${b.firstId}`)?.scrollIntoView({ behavior: "smooth", block: "start" })}
            title={`${label}: ${b.count} game${b.count === 1 ? "" : "s"}`}
            className="group flex h-full min-w-0 flex-1 flex-col items-center justify-end gap-1 disabled:cursor-default"
          >
            <span
              className={`w-full rounded-t ${b.count > 0 ? (i === 0 ? "bg-live/70" : "bg-accent/70 group-hover:bg-accent") : "bg-border/40"}`}
              style={{ height: `${b.count > 0 ? Math.max(12, (b.count / max) * 100) : 4}%` }}
            />
            <span className={`text-[10px] tabular-nums text-muted ${i % 3 === 0 ? "" : "invisible"}`}>{label}</span>
          </button>
        );
      })}
    </div>
  );
}
