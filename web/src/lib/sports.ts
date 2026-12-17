import type { SportsEvent } from "../api/types";

/** dayKey is the calendar day of an instant in a time zone, as YYYY-MM-DD. */
export function dayKey(iso: string, timeZone?: string): string {
  const parts = new Intl.DateTimeFormat("en-CA", { timeZone, year: "numeric", month: "2-digit", day: "2-digit" }).formatToParts(
    new Date(iso),
  );
  const get = (t: string) => parts.find((p) => p.type === t)?.value ?? "";
  return `${get("year")}-${get("month")}-${get("day")}`;
}

export type DayGroup = { day: string; events: SportsEvent[] };

/** groupByDay splits events (already sorted by start) into calendar days in the user's zone. */
export function groupByDay(events: SportsEvent[], timeZone?: string): DayGroup[] {
  const out: DayGroup[] = [];
  for (const e of events) {
    const day = dayKey(e.start_at, timeZone);
    const last = out[out.length - 1];
    if (last && last.day === day) last.events.push(e);
    else out.push({ day, events: [e] });
  }
  return out;
}

/** dayLabel names a YYYY-MM-DD day relative to today: "Today", "Tomorrow", or a date. */
export function dayLabel(day: string, now: Date = new Date(), timeZone?: string): string {
  const today = dayKey(now.toISOString(), timeZone);
  const tomorrow = dayKey(new Date(now.getTime() + 86_400_000).toISOString(), timeZone);
  const yesterday = dayKey(new Date(now.getTime() - 86_400_000).toISOString(), timeZone);
  if (day === today) return "Today";
  if (day === tomorrow) return "Tomorrow";
  if (day === yesterday) return "Yesterday";
  const [y = 1970, m = 1, d = 1] = day.split("-").map(Number);
  return new Date(Date.UTC(y, m - 1, d, 12)).toLocaleDateString(undefined, {
    weekday: "long",
    month: "short",
    day: "numeric",
    timeZone: "UTC",
  });
}

/**
 * eventTitle is the meeting for motorsport sessions, "Away at Home" for games
 * from a schedule source, and the event name otherwise (provider stream names
 * keep their own wording, e.g. "Hawks vs Owls").
 */
export function eventTitle(e: SportsEvent): string {
  if (e.meeting && e.session_label) return e.meeting;
  if (e.home && e.away && e.source !== "provider") return `${e.away.name} at ${e.home.name}`;
  return e.name;
}

/** eventSubtitle is the session for motorsport, else empty. */
export function eventSubtitle(e: SportsEvent): string {
  if (e.meeting && e.session_label) return e.session_label;
  return "";
}

/** startLabel shows the start time in the user's zone, or "TBD" when only the day is known. */
export function startLabel(e: SportsEvent, timeZone?: string): string {
  if (e.time_tbd) return "TBD";
  return new Date(e.start_at).toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit", timeZone });
}

const HOUR = 3_600_000;

/** staleLive: hours past the estimated end after which a "live" status is not trusted (missed update). */
const STALE_LIVE = 3 * HOUR;

/** isLive: the source says it is on, or it has started and should not be over yet. */
export function isLive(e: SportsEvent, now: Date = new Date()): boolean {
  if (e.status === "live") return now.getTime() < new Date(e.estimated_end).getTime() + STALE_LIVE;
  if (e.status !== "scheduled" || e.time_tbd) return false;
  const t = now.getTime();
  return new Date(e.start_at).getTime() <= t && t < new Date(e.estimated_end).getTime();
}

/** isOver: finished, called off, or past its (estimated) end. */
export function isOver(e: SportsEvent, now: Date = new Date()): boolean {
  if (e.status === "final" || e.status === "canceled" || e.status === "postponed") return true;
  if (e.status === "live") return now.getTime() >= new Date(e.estimated_end).getTime() + STALE_LIVE;
  return now.getTime() >= new Date(e.estimated_end).getTime();
}

export type HomeSections = { live: SportsEvent[]; soon: SportsEvent[]; today: SportsEvent[]; next: SportsEvent[] };

