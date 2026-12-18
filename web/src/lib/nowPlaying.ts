import type { ActiveStream, ActiveViewer } from "../api/types";

/** Watcher is a viewer of a relay, directly or through one it feeds. */
export interface Watcher {
  viewer: ActiveViewer;
  /** How the stream reaches them when not directly: "RedZone: NFL RedZone", "h264-720p". */
  through?: string;
}

function feedLabel(f: ActiveStream["feeds"][number]): string {
  if (f.redzone) return `RedZone: ${f.channel_name}`;
  return f.preset ? `converted (${f.preset})` : f.channel_name;
}

function relayOf(all: ActiveStream[], channelId: number, preset: string) {
  return all.find((s) => s.channel_id === channelId && s.preset === preset);
}

/**
 * watchersOf lists everyone watching s: its own viewers, then the viewers of
 * the relays it feeds (a transcode of it, a RedZone channel showing it), and
 * of the relays those feed.
 */
export function watchersOf(s: ActiveStream, all: ActiveStream[]): Watcher[] {
  const out: Watcher[] = s.viewers.map((viewer) => ({ viewer }));
  const seen = new Set([`${s.channel_id}/${s.preset}`]);
  const walk = (feeds: ActiveStream["feeds"], through: string | undefined, depth: number) => {
    if (depth > 3) return;
    for (const f of feeds) {
      const key = `${f.channel_id}/${f.preset}`;
      if (seen.has(key)) continue;
      seen.add(key);
      const r = relayOf(all, f.channel_id, f.preset);
      if (!r) continue;
      const label = through ? `${through}, ${feedLabel(f)}` : feedLabel(f);
      for (const viewer of r.viewers) out.push({ viewer, through: label });
      walk(r.feeds, label, depth + 1);
    }
  };
  walk(s.feeds, undefined, 0);
  return out;
}

/** watcherNames are the distinct usernames watching anything, in order. */
export function watcherNames(streams: ActiveStream[]): string[] {
  const names: string[] = [];
  for (const s of streams) for (const v of s.viewers) if (!names.includes(v.username)) names.push(v.username);
  return names;
}

/**
 * sortStreams puts relays people watch first (most watchers first), then
 * idle ones, then background checks; ties keep the oldest first.
 */
export function sortStreams(streams: ActiveStream[]): ActiveStream[] {
  const rank = (s: ActiveStream) => {
    const n = watchersOf(s, streams).length;
    if (n > 0) return -n;
    return s.checks.length > 0 ? 2 : 1;
  };
  return [...streams].sort(
    (a, b) => rank(a) - rank(b) || new Date(a.started_at).getTime() - new Date(b.started_at).getTime() || a.channel_id - b.channel_id,
  );
}

/** outputLabel says how a viewer watches. */
export function outputLabel(output: string): string {
  switch (output) {
    case "browser":
      return "web player";
    case "cast":
      return "cast";
    case "tv":
      return "TV app";
    case "m3u":
      return "M3U playlist";
    case "xtream":
      return "Xtream app";
    case "hdhr":
      return "HDHomeRun";
    default:
      return output;
  }
}

/** idleReason explains a relay nobody watches. */
export function idleReason(s: ActiveStream): string {
  if (s.checks.length > 0) {
    return `Nobody is watching. Riskwatch is running a ${s.checks.join(" and ")} on it and gives the connection up as soon as someone needs it.`;
  }
  return "Nobody is watching. Kept open a few seconds so a quick reconnect is instant.";
}
