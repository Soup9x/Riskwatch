import type { StreamQuality } from "../api/types";

/** qualityLabel is the short picture label ("1080p60"), or "" when unknown. */
export function qualityLabel(q: StreamQuality | null | undefined): string {
  return q?.label ?? "";
}

/**
 * qualityDetail describes a measured picture in a line, e.g.
 * "1920×1080 · 59.94 fps · H.264 · 6.2 Mbps · AAC".
 */
export function qualityDetail(q: StreamQuality | null | undefined): string {
  if (!q) return "Picture not measured yet";
  const parts: string[] = [];
  if (q.width > 0 && q.height > 0) parts.push(`${q.width}×${q.height}`);
  if (q.fps > 0) parts.push(`${q.fps} fps${q.interlaced ? " interlaced" : ""}`);
  else if (q.interlaced) parts.push("interlaced");
  if (q.codec) parts.push(q.codec);
  if (q.bitrate_kbps > 0) parts.push(q.bitrate_kbps >= 1000 ? `${(q.bitrate_kbps / 1000).toFixed(1)} Mbps` : `${q.bitrate_kbps} kbps`);
  if (q.audio.length > 0) parts.push(q.audio.join(", "));
  return parts.join(" · ");
}

/** qualityTone: HD and better is ok, SD is a warning. */
export function qualityTone(q: StreamQuality | null | undefined): "ok" | "warn" | "muted" {
  if (!q || q.height <= 0) return "muted";
  return q.height >= 700 ? "ok" : "warn";
}
