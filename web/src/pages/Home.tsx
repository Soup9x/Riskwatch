import { useCallback, useMemo, useState } from "react";
import { Link, useSearchParams } from "react-router";
import { useLeagues, useMySports, useSportsEvents, useUpdateMySports } from "../api/queries";
import type { SportsEvent } from "../api/types";
import { EventCard, EventRow, GameLayout, NoLeagues } from "../components/sports";
import { useDetailsPane, useOpenGame, useSpoilerFree } from "../lib/sportsHooks";
import { useWide } from "../lib/useWide";
import { Chip, Empty, ErrorText, PageHeader, Popover, Toggle } from "../components/ui";
import { GearIcon } from "../components/icons";
import {
  byPopularity,
  cropBuckets,
  dayLabel,
  groupByDay,
  groupByLeague,
  homeSections,
  hourBuckets,
  isFollowed,
  isWatchable,
  leagueCounts,
  leagueLabel,
  timeSlots,
} from "../lib/sports";
import { useMinute } from "../lib/useMinute";

const ONLY_MINE_KEY = "riskwatch.home.mine";
const VIEW_KEY = "riskwatch.home.view";
const EXPANDED_KEY = "riskwatch.home.expanded";
/** Up next covers games starting within this many hours. */
const SOON_HOURS = 1;
/** Empty runs of at least this many hours shrink to a gap marker in the timeline. */
const GAP_HOURS = 3;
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

/** Leagues whose time slots show every game rather than the first few. */
function savedExpanded(): string[] {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(EXPANDED_KEY) ?? "[]");
    return Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : [];
  } catch {
    return [];
  }
}

/**
 * Live Events is the home page: what is on now, what starts soon, the rest
 * of today and the next days, with where to watch each.
 */
export default function HomePage() {
  // The details pane lives around the page so the page's links open it.
  return (
    <GameLayout>
      <LiveEvents />
    </GameLayout>
  );
}

