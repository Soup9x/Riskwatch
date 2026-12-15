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