/**
 * homeSections sorts events for the Live Events page: on now, starting in the
 * next soonHours, later today (user's day), and later. Finished and called-off
 * events are left out.
 */
export function homeSections(events: SportsEvent[], now: Date = new Date(), soonHours = 3, timeZone?: string): HomeSections {
  const out: HomeSections = { live: [], soon: [], today: [], next: [] };
  const today = dayKey(now.toISOString(), timeZone);
  const t = now.getTime();
  for (const e of events) {
    if (e.removed) continue;
    if (isLive(e, now)) out.live.push(e);
    else if (isOver(e, now)) continue;
    else if (!e.time_tbd && new Date(e.start_at).getTime() - t <= soonHours * HOUR) out.soon.push(e);
    else if (dayKey(e.start_at, timeZone) === today) out.today.push(e);
    else out.next.push(e);
  }
  return out;
}

/** Follows is the part of the user's sports settings used to filter events. */
export type FollowSet = { teams: { id: number }[]; leagues: { id: number }[] };

/** isFollowed: the event is in a followed league or a followed team plays. */
export function isFollowed(e: SportsEvent, f: FollowSet | undefined): boolean {
  if (!f) return false;
  if (f.leagues.some((l) => l.id === e.league_id)) return true;
  return f.teams.some((t) => t.id === e.home?.id || t.id === e.away?.id);
}

/**
 * scoreLine is "Hawks 99 · Owls 101" once a game has scores, or "" when
 * there are none or spoiler-free mode hides them.
 */
export function scoreLine(e: SportsEvent, hide: boolean): string {
  if (hide || !e.home_score || !e.away_score || !e.home || !e.away) return "";
  const n = (t: { short_name: string; name: string }) => t.short_name || t.name;
  return `${n(e.away)} ${e.away_score} · ${n(e.home)} ${e.home_score}`;
}

/**
 * statusText is the badge text for an event that isn't simply scheduled.
 * Spoiler-free mode never shows the detail of a live or finished game
 * ("Final/OT", "4th 2:31" say too much), only that it is on or over.
 */
export function statusText(e: SportsEvent, spoilerFree: boolean, now: Date = new Date()): string {
  switch (e.status) {
    case "live":
      return spoilerFree || !e.status_detail ? "Live" : e.status_detail;
    case "final":
      return spoilerFree || !e.status_detail ? "Ended" : e.status_detail;
    case "postponed":
      return "Postponed";
    case "canceled":
      return "Canceled";
  }
  if (isLive(e, now)) return "Live";
  if (isOver(e, now)) return "Ended";
  return "";
}

/** mainFeeds are an event's provider streams that show the event itself. */
export function mainFeeds(e: SportsEvent) {
  return e.streams.filter((s) => !s.alternate);
}
/** alternateFeeds are driver cams, trackers and other views of the event. */
export function alternateFeeds(e: SportsEvent) {
  return e.streams.filter((s) => s.alternate);
}

/** countdown is "in 25m", "in 2h 5m" or "" when it has started. */
export function countdown(e: SportsEvent, now: Date = new Date()): string {
  const ms = new Date(e.start_at).getTime() - now.getTime();
  if (ms <= 0 || e.time_tbd) return "";
  const m = Math.round(ms / 60_000);
  if (m < 60) return `in ${Math.max(m, 1)}m`;
  const h = Math.floor(m / 60);
  return `in ${h}h${m % 60 ? ` ${m % 60}m` : ""}`;
}

/** monthGrid returns the weeks (7 YYYY-MM-DD days each) covering a month, weeks starting on weekStart (0 = Sunday). */
export function monthGrid(year: number, month: number, weekStart = 0): string[][] {
  const first = new Date(Date.UTC(year, month, 1, 12));
  const offset = (first.getUTCDay() - weekStart + 7) % 7;
  const days = new Date(Date.UTC(year, month + 1, 0, 12)).getUTCDate();
  const cells = Math.ceil((offset + days) / 7) * 7;
  const weeks: string[][] = [];
  for (let i = 0; i < cells; i++) {
    if (i % 7 === 0) weeks.push([]);
    const d = new Date(first.getTime() + (i - offset) * 86_400_000);
    weeks[weeks.length - 1]!.push(d.toISOString().slice(0, 10));
  }
  return weeks;
}

