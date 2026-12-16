/** The steps an update goes through, in order, as install.sh logs them. */
export const updateSteps = ["Get the new code", "Build the image", "Back up the database", "Restart", "Health check"] as const;

/**
 * updateStep maps install.sh's current log line (its "phase") to an index in
 * updateSteps, or -1 before the first step.
 */
export function updateStep(phase: string | undefined): number {
  const p = (phase ?? "").toLowerCase();
  if (p.startsWith("starting riskwatch")) return 3;
  if (!p || p.startsWith("starting") || p.startsWith("waiting for the host")) return -1;
  if (p.startsWith("fetching") || p.startsWith("cloning") || p.startsWith("updating") || p.startsWith("installing") || p.startsWith("using") || p.startsWith("host updater") || p.startsWith("creating"))
    return 0;
  if (p.startsWith("building")) return 1;
  if (p.startsWith("backing up") || p.startsWith("backed up")) return 2;
  if (p.startsWith("waiting for riskwatch") || p.startsWith("riskwatch is up")) return 4;
  if (p.startsWith("rolling back") || p.startsWith("restoring") || p.startsWith("rolled back")) return 4;
  return 0;
}

export type RunState = "queued" | "running" | "succeeded" | "failed" | "rolled_back";

/** active reports whether an update is queued or in progress. */
export function active(state: RunState | undefined): boolean {
  return state === "queued" || state === "running";
}

export const stateLabel: Record<RunState, string> = {
  queued: "Queued",
  running: "Updating",
  succeeded: "Updated",
  failed: "Failed",
  rolled_back: "Rolled back",
};

/** maxLogChars keeps the in-page log bounded; the oldest text is dropped. */
export const maxLogChars = 400_000;

/** appendLog adds a chunk to the log text, starting over on reset. */
export function appendLog(prev: string, chunk: { text: string; reset: boolean }): string {
  const next = (chunk.reset ? "" : prev) + chunk.text;
  if (next.length <= maxLogChars) return next;
  const cut = next.length - maxLogChars;
  const nl = next.indexOf("\n", cut);
  return next.slice(nl >= 0 ? nl + 1 : cut);
}

/** formatStamp shows an instant like "12/15/2026, 2:12 PM EST" in the user's time zone. */
export function formatStamp(iso: string | null | undefined, timeZone?: string): string {
  if (!iso) return "unknown";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "unknown";
  return d.toLocaleString(undefined, { year: "numeric", month: "2-digit", day: "2-digit", hour: "numeric", minute: "2-digit", timeZoneName: "short", timeZone });
}

/** formatDay shows the date only, for changelog rows. */
export function formatDay(iso: string | null | undefined, timeZone?: string): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return d.toLocaleDateString(undefined, { year: "numeric", month: "2-digit", day: "2-digit", timeZone });
}

export type CheckState = "available" | "current" | "unchecked" | "error";

/** checkState is the badge next to "Riskwatch version". */
export function checkState(st: { update_available: boolean; remote?: { error?: string; checked_at: string } | null }): CheckState {
  if (st.update_available) return "available";
  if (!st.remote) return "unchecked";
  if (st.remote.error) return "error";
  return "current";
}
