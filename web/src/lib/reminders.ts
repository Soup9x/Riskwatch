import type { GameReminders } from "../api/types";

/** Lead times offered for game reminders, in minutes. */
export const leadChoices = [5, 10, 15, 20, 30, 45, 60, 90, 120];

/** reminderSummary describes reminder settings in one line, e.g. "15 min before games of your teams and leagues, quiet 23:00–07:00". */
export function reminderSummary(r: GameReminders): string {
  if (!r.enabled) return "Off";
  if (!r.teams && !r.leagues)
    return "On, but neither teams nor leagues are chosen";
  const what =
    r.teams && r.leagues
      ? "your teams and leagues"
      : r.teams
        ? "your teams"
        : "your leagues";
  let s = `${r.lead_minutes} min before games of ${what}`;
  if (r.quiet_start && r.quiet_end)
    s += `, quiet ${r.quiet_start}–${r.quiet_end}`;
  return s;
}

/** browserTimeZone is the IANA zone the browser runs in, saved with reminder settings for quiet hours and times in messages. */
export function browserTimeZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "";
  } catch {
    return "";
  }
}