/** localDayStart is midnight of a YYYY-MM-DD day in the browser's zone. */
export function localDayStart(day: string): Date {
  const [y = 1970, m = 1, d = 1] = day.split("-").map(Number);
  return new Date(y, m - 1, d);
}

/** weekStartDay guesses the locale's first day of the week (0 = Sunday, 1 = Monday). */
export function weekStartDay(locale?: string): number {
  try {
    const loc = new Intl.Locale(locale ?? navigator.language) as Intl.Locale & {
      getWeekInfo?: () => { firstDay: number };
      weekInfo?: { firstDay: number };
    };
    const info = loc.getWeekInfo?.() ?? loc.weekInfo;
    if (info) return info.firstDay % 7;
  } catch {
    // fall through
  }
  return 0;
}

/** leagueLabel is the short name a chip or section shows for an event's league. */
export function leagueLabel(e: SportsEvent): string {
  return e.league_abbreviation || e.league_name || "Other";
}

/** isWatchable: some channel or feed carries the event. */
export function isWatchable(e: SportsEvent): boolean {
  return e.channels.length > 0 || e.streams.length > 0;
}

/**
 * isWaiting: the game has automatic event channels and every one of them
 * shows the provider's "waiting for the live signal" screen right now.
 */
export function isWaiting(e: SportsEvent): boolean {
  const ev = e.channels.filter((c) => c.kind === "event");
  return ev.length > 0 && ev.every((c) => c.waiting);
}

/** leagueCounts lists leagues by how many events they have, most first (ties by name). */
export function leagueCounts(events: SportsEvent[]): { label: string; count: number }[] {
  const m = new Map<string, number>();
  for (const e of events) m.set(leagueLabel(e), (m.get(leagueLabel(e)) ?? 0) + 1);
  return [...m.entries()].map(([label, count]) => ({ label, count })).sort((a, b) => b.count - a.count || a.label.localeCompare(b.label));
}

/**
 * groupByLeague splits a time-ordered list into one group per league, keeping
 * each group in time order. Leagues with a followed game come first, then
 * the rest by their first game.
 */
export function groupByLeague(events: SportsEvent[], followed: (e: SportsEvent) => boolean = () => false): { label: string; events: SportsEvent[]; followed: boolean }[] {
  const out: { label: string; events: SportsEvent[]; followed: boolean }[] = [];
  const by = new Map<string, (typeof out)[number]>();
  for (const e of events) {
    const label = leagueLabel(e);
    let g = by.get(label);
    if (!g) {
      g = { label, events: [], followed: false };
      by.set(label, g);
      out.push(g);
    }
    g.events.push(e);
    if (followed(e)) g.followed = true;
  }
  return out.filter((g) => g.followed).concat(out.filter((g) => !g.followed));
}

/**
 * hourBuckets counts events starting in each of the next `hours` clock hours
 * (the current hour first), for the timeline strip. Live games count in the
 * current hour; TBD times are left out.
 */
export function hourBuckets(events: SportsEvent[], now: Date, hours = 24): { start: Date; count: number; firstId: number | null }[] {
  const h0 = new Date(now);
  h0.setMinutes(0, 0, 0);
  const out = Array.from({ length: hours }, (_, i) => ({ start: new Date(h0.getTime() + i * HOUR), count: 0, firstId: null as number | null }));
  for (const e of events) {
    if (e.time_tbd || e.removed) continue;
    const i = Math.max(0, Math.floor((new Date(e.start_at).getTime() - h0.getTime()) / HOUR));
    if (i >= hours || isOver(e, now)) continue;
    const b = out[i]!;
    b.count++;
    if (b.firstId === null) b.firstId = e.id;
  }
  return out;
}

/** What a player tile can play: a channel or one provider feed. */
export type WatchTarget = {
  kind: "channel" | "stream";
  id: number;
  title?: string;
};

