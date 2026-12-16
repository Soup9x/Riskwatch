import type { HealthSummary } from "../api/types";

export type HealthTone = "ok" | "warn" | "bad" | "muted";

/** healthTone colours a score: unrated is muted, 85+ ok, 60+ warn, else bad. */
export function healthTone(h: HealthSummary | null | undefined): HealthTone {
  if (!h || !h.rated) return "muted";
  if (h.score >= 85) return "ok";
  if (h.score >= 60) return "warn";
  return "bad";
}

/** healthLabel is the short score text: "92", or "new" before any play. */
export function healthLabel(h: HealthSummary | null | undefined): string {
  if (!h || !h.rated) return "new";
  return String(Math.round(h.score));
}

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? "" : "s"}`;

/**
 * healthDetail summarises recent problems in a line, e.g.
 * "1 failed start · 2 drops · 1.4 s to start · 3.2 h played".
 * Counts are decayed, so they are rounded; zeros are left out.
 */
export function healthDetail(h: HealthSummary | null | undefined): string {
  if (!h || !h.rated) return "Not played yet";
  const parts: string[] = [];
  const n = (v: number) => Math.round(v);
  if (n(h.failures) > 0) parts.push(plural(n(h.failures), "failed start"));
  if (n(h.stalls) > 0) parts.push(plural(n(h.stalls), "stall"));
  if (n(h.drops) > 0) parts.push(plural(n(h.drops), "drop"));
  if (parts.length === 0) parts.push("no problems");
  if (h.avg_startup_seconds != null) parts.push(`${h.avg_startup_seconds.toFixed(1)} s to start`);
  if (h.play_hours >= 0.1) parts.push(`${h.play_hours.toFixed(1)} h played`);
  return parts.join(" · ");
}

/** problemLabel names the last problem for people. */
export function problemLabel(p: string): string {
  switch (p) {
    case "failed":
      return "Failed to start";
    case "stall":
      return "Stalled";
    case "drop":
      return "Dropped";
    default:
      return "";
  }
}
