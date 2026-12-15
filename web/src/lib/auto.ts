import type { AutoIssueKind, AutoStreamKind, ChannelAuto } from "../api/types";

/** kindLabel names what a provider stream turned out to be. */
export const kindLabel: Record<AutoStreamKind, string> = {
  placeholder: "Empty slot",
  event: "Event feed",
  alternate: "Alternate feed",
  camera: "Camera",
  regular: "Regular channel",
  team: "Team channel",
  ignored: "Ignored",
};

/** issueLabel names a Fix screen problem. */
export const issueLabel: Record<AutoIssueKind, string> = {
  unmatched_event: "No matching event",
  low_confidence: "Weak match",
  no_guide: "No guide data",
};

/** confidenceTone colours a match confidence like the guide matcher does. */
export function confidenceTone(c: number): "ok" | "warn" | "bad" {
  if (c >= 0.9) return "ok";
  if (c >= 0.75) return "warn";
  return "bad";
}

/**
 * autoState describes an automatic channel for the channel list: whether it
 * is an event channel, and if so whether outputs list it right now.
 */
export function autoState(a: ChannelAuto | null | undefined, now: Date = new Date()): { label: string; tone: "ok" | "muted" | "warn" } | null {
  if (!a) return null;
  if (a.kind === "regular") return { label: "Auto", tone: "ok" };
  if (a.active) return { label: "Event · on air", tone: "ok" };
  if (a.active_from && new Date(a.active_from) > now) return { label: "Event · upcoming", tone: "muted" };
  return { label: "Event · ended", tone: "warn" };
}

/** lockedLabel lists the fields a user edit took over. */
export function lockedLabel(locked: string[]): string {
  if (locked.length === 0) return "";
  const names: Record<string, string> = { name: "name", number: "number", group: "group", logo: "logo", streams: "streams", tvg_id: "tvg-id" };
  return "You set: " + locked.map((l) => names[l] ?? l).join(", ");
}