/** eventFor finds the event a channel or feed carries, a live one first. */
export function eventFor(
  events: SportsEvent[],
  t: { kind: "channel" | "stream"; id: number } | null,
  now: Date = new Date(),
): SportsEvent | undefined {
  if (!t) return undefined;
  const carries = (e: SportsEvent) =>
    t.kind === "channel" ? e.channels.some((c) => c.channel_id === t.id) : e.streams.some((s) => s.stream_id === t.id);
  const all = events.filter(carries);
  return all.find((e) => isLive(e, now)) ?? all[0];
}

/** FeedOption is one way to watch an event, for the player's feed menu. */
export type FeedOption = {
  target: WatchTarget;
  label: string;
  detail: string;
  alternate: boolean;
};

/** feedOptions lists an event's channels (its own event channels first,
 * then channels whose guide shows it) and then each provider feed (home,
 * away, national, alternate views), so the player can swap between them. */
export function feedOptions(e: SportsEvent): FeedOption[] {
  const title = eventTitle(e);
  const rank = (c: SportsEvent["channels"][number]) => (c.kind === "event" ? (c.feed ? 1 : 0) : 2);
  const channels = [...e.channels].sort((a, b) => rank(a) - rank(b));
  const out: FeedOption[] = channels.map((c) => ({
    target: {
      kind: "channel",
      id: c.channel_id,
      title: c.kind === "event" ? c.name : `${c.name} · ${title}`,
    },
    label: c.kind === "event" ? c.feed || "Main" : c.name,
    detail: c.kind === "event" ? c.name : c.programme || "Guide channel",
    alternate: false,
  }));
  const feeds = [...e.streams].sort((a, b) => Number(a.alternate) - Number(b.alternate));
  for (const s of feeds) {
    out.push({
      target: {
        kind: "stream",
        id: s.stream_id,
        title: s.feed ? `${title} · ${s.feed}` : title,
      },
      label: s.feed || (s.alternate ? "Alternate view" : "Provider feed"),
      detail: `${s.provider_name} · ${s.name}`,
      alternate: s.alternate === true,
    });
  }
  return out;
}

/** watchTargetOf is what the player plays for an event: its main channel,
 * else its first main feed. */
export function watchTargetOf(e: SportsEvent): WatchTarget | undefined {
  const ch = e.channels.find((c) => c.kind === "event" && !c.feed) ?? e.channels.find((c) => c.kind === "event") ?? e.channels[0];
  if (ch)
    return {
      kind: "channel",
      id: ch.channel_id,
      title: ch.kind === "event" ? ch.name : `${ch.name} · ${eventTitle(e)}`,
    };
  const s = mainFeeds(e)[0] ?? e.streams[0];
  return s
    ? {
        kind: "stream",
        id: s.stream_id,
        title: s.feed ? `${eventTitle(e)} · ${s.feed}` : eventTitle(e),
      }
    : undefined;
}

/** stepLive is the live game before or after the one t plays (wrapping),
 * or the first one when t plays none of them. */
export function stepLive(live: SportsEvent[], t: { kind: "channel" | "stream"; id: number } | null, dir: 1 | -1): SportsEvent | undefined {
  if (live.length === 0) return undefined;
  const cur = t ? live.findIndex((e) => eventFor([e], t) !== undefined) : -1;
  if (cur < 0) return dir === 1 ? live[0] : live[live.length - 1];
  if (live.length === 1) return undefined;
  return live[(cur + dir + live.length) % live.length];
}

/** waysToWatch counts an event's channels and main feeds (the "N ways to watch"). */
export function waysToWatch(e: SportsEvent): number {
  return e.channels.length + mainFeeds(e).length;
}

/** SlotLeague is one league's games inside a time slot, in display order. */
export type SlotLeague = { label: string; events: SportsEvent[]; followed: boolean };

/** TimeSlot is every game starting at the same moment (or all "time TBD" games of a day). */
export type TimeSlot = { key: string; start: Date; tbd: boolean; count: number; leagues: SlotLeague[] };

/**
 * slotOrder sorts the games of one league inside a slot: games with a
 * followed team first, then the most ways to watch, then by title.
 */
