import type { AutoIssue, AutoIssueKind, AutoStreamKind, Channel, ChannelAuto } from "../api/types";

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

/** OTHER labels issues and channels without a league. */
export const OTHER = "Other";

/** IssueGroup is one league's section on the Fix page. */
export type IssueGroup = { label: string; issues: AutoIssue[]; kinds: Partial<Record<AutoIssueKind, number>> };

/**
 * groupIssues splits Fix issues by league (the series the stream points to),
 * biggest first, issues without a league last. Each group keeps the list's
 * order and counts its kinds.
 */
export function groupIssues(items: AutoIssue[]): IssueGroup[] {
  const by = new Map<string, IssueGroup>();
  for (const is of items) {
    const label = is.league || OTHER;
    let g = by.get(label);
    if (!g) {
      g = { label, issues: [], kinds: {} };
      by.set(label, g);
    }
    g.issues.push(is);
    g.kinds[is.kind] = (g.kinds[is.kind] ?? 0) + 1;
  }
  return [...by.values()].sort(
    (a, b) => Number(a.label === OTHER) - Number(b.label === OTHER) || b.issues.length - a.issues.length || a.label.localeCompare(b.label),
  );
}

/** ChannelStateKey is a channel's state for the Channels filter chips. */
export type ChannelStateKey = "live" | "upcoming" | "ended" | "regular";

/** channelState: live, upcoming or ended for automatic event channels; regular for everything else. */
export function channelState(c: Pick<Channel, "auto">, now: Date = new Date()): ChannelStateKey {
  const a = c.auto;
  if (!a || a.kind !== "event") return "regular";
  // Live from the game's start, not from the window's lead time.
  const start = a.starts_at ?? a.active_from;
  if (start && new Date(start) > now) return "upcoming";
  if (a.active_until && new Date(a.active_until) <= now) return "ended";
  return "live";
}

/** ChannelSection is one block of the Channels page when grouped by league. */
export type ChannelSection = { key: string; label: string; kind: "league" | "group"; channels: Channel[]; live: number };

/**
 * groupChannels splits channels for the "By league" view: event channels by
 * league (leagues with something live first, then by the earliest start),
 * then every other channel by its channel group, in list order.
 */
export function groupChannels(items: Channel[], now: Date = new Date()): ChannelSection[] {
  const leagues = new Map<string, ChannelSection & { first: number }>();
  const groups = new Map<string, ChannelSection>();
  for (const c of items) {
    if (c.auto?.kind === "event") {
      const label = c.auto.league || OTHER;
      let s = leagues.get(label);
      if (!s) {
        s = { key: `league:${label}`, label, kind: "league", channels: [], live: 0, first: Infinity };
        leagues.set(label, s);
      }
      s.channels.push(c);
      if (channelState(c, now) === "live") s.live++;
      const t = c.auto.starts_at ? new Date(c.auto.starts_at).getTime() : Infinity;
      s.first = Math.min(s.first, t);
    } else {
      const label = c.group_name || "Ungrouped";
      let s = groups.get(label);
      if (!s) {
        s = { key: `group:${label}`, label, kind: "group", channels: [], live: 0 };
        groups.set(label, s);
      }
      s.channels.push(c);
    }
  }
  const byStart = (a: Channel, b: Channel) =>
    (a.auto?.starts_at ? new Date(a.auto.starts_at).getTime() : Infinity) - (b.auto?.starts_at ? new Date(b.auto.starts_at).getTime() : Infinity) ||
    a.name.localeCompare(b.name);
  const ls = [...leagues.values()]
    .sort((a, b) => Number(b.live > 0) - Number(a.live > 0) || a.first - b.first || a.label.localeCompare(b.label))
    .map((s) => ({ key: s.key, label: s.label, kind: s.kind, live: s.live, channels: [...s.channels].sort(byStart) }));
  return [...ls, ...groups.values()];
}
