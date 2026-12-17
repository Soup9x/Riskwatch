/** Labels and helpers for the sign-in log, streaming log and devices. */

const ACTIONS: Record<string, string> = {
  login: "Signed in",
  login_failed: "Failed sign-in",
  two_factor_failed: "Wrong two-factor code",
  blocked: "IP blocked",
  logout: "Signed out",
  password_changed: "Password changed",
  password_reset: "Password reset by an admin",
  two_factor_enabled: "Two-factor turned on",
  two_factor_disabled: "Two-factor turned off",
  two_factor_reset: "Two-factor reset by an admin",
  recovery_code_used: "Recovery code used",
  recovery_codes_renewed: "New recovery codes",
  session_revoked: "Device signed out",
  sessions_revoked: "Devices signed out",
  outputs_rotated: "App URLs revoked",
  api_key_created: "API key created",
  api_key_deleted: "API key revoked",
  tv_paired: "TV app paired",
  unblocked: "IP unblocked",
  setting_changed: "Setting changed",
  user_created: "Account created",
  user_disabled: "Account disabled",
  user_deleted: "Account deleted",
  new_device: "New device",
  sharing_suspected: "Streaming from several places",
};

/** actionLabel names a log action; failed attempts at an action say so. */
export function actionLabel(action: string, ok: boolean): string {
  const label = ACTIONS[action] ?? action.replaceAll("_", " ");
  if (ok || action.endsWith("_failed") || action === "blocked" || action === "sharing_suspected") return label;
  return `${label} (refused)`;
}

/** actionTone picks a badge tone: problems stand out, routine stays muted. */
export function actionTone(action: string, ok: boolean): "bad" | "warn" | "ok" | "muted" {
  if (action === "blocked" || action === "sharing_suspected") return "bad";
  if (!ok || action === "new_device" || action === "two_factor_disabled" || action === "two_factor_reset") return "warn";
  if (action === "login") return "ok";
  return "muted";
}

/** Filters offered on log pages. */
export const LOG_FILTERS: { v: string; label: string }[] = [
  { v: "", label: "Everything" },
  { v: "login,logout,new_device", label: "Sign-ins" },
  { v: "login_failed,two_factor_failed,blocked", label: "Failures" },
  {
    v: "password_changed,password_reset,two_factor_enabled,two_factor_disabled,two_factor_reset,recovery_code_used,recovery_codes_renewed,session_revoked,sessions_revoked,outputs_rotated,api_key_created,api_key_deleted,tv_paired",
    label: "Account changes",
  },
];

const OUTPUTS: Record<string, string> = {
  browser: "Web player",
  m3u: "M3U playlist",
  xtream: "Xtream app",
  hdhr: "HDHomeRun",
  cast: "Cast",
};

/** outputLabel names how a stream was watched. */
export function outputLabel(output: string): string {
  return OUTPUTS[output] ?? output;
}

/** sessionLength is a stream's length, or what is known about it. */
export function sessionLength(s: { live: boolean; ended_at: string | null; seconds: number }): { seconds: number | null; label: string } {
  if (s.live) return { seconds: s.seconds, label: "playing" };
  if (!s.ended_at) return { seconds: null, label: "cut off by a restart" };
  return { seconds: s.seconds, label: "" };
}

/** formatSecret groups a base32 key in fours for typing into an app. */
export function formatSecret(secret: string): string {
  return (secret.match(/.{1,4}/g) ?? []).join(" ");
}