export function slotOrder(followed: (e: SportsEvent) => boolean = () => false) {
  return (a: SportsEvent, b: SportsEvent) =>
    Number(followed(b)) - Number(followed(a)) || waysToWatch(b) - waysToWatch(a) || eventTitle(a).localeCompare(eventTitle(b));
}

/**
 * timeSlots groups time-ordered events by start time for the Live Events
 * lists: one slot per start, TBD games in one slot at the end. Inside a
 * slot, games are split by league: leagues with a followed game first,
 * then the biggest, then by name; each league's games in slotOrder.
 */
export function timeSlots(events: SportsEvent[], followed: (e: SportsEvent) => boolean = () => false): TimeSlot[] {
  const timed = new Map<number, SportsEvent[]>();
  const tbd: SportsEvent[] = [];
  for (const e of events) {
    if (e.time_tbd) {
      tbd.push(e);
      continue;
    }
    const t = new Date(e.start_at).getTime();
    const list = timed.get(t);
    if (list) list.push(e);
    else timed.set(t, [e]);
  }
  const build = (key: string, start: Date, isTbd: boolean, list: SportsEvent[]): TimeSlot => {
    const by = new Map<string, SlotLeague>();
    for (const e of list) {
      const label = leagueLabel(e);
      let g = by.get(label);
      if (!g) {
        g = { label, events: [], followed: false };
        by.set(label, g);
      }
      g.events.push(e);
      if (followed(e)) g.followed = true;
    }
    const order = slotOrder(followed);
    const leagues = [...by.values()]
      .map((g) => ({ ...g, events: [...g.events].sort(order) }))
      .sort((a, b) => Number(b.followed) - Number(a.followed) || b.events.length - a.events.length || a.label.localeCompare(b.label));
    return { key, start, tbd: isTbd, count: list.length, leagues };
  };
  const out = [...timed.entries()].sort((a, b) => a[0] - b[0]).map(([t, list]) => build(`t${t}`, new Date(t), false, list));
  if (tbd.length > 0) out.push(build(`tbd${dayKey(tbd[0]!.start_at)}`, new Date(tbd[0]!.start_at), true, tbd));
  return out;
}

/**
 * cropBuckets trims the timeline to the hours from the first to the last
 * hour with games, keeping `pad` empty hours on each side.
 */
export function cropBuckets<T extends { count: number }>(buckets: T[], pad = 1): T[] {
  const first = buckets.findIndex((b) => b.count > 0);
  if (first < 0) return [];
  let last = first;
  buckets.forEach((b, i) => {
    if (b.count > 0) last = i;
  });
  return buckets.slice(Math.max(0, first - pad), Math.min(buckets.length, last + pad + 1));
}

/**
 * MAJOR_LEAGUES are league abbreviations ranked ahead of others among live
 * games with the same number of ways to watch (no viewer data exists, so
 * "popular" is a guess from what Riskwatch knows).
 */
const MAJOR_LEAGUES = new Set(["NFL", "NBA", "NHL", "MLB", "NCAAF", "EPL", "UCL", "LALIGA", "BUN", "SA", "L1", "MLS", "F1", "UFC"]);

/**
 * byPopularity ranks live games for Live now: games with a followed team
 * or league first, then games with a picture (not only the provider's
 * waiting screen), then the most ways to watch (providers carry more
 * feeds for bigger games), then major leagues, then the earliest start,
 * then by title.
 */
export function byPopularity(events: SportsEvent[], followed: (e: SportsEvent) => boolean = () => false): SportsEvent[] {
  const major = (e: SportsEvent) => MAJOR_LEAGUES.has((e.league_abbreviation || "").toUpperCase());
  return [...events].sort(
    (a, b) =>
      Number(followed(b)) - Number(followed(a)) ||
      Number(isWaiting(a)) - Number(isWaiting(b)) ||
      waysToWatch(b) - waysToWatch(a) ||
      Number(major(b)) - Number(major(a)) ||
      new Date(a.start_at).getTime() - new Date(b.start_at).getTime() ||
      eventTitle(a).localeCompare(eventTitle(b)),
  );
}
