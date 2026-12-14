/** relativeTime formats a past or future instant like "5m ago" or "in 2h 20m". */
export function relativeTime(iso: string | null | undefined, now: Date = new Date()): string {
  if (!iso) return "never";
  const t = new Date(iso).getTime();
  if (Number.isNaN(t)) return "unknown";
  const diff = Math.round((t - now.getTime()) / 1000);
  const abs = Math.abs(diff);
  if (abs < 45) return "just now";
  const m = Math.floor(abs / 60);
  const h = Math.floor(m / 60);
  const d = Math.floor(h / 24);
  let label: string;
  if (d > 0) label = `${d}d${h % 24 ? ` ${h % 24}h` : ""}`;
  else if (h > 0) label = `${h}h${m % 60 ? ` ${m % 60}m` : ""}`;
  else label = `${Math.max(m, 1)}m`;
  return diff < 0 ? `${label} ago` : `in ${label}`;
}

/** formatDateTime shows an instant in the user's time zone. */
export function formatDateTime(iso: string | null | undefined, timeZone?: string): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "—";
  return d.toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short", timeZone });
}
