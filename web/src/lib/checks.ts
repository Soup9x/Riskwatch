import type { StreamCheck } from "../api/types";
import { relativeTime } from "./time";

export type CheckTone = "ok" | "bad" | "muted";

/** checkApplies: the check is about the game the channel shows now, recent, and not dismissed as wrong. */
export function checkApplies(c: StreamCheck | null | undefined): c is StreamCheck {
  return !!c && c.current && !(c.verdict === "wrong" && c.ignored);
}

/** checkTone colours a check: wrong is bad, match is ok, anything else (or out of date) muted. */
export function checkTone(c: StreamCheck | null | undefined): CheckTone {
  if (!checkApplies(c)) return "muted";
  if (c.verdict === "wrong") return "bad";
  if (c.verdict === "match") return "ok";
  return "muted";
}

const reasons: Record<string, string> = {
  no_video: "no video",
  no_captions: "no captions",
  few_names: "too few names heard",
  mixed: "heard both games",
};

/** checkLabel is the short badge text. */
export function checkLabel(c: StreamCheck | null | undefined): string {
  if (!c) return "not checked";
  if (!c.current) return "checked earlier";
  switch (c.verdict) {
    case "wrong":
      return c.ignored ? "wrong game (dismissed)" : "wrong game";
    case "match":
      return "right game";
  }
  return reasons[c.reason] ?? "unknown";
}

/**
 * checkDetail explains a check in a line, e.g.
 * "Playing Heat at Bears, from captions, 4m ago · heard Bears ×4, Whitcombe".
 */
export function checkDetail(c: StreamCheck, now: Date = new Date()): string {
  const when = relativeTime(c.checked_at, now);
  const how = c.shared ? "read from a stream being watched" : "own connection";
  const heard = c.heard.length > 0 ? ` · heard ${c.heard.slice(0, 5).join(", ")}` : "";
  switch (c.verdict) {
    case "wrong":
      return `Playing ${c.detected_title || "another game"}, from captions, ${when}${heard}`;
    case "match":
      return `Captions name ${c.event_title || "this game"}, ${when}${heard}`;
  }
  const why = reasons[c.reason] ?? "unclear";
  return `Couldn't tell (${why}), ${when} · ${how}${heard}`;
}
