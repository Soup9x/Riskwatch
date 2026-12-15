/** Layout and formatting helpers for the guide grid. */

export const MINUTE = 60_000;

/** floorTo rounds an instant down to a multiple of stepMinutes. */
export function floorTo(d: Date, stepMinutes = 30): Date {
  const step = stepMinutes * MINUTE;
  return new Date(Math.floor(d.getTime() / step) * step);
}

/** slots lists the column start times of a window, every stepMinutes. */
export function slots(start: Date, hours: number, stepMinutes = 30): Date[] {
  const out: Date[] = [];
  const n = Math.round((hours * 60) / stepMinutes);
  for (let i = 0; i < n; i++) out.push(new Date(start.getTime() + i * stepMinutes * MINUTE));
  return out;
}

/** place returns the horizontal position of a programme clipped to the window, or null if outside it. */
export function place(
  start: string | Date,
  stop: string | Date,
  winStart: Date,
  winEnd: Date,
  pxPerMinute: number,
): { left: number; width: number; clippedStart: boolean; clippedEnd: boolean } | null {
  const s = new Date(start).getTime();
  const e = new Date(stop).getTime();
  const ws = winStart.getTime();
  const we = winEnd.getTime();
  if (e <= ws || s >= we || e <= s) return null;
  const from = Math.max(s, ws);
  const to = Math.min(e, we);
  return {
    left: ((from - ws) / MINUTE) * pxPerMinute,
    width: ((to - from) / MINUTE) * pxPerMinute,
    clippedStart: s < ws,
    clippedEnd: e > we,
  };
}

/** isAiring reports whether now falls within [start, stop). */
export function isAiring(start: string, stop: string, now: Date): boolean {
  const t = now.getTime();
  return new Date(start).getTime() <= t && t < new Date(stop).getTime();
}

/** progress is the fraction (0..1) of a programme that has aired. */
export function progress(start: string, stop: string, now: Date): number {
  const s = new Date(start).getTime();
  const e = new Date(stop).getTime();
  if (e <= s) return 0;
  return Math.min(1, Math.max(0, (now.getTime() - s) / (e - s)));
}

/** formatClock shows a time of day in the user's time zone, e.g. "7:30 PM". */
export function formatClock(d: string | Date, timeZone?: string): string {
  return new Date(d).toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit", timeZone });
}

/** formatDay shows a weekday and date in the user's time zone, e.g. "Tue, Dec 15". */
export function formatDay(d: string | Date, timeZone?: string): string {
  return new Date(d).toLocaleDateString(undefined, { weekday: "short", month: "short", day: "numeric", timeZone });
}

/** formatRange shows "7:00 PM – 9:00 PM (2h)". */
export function formatRange(start: string, stop: string, timeZone?: string): string {
  const mins = Math.round((new Date(stop).getTime() - new Date(start).getTime()) / MINUTE);
  const h = Math.floor(mins / 60);
  const m = mins % 60;
  const len = h > 0 ? `${h}h${m ? ` ${m}m` : ""}` : `${m}m`;
  return `${formatClock(start, timeZone)} – ${formatClock(stop, timeZone)} (${len})`;
}

/** confidenceTone maps a match confidence to a badge tone. */
export function confidenceTone(c: number): "ok" | "warn" | "bad" {
  if (c >= 0.9) return "ok";
  if (c >= 0.7) return "warn";
  return "bad";
}

/** percent formats 0.87 as "87%". */
export function percent(c: number): string {
  return `${Math.round(c * 100)}%`;
}
