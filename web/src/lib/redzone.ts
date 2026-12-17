import type { RedZoneGame, RedZoneStatus } from "../api/types";

type LeagueLike = { id: number; name: string; abbreviation: string };

/** leaguesLabel names a RedZone channel's leagues ("NFL", "NFL, NCAAF"), or "All leagues". */
export function leaguesLabel(ids: number[], leagues: LeagueLike[] | undefined): string {
  if (ids.length === 0) return "All leagues";
  const names = ids.map((id) => {
    const l = leagues?.find((x) => x.id === id);
    return l ? l.abbreviation || l.name : `League ${id}`;
  });
  return [...new Set(names)].join(", ");
}

/** reasonsFor lists why a game is rated as it is; score-revealing reasons are left out in spoiler-free mode. */
export function reasonsFor(g: RedZoneGame, spoilerFree: boolean): string[] {
  return g.reasons.filter((r) => !spoilerFree || !r.spoiler).map((r) => r.text);
}

/** excitement maps a game's score to 0-100 for a bar. */
export function excitement(score: number): number {
  return Math.max(0, Math.min(100, Math.round(score)));
}

/** onAir is the game a RedZone channel shows now, if any. */
export function onAir(s: RedZoneStatus): RedZoneGame | undefined {
  if (!s.playing || !s.on_air_event_id) return undefined;
  return s.games.find((g) => g.event_id === s.on_air_event_id);
}

export const DWELL_OPTIONS = [
  { v: 60, label: "1 minute" },
  { v: 120, label: "2 minutes (default)" },
  { v: 180, label: "3 minutes" },
  { v: 300, label: "5 minutes" },
  { v: 600, label: "10 minutes" },
];
