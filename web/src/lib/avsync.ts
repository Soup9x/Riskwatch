// Sound offsets of provider streams (GET/PUT /av-sync). Positive
// milliseconds delay the sound (it played ahead of the picture), negative
// ones delay the picture (the sound lagged).

/** LIMIT_MS mirrors avsync.Limit on the server. */
export const LIMIT_MS = 10_000;

export type SoundTiming = "early" | "late";

/** toOffset turns "the sound comes early/late by N seconds" into offset_ms. */
export function toOffset(timing: SoundTiming, seconds: number): number {
  if (!Number.isFinite(seconds) || seconds <= 0) return 0;
  const ms = Math.min(LIMIT_MS, Math.round(seconds * 10) * 100);
  return timing === "early" ? ms : -ms;
}

/** fromOffset is toOffset's inverse, for filling the form. */
export function fromOffset(ms: number): { timing: SoundTiming; seconds: number } {
  return { timing: ms < 0 ? "late" : "early", seconds: Math.abs(ms) / 1000 };
}

/** describeOffset labels a stored offset, or "" for none. */
export function describeOffset(ms: number): string {
  if (!ms) return "";
  const s = (Math.abs(ms) / 1000).toFixed(1);
  return ms > 0 ? `Sound delayed ${s} s` : `Picture delayed ${s} s`;
}