function LiveEvents() {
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
  const [expanded, setExpanded] = useState(savedExpanded);
  const toggleExpanded = (label: string) =>
    setExpanded((cur) => {
      const next = cur.includes(label) ? cur.filter((x) => x !== label) : [...cur, label];
      try {
        localStorage.setItem(EXPANDED_KEY, JSON.stringify(next));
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
    const s = homeSections(base, now, SOON_HOURS);
    return [...s.live, ...s.soon, ...s.today, ...s.next];
  }, [base, now]);
  const chips = useMemo(() => leagueCounts(upcoming), [upcoming]);
  // A remembered league that has nothing now doesn't hide everything else.
  const picked = view.leagues.filter((l) => chips.some((c) => c.label === l));
  const filtered = useMemo(() => (picked.length > 0 ? base.filter((e) => picked.includes(leagueLabel(e))) : base), [base, picked]);
  const s = useMemo(() => homeSections(filtered, now, SOON_HOURS), [filtered, now]);
  const buckets = useMemo(() => hourBuckets(filtered, now, 24), [filtered, now]);
  const followedFn = useCallback((e: SportsEvent) => isFollowed(e, follows), [follows]);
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

  const settings = (
    <Popover label="Page settings" icon={<GearIcon size={16} />}>
      <div className="flex flex-col gap-4">
        <div className="flex flex-col gap-1.5">
          <span className="text-[13px] font-semibold text-fg/90">Spoiler-free</span>
          <Toggle
            options={[
              { v: true, label: "On" },
              { v: false, label: "Off" },
            ]}
            value={spoilerFree}
            onChange={(v) => {
              if (v !== spoilerFree && !update.isPending && mine.data) update.mutate({ spoiler_free: v });
            }}
          />
          <span className="text-xs text-muted">Hides scores and results until you reveal one.</span>
        </div>
        {wide && (
          <div className="flex flex-col gap-1.5">
            <span className="text-[13px] font-semibold text-fg/90">Game details</span>
            <Toggle
              options={[
                { v: true, label: "Details beside" },
                { v: false, label: "In a window" },
              ]}
              value={pane}
              onChange={setPane}
            />
          </div>
        )}
      </div>
    </Popover>
  );

  const section = (key: string, title: string, list: SportsEvent[], empty?: string) => {
    if (list.length === 0) {
      if (!empty) return null;
      return (
        <div key={key}>
          <SectionTitle title={title} count={0} />
          <p className="text-sm text-muted">{empty}</p>
        </div>
      );
    }
    return view.byLeague ? (
      <List key={key} id={key} title={title} events={list} {...listProps} />
    ) : (
      <SlotList
        key={key}
        title={title}
        events={list}
        now={now}
        spoilerFree={spoilerFree}
        onOpen={open}
        followed={followedFn}
        expanded={expanded}
        onExpand={toggleExpanded}
        selected={selected}
      />
    );
  };

  return (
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
            {settings}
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
              <Stat label="Up next" value={s.soon.length} />
              <Stat label="Later today" value={s.today.length} />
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
            <Timeline buckets={buckets} now={now} live={s.live.length > 0} />
          </div>
          <Cards events={s.live} spoilerFree={spoilerFree} onOpen={open} selected={selected} followed={followedFn} />
          {section("soon", "Up next", s.soon, "Nothing starts in the next hour.")}
          {section("today", "Later today", s.today)}
          {nextDays.map((g) => section(g.day, dayLabel(g.day, now), g.events))}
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
  );
}

function SectionTitle({ title, count, live }: { title: string; count: number; live?: boolean }) {
  return (
    <h2 className="mb-3 flex items-center gap-2 font-display text-lg font-bold text-strong">
      {live && count > 0 && <span className="h-2 w-2 animate-pulse rounded-full bg-live" aria-hidden="true" />}
      {title}
      {count > 0 && <span className="text-sm font-normal text-muted">{count}</span>}
    </h2>
  );
}

/** Cards are the large tiles, used only for games on now. */
/** LIVE_CARDS is how many live games get a card before the rest fold away. */
const LIVE_CARDS = 10;
const LIVE_MORE_KEY = "riskwatch.home.liveMore";

function savedLiveMore(): boolean {
  try {
    return localStorage.getItem(LIVE_MORE_KEY) === "1";
  } catch {
    return false;
  }
}

/**
 * Cards are the large tiles, used only for games on now: the LIVE_CARDS
 * most popular (byPopularity) as cards, the rest as compact rows behind a
 * remembered "N more live games" toggle.
 */
function Cards({
  events,
  spoilerFree,
  onOpen,
  selected,
  followed,
}: {
  events: SportsEvent[];
  spoilerFree: boolean;
  onOpen: (id: number) => void;
  selected: number | null;
  followed: (e: SportsEvent) => boolean;
}) {
  const [more, setMoreState] = useState(savedLiveMore);
  const setMore = (v: boolean) => {
    setMoreState(v);
    try {
      localStorage.setItem(LIVE_MORE_KEY, v ? "1" : "0");
    } catch {
      // not remembered
    }
  };
  const ranked = useMemo(() => byPopularity(events, followed), [events, followed]);
  const top = ranked.slice(0, LIVE_CARDS);
  const rest = ranked.slice(LIVE_CARDS);
  // A selected game among the rest opens the list so it can be seen.
  const open = more || rest.some((e) => e.id === selected);
  return (
    <div id="live-now" className="scroll-mt-4">
      <SectionTitle title="Live now" count={events.length} live />
      {events.length === 0 ? (
        <p className="text-sm text-muted">Nothing is on right now.</p>
      ) : (
        <div className="flex flex-col gap-3">
          <div className="grid gap-3 @xl:grid-cols-2 @4xl:grid-cols-3 @[96rem]:grid-cols-4 @[128rem]:grid-cols-5 @[160rem]:grid-cols-6">
            {top.map((e) => (
              <div key={e.id} id={`ev-${e.id}`} className={`scroll-mt-4 ${e.id === selected ? "rounded-2xl ring-2 ring-raised-line" : ""}`}>
                <EventCard e={e} spoilerFree={spoilerFree} onOpen={onOpen} />
              </div>
            ))}
          </div>
          {rest.length > 0 && (
            <div className="overflow-hidden rounded-2xl border border-border bg-panel">
              <button
                type="button"
                onClick={() => setMore(!open)}
                aria-expanded={open}
                className="flex w-full items-center gap-2 px-3 py-2 text-left text-sm font-medium text-fg transition-colors hover:bg-panel-hover"
              >
                <span className={`inline-block w-3 text-muted transition-transform ${open ? "rotate-90" : ""}`}>›</span>
                {open ? "Hide" : "Show"} {rest.length} more live game{rest.length === 1 ? "" : "s"}
                <span className="ml-auto text-xs font-normal text-muted">Most watchable first</span>
              </button>
              {open && (
                <div className="-mb-px border-t border-border @[90rem]:columns-2 @[90rem]:gap-0 @[140rem]:columns-3 [column-rule:1px_solid_var(--color-border)]">
                  {rest.map((e) => (
                    <div
                      key={e.id}
                      id={`ev-${e.id}`}
                      className={`scroll-mt-4 break-inside-avoid border-b border-border ${e.id === selected ? "bg-panel-hover" : ""}`}
                    >
                      <EventRow e={e} spoilerFree={spoilerFree} onOpen={onOpen} />
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

/** PER_LEAGUE is how many games of one league a time slot shows before "+N more". */
const PER_LEAGUE = 4;

/** untilLabel is "in 25m" / "in 2h 53m" for a slot within the next 12 hours, else "". */
function untilLabel(start: Date, now: Date): string {
  const m = Math.round((start.getTime() - now.getTime()) / 60_000);
  if (m <= 0 || m >= 12 * 60) return "";
  if (m < 60) return `in ${m}m`;
  return `in ${Math.floor(m / 60)}h${m % 60 ? ` ${m % 60}m` : ""}`;
}

/**
 * SlotList shows a section as time slots: one header per start time
 * ("7:00 PM · in 2h 53m") over compact rows without their own time. Big
 * leagues are cut to PER_LEAGUE games per slot with a "+N more" expander.
 */
function SlotList({
  title,
  events,
  now,
  spoilerFree,
  onOpen,
  followed,
  expanded,
  onExpand,
  selected,
}: {
  title: string;
  events: SportsEvent[];
  now: Date;
  spoilerFree: boolean;
  onOpen: (id: number) => void;
  followed: (e: SportsEvent) => boolean;
  expanded: string[];
  onExpand: (label: string) => void;
  selected: number | null;
}) {
  const slots = useMemo(() => timeSlots(events, followed), [events, followed]);
  return (
    <div>
      <SectionTitle title={title} count={events.length} />
      <div className="flex flex-col gap-4">
        {slots.map((slot) => {
          const until = slot.tbd ? "" : untilLabel(slot.start, now);
          const blocks = slot.leagues.map((g) => {
            const open = expanded.includes(g.label);
            // The selected game stays visible even inside a collapsed league.
            const cut = open || g.events.length <= PER_LEAGUE ? g.events.length : PER_LEAGUE;
            const sel = g.events.findIndex((e) => e.id === selected);
            const shown = sel >= cut ? [...g.events.slice(0, cut), g.events[sel]!] : g.events.slice(0, cut);
            return { g, open, shown, more: g.events.length - PER_LEAGUE };
          });
          const rows = blocks.reduce((n, b) => n + b.shown.length + (b.more > 0 ? 1 : 0), 0);
          return (
            <div key={slot.key} id={`slot-${slot.key}`} data-slot-start={slot.tbd ? undefined : slot.start.getTime()} className="scroll-mt-4">
              <h3 className="mb-1.5 flex items-baseline gap-2 px-1 text-sm">
                <span className="font-semibold tabular-nums text-strong">
                  {slot.tbd ? "Time TBD" : slot.start.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" })}
                </span>
                {until && <span className="tabular-nums text-muted">· {until}</span>}
                <span className="text-xs text-muted/80">
                  · {slot.count} game{slot.count === 1 ? "" : "s"}
                </span>
              </h3>
              <div className="overflow-hidden rounded-2xl border border-border bg-panel">
                {/* -mb-px hides the last row's divider under the panel's own border. */}
                <div
                  className={`-mb-px ${rows > 6 ? "gap-0 @[90rem]:columns-2 @[140rem]:columns-3 [column-rule:1px_solid_var(--color-border)]" : ""}`}
                >
                {blocks.map(({ g, open, shown, more }) => (
                  <div key={g.label} className="break-inside-avoid">
                    {shown.map((e) => (
                      <div
                        key={e.id}
                        id={`ev-${e.id}`}
                        className={`scroll-mt-4 border-b border-border ${e.id === selected ? "bg-panel-hover" : ""}`}
                      >
                        <EventRow e={e} spoilerFree={spoilerFree} onOpen={onOpen} hideTime />
                      </div>
                    ))}
                    {more > 0 && (
                      <button
                        type="button"
                        onClick={() => onExpand(g.label)}
                        aria-expanded={open}
                        className="flex w-full items-center gap-2 border-b border-border px-3 py-1.5 text-left text-xs font-medium text-muted transition-colors hover:bg-panel-hover hover:text-fg"
                      >
                        <span className={`inline-block w-3 transition-transform ${open ? "-rotate-90" : "rotate-90"}`}>›</span>
                        {open ? `Show fewer ${g.label}` : `+${more} more ${g.label}`}
                      </button>
                    )}
                  </div>
                ))}
                </div>
              </div>
            </div>
          );
        })}
      </div>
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
          className={`scroll-mt-4 break-inside-avoid border-b border-border last:border-b-0 ${e.id === selected ? "bg-panel-hover" : ""}`}
        >
          <EventRow e={e} spoilerFree={spoilerFree} onOpen={onOpen} />
        </div>
      ))}
    </div>
  );
  return (
    <div>
      <SectionTitle title={title} count={events.length} />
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
                  {g.followed && <span className="text-xs text-fg/80">★ your teams</span>}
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
      {live && value > 0 && <span className="h-2 w-2 animate-pulse self-center rounded-full bg-live" aria-hidden="true" />}
      <span className="font-display text-2xl font-bold tabular-nums text-strong">{value}</span>
      <span className="text-xs uppercase tracking-wide text-muted">{label}</span>
    </div>
  );
}

/**
 * Timeline: games starting per hour over the next 24 hours, cropped to the
 * busy hours. A bar scrolls to that hour's first time slot (or to Live now
 * for games already on).
 */
function Timeline({ buckets: all, now, live }: { buckets: { start: Date; count: number; firstId: number | null }[]; now: Date; live: boolean }) {
  const buckets = cropBuckets(all);
  if (buckets.length === 0) return null;
  const max = Math.max(1, ...buckets.map((b) => b.count));
  const jump = (b: (typeof buckets)[number]) => {
    const from = b.start.getTime();
    const slot = [...document.querySelectorAll<HTMLElement>("[data-slot-start]")].find((el) => {
      const t = Number(el.dataset.slotStart);
      return t >= from && t < from + HOUR;
    });
    const isNow = from <= now.getTime() && now.getTime() < from + HOUR;
    const target = slot ?? (isNow && live ? document.getElementById("live-now") : null) ?? (b.firstId !== null ? document.getElementById(`ev-${b.firstId}`) : null);
    target?.scrollIntoView({ behavior: "smooth", block: "start" });
  };
  // Long empty stretches (overnight) shrink to one narrow gap marker.
  type Item = { kind: "bar"; b: (typeof buckets)[number]; i: number } | { kind: "gap"; from: Date; to: Date };
  const items: Item[] = [];
  for (let i = 0; i < buckets.length; ) {
    let j = i;
    while (j < buckets.length && buckets[j]!.count === 0) j++;
    if (j - i >= GAP_HOURS) {
      items.push({ kind: "gap", from: buckets[i]!.start, to: new Date(buckets[j - 1]!.start.getTime() + HOUR) });
      i = j;
    } else {
      items.push({ kind: "bar", b: buckets[i]!, i });
      i++;
    }
  }
  const bars = items.filter((x) => x.kind === "bar").length;
  const every = Math.max(1, Math.ceil(bars / 8));
  let n = 0;
  const hourLabel = (d: Date) => d.toLocaleTimeString(undefined, { hour: "numeric" });
  return (
    <div className="flex h-14 items-end gap-0.5" aria-label="Games starting per hour">
      {items.map((it) => {
        if (it.kind === "gap") {
          return (
            <div
              key={`gap-${it.from.getTime()}`}
              title={`No games ${hourLabel(it.from)} – ${hourLabel(it.to)}`}
              className="flex h-full w-8 shrink-0 flex-col items-center justify-end gap-1"
            >
              <span className="mb-1 text-xs leading-none tracking-widest text-muted/60">⋯</span>
              <span className="text-[10px] text-transparent">.</span>
            </div>
          );
        }
        const { b } = it;
        const label = hourLabel(b.start);
        const isNow = b.start.getTime() <= now.getTime() && now.getTime() < b.start.getTime() + HOUR;
        const showLabel = n++ % every === 0;
        return (
          <button
            key={b.start.getTime()}
            type="button"
            disabled={b.count === 0}
            onClick={() => jump(b)}
            title={`${label}: ${b.count} game${b.count === 1 ? "" : "s"}`}
            className="group flex h-full min-w-0 flex-1 flex-col items-center justify-end gap-1 disabled:cursor-default"
          >
            <span
              className={`w-full rounded-t transition-colors ${
                b.count === 0 ? "bg-border/40" : isNow && live ? "bg-live/70 group-hover:bg-live" : "bg-muted/30 group-hover:bg-muted/70"
              }`}
              style={{ height: `${b.count > 0 ? Math.max(12, (b.count / max) * 100) : 4}%` }}
            />
            <span className={`whitespace-nowrap text-[10px] tabular-nums text-muted ${showLabel ? "" : "invisible"}`}>{label}</span>
          </button>
        );
      })}
    </div>
  );
}
