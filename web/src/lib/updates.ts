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
