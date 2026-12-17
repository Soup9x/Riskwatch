import { useState, type FormEvent, type ReactNode } from "react";
import {
  useBeginTwoFactor,
  useDeleteMySession,
  useDevices,
  useDisableTwoFactor,
  useEnableTwoFactor,
  useRenewRecoveryCodes,
  useResetUserTwoFactor,
  useRevokeSessions,
  useSecurityLog,
  useSecurityStatus,
  useSessions,
  useStreamLog,
} from "../api/queries";
import type { Device, TOTPSetup } from "../api/types";
import { formatBytes, formatDuration } from "../lib/format";
import { actionLabel, actionTone, formatSecret, LOG_FILTERS, outputLabel, sessionLength } from "../lib/security";
import { formatDateTime, relativeTime } from "../lib/time";
import { useUser } from "../lib/user";
import { AppIcon, MonitorIcon, PhoneIcon, TvIcon } from "./icons";
import QRCode from "./QRCode";
import { Badge, Button, Card, CopyField, Empty, ErrorText, Field, Input, Modal, Toggle } from "./ui";

/** Who: your own account ("me") or a user id (admins). */
type Who = "me" | number;

export function DeviceIcon({ device }: { device: Device }) {
  if (device.kind === "tv") return <TvIcon />;
  if (device.kind === "app") return <AppIcon />;
  if (/iOS|iPadOS|Android/.test(device.os)) return <PhoneIcon />;
  return <MonitorIcon />;
}

function DeviceName({ device, sub }: { device: Device; sub?: ReactNode }) {
  return (
    <div className="flex min-w-0 items-center gap-2.5">
      <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-field text-muted">
        <DeviceIcon device={device} />
      </span>
      <div className="min-w-0">
        <div className="truncate text-sm font-medium text-strong">{device.label}</div>
        {sub && <div className="truncate text-xs text-muted">{sub}</div>}
      </div>
    </div>
  );
}

function MoreButton({ show, onClick, busy }: { show: boolean; onClick: () => void; busy: boolean }) {
  if (!show) return null;
  return (
    <div className="mt-3 flex justify-center">
      <Button variant="ghost" onClick={onClick} disabled={busy}>
        {busy ? "Loading…" : "Show older"}
      </Button>
    </div>
  );
}

// ---- Two-factor ----

/** TwoFactorCard turns two-factor sign-in on and off for your account. */
export function TwoFactorCard() {
  const user = useUser();
  const status = useSecurityStatus();
  const [dialog, setDialog] = useState<"setup" | "disable" | "codes" | null>(null);
  const tf = status.data?.two_factor;
  const adminLocked = !!status.data?.require_admin_2fa && user.role === "admin";
  return (
    <Card
      title="Two-factor sign-in"
      actions={tf && (tf.enabled ? <Badge tone="ok">On</Badge> : <Badge tone="warn">Off</Badge>)}
    >
      <ErrorText error={status.error} />
      {status.data && tf && (
        <div className="flex flex-col gap-3 text-sm">
          {tf.enabled ? (
            <>
              <p className="text-muted">
                Signing in needs your password and a code from your authenticator app. On since {formatDateTime(tf.enabled_at)}.{" "}
                <span className={tf.recovery_codes_left <= 2 ? "text-warn" : ""}>
                  {tf.recovery_codes_left} recovery code{tf.recovery_codes_left === 1 ? "" : "s"} left.
                </span>
              </p>
              <div className="flex flex-wrap gap-2">
                <Button onClick={() => setDialog("codes")}>New recovery codes</Button>
                <Button
                  variant="danger"
                  onClick={() => setDialog("disable")}
                  disabled={adminLocked}
                  title={adminLocked ? "This server requires two-factor sign-in for admins" : undefined}
                >
                  Turn off
                </Button>
              </div>
            </>
          ) : (
            <>
              <p className="text-muted">
                Protect your account with a code from an authenticator app (Google Authenticator, Microsoft Authenticator, 1Password, Bitwarden, Authy…) as well as your password. TV apps keep using
                your app URLs.
              </p>
              {status.data.setup_required && (
                <p className="rounded-lg border border-warn/40 bg-warn/10 px-3 py-2 text-warn">This server requires two-factor sign-in for admins. Turn it on to use the admin pages.</p>
              )}
              {!status.data.secret_key ? (
                <p className="text-warn">Two-factor sign-in needs RISKWATCH_SECRET_KEY to be set on the server.</p>
              ) : (
                <div>
                  <Button variant="primary" onClick={() => setDialog("setup")}>
                    Turn on two-factor sign-in
                  </Button>
                </div>
              )}
            </>
          )}
        </div>
      )}
      {dialog === "setup" && <SetupDialog onClose={() => setDialog(null)} />}
      {dialog === "disable" && <DisableDialog onClose={() => setDialog(null)} />}
      {dialog === "codes" && <RenewCodesDialog onClose={() => setDialog(null)} />}
    </Card>
  );
}

function PasswordStep({ label, busy, error, onSubmit, children }: { label: string; busy: boolean; error: unknown; onSubmit: (pw: string) => void; children?: ReactNode }) {
  const [pw, setPw] = useState("");
  const submit = (e: FormEvent) => {
    e.preventDefault();
    onSubmit(pw);
  };
  return (
    <form onSubmit={submit} className="flex flex-col gap-3">
      {children}
      <Field label="Your password">
        <Input type="password" autoComplete="current-password" autoFocus value={pw} onChange={(e) => setPw(e.target.value)} required />
      </Field>
      <ErrorText error={error} />
      <div>
        <Button type="submit" variant="primary" disabled={busy || !pw}>
          {label}
        </Button>
      </div>
    </form>
  );
}

function RecoveryCodesView({ codes, onDone }: { codes: string[]; onDone: () => void }) {
  const text = codes.join("\n");
  const download = () => {
    const url = URL.createObjectURL(new Blob([`Riskwatch recovery codes\n\n${text}\n`], { type: "text/plain" }));
    const a = document.createElement("a");
    a.href = url;
    a.download = "riskwatch-recovery-codes.txt";
    a.click();
    URL.revokeObjectURL(url);
  };
  return (
    <div className="flex flex-col gap-3 text-sm">
      <p className="text-muted">
        Keep these somewhere safe, like a password manager. Each one signs you in once if you lose your phone. They won't be shown again.
      </p>
      <ul className="grid grid-cols-2 gap-2 rounded-xl border border-border bg-field p-4 font-mono text-[15px] text-strong">
        {codes.map((c) => (
          <li key={c}>{c}</li>
        ))}
      </ul>
      <div className="flex flex-wrap gap-2">
        <Button onClick={() => void navigator.clipboard?.writeText(text)}>Copy</Button>
        <Button onClick={download}>Download</Button>
        <Button variant="primary" onClick={onDone}>
          I've saved them
        </Button>
      </div>
    </div>
  );
}

function SetupDialog({ onClose }: { onClose: () => void }) {
  const begin = useBeginTwoFactor();
  const enable = useEnableTwoFactor();
  const [setup, setSetup] = useState<TOTPSetup | null>(null);
  const [code, setCode] = useState("");
  const confirm = (e: FormEvent) => {
    e.preventDefault();
    enable.mutate(code);
  };
  return (
    <Modal title="Turn on two-factor sign-in" onClose={onClose}>
      {enable.data ? (
        <RecoveryCodesView codes={enable.data.recovery_codes} onDone={onClose} />
      ) : !setup ? (
        <PasswordStep label="Continue" busy={begin.isPending} error={begin.error} onSubmit={(pw) => begin.mutate(pw, { onSuccess: setSetup })} />
      ) : (
        <form onSubmit={confirm} className="flex flex-col gap-4 text-sm">
          <ol className="list-decimal space-y-1 pl-5 text-muted">
            <li>Open your authenticator app and add an account.</li>
            <li>Scan this code, or type the key by hand.</li>
            <li>Enter the 6-digit code the app shows.</li>
          </ol>
          <div className="flex flex-col items-center gap-4 sm:flex-row sm:items-start">
            <QRCode text={setup.otpauth_url} size={184} />
            <div className="flex min-w-0 flex-1 flex-col gap-3">
              <CopyField label="Key" value={formatSecret(setup.secret)} hint="Time-based, 6 digits, every 30 seconds." />
              <Field label="Code from the app">
                <Input
                  inputMode="numeric"
                  autoComplete="one-time-code"
                  autoFocus
                  placeholder="123 456"
                  value={code}
                  onChange={(e) => setCode(e.target.value)}
                  className="font-mono text-lg tracking-widest"
                  required
                />
              </Field>
              <ErrorText error={enable.error} />
              <div>
                <Button type="submit" variant="primary" disabled={enable.isPending || code.replace(/\D/g, "").length !== 6}>
                  Turn on
                </Button>
              </div>
            </div>
          </div>
        </form>
      )}
    </Modal>
  );
}

function DisableDialog({ onClose }: { onClose: () => void }) {
  const disable = useDisableTwoFactor();
  return (
    <Modal title="Turn off two-factor sign-in" onClose={onClose}>
      <PasswordStep label="Turn off" busy={disable.isPending} error={disable.error} onSubmit={(pw) => disable.mutate(pw, { onSuccess: onClose })}>
        <p className="text-sm text-muted">Signing in will only need your password. Your recovery codes stop working.</p>
      </PasswordStep>
    </Modal>
  );
}

function RenewCodesDialog({ onClose }: { onClose: () => void }) {
  const renew = useRenewRecoveryCodes();
  return (
    <Modal title="New recovery codes" onClose={onClose}>
      {renew.data ? (
        <RecoveryCodesView codes={renew.data.recovery_codes} onDone={onClose} />
      ) : (
        <PasswordStep label="Make new codes" busy={renew.isPending} error={renew.error} onSubmit={(pw) => renew.mutate(pw)}>
          <p className="text-sm text-muted">Your old recovery codes stop working.</p>
        </PasswordStep>
      )}
    </Modal>
  );
}

/** TwoFactorAdmin shows a user's 2FA status with a reset for admins. */
export function TwoFactorAdmin({ id, username }: { id: number; username: string }) {
  const status = useSecurityStatus(id);
  const reset = useResetUserTwoFactor();
  const tf = status.data?.two_factor;
  return (
    <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-border bg-field/50 px-4 py-3 text-sm">
      <div>
        <span className="font-medium text-strong">Two-factor sign-in </span>
        {tf ? tf.enabled ? <Badge tone="ok">On</Badge> : <Badge tone="warn">Off</Badge> : null}
        {tf?.enabled && <span className="ml-2 text-xs text-muted">{tf.recovery_codes_left} recovery codes left</span>}
      </div>
      {tf?.enabled && (
        <Button
          variant="danger"
          disabled={reset.isPending}
          onClick={() => window.confirm(`Turn off two-factor sign-in for ${username}? Do this when they lost their phone and codes.`) && reset.mutate(id)}
        >
          Reset two-factor
        </Button>
      )}
      <ErrorText error={status.error ?? reset.error} />
    </div>
  );
}

// ---- Sessions ----

/** SessionsCard lists the browsers signed in to an account. */
export function SessionsCard({ who }: { who: Who }) {
  const sessions = useSessions(who);
  const del = useDeleteMySession();
  const revoke = useRevokeSessions();
  const mine = who === "me";
  const others = sessions.data?.filter((s) => !s.current).length ?? 0;
  return (
    <Card
      title="Signed-in devices"
      actions={
        (mine ? others > 0 : (sessions.data?.length ?? 0) > 0) && (
          <Button
            variant="danger"
            disabled={revoke.isPending}
            onClick={() => window.confirm(mine ? "Sign out every other device?" : "Sign this user out everywhere? Their app URLs keep working.") && revoke.mutate(who)}
          >
            {mine ? "Sign out everywhere else" : "Sign out everywhere"}
          </Button>
        )
      }
    >
      <p className="mb-3 text-sm text-muted">Web browsers signed in to {mine ? "your" : "this"} account. TV and IPTV apps use app URLs instead; see Devices below.</p>
      <ErrorText error={sessions.error ?? del.error ?? revoke.error} />
      {sessions.data?.length === 0 && <Empty>No devices are signed in.</Empty>}
      <ul className="divide-y divide-border">
        {sessions.data?.map((s) => (
          <li key={s.id} className="flex items-center justify-between gap-3 py-2.5">
            <DeviceName
              device={s.device}
              sub={
                <>
                  {s.client_ip} · signed in {relativeTime(s.created_at)} · last used {relativeTime(s.last_seen_at)}
                </>
              }
            />
            {s.current ? (
              <Badge tone="ok">This device</Badge>
            ) : (
              mine && (
                <Button variant="ghost" disabled={del.isPending} onClick={() => del.mutate(s.id)}>
                  Sign out
                </Button>
              )
            )}
          </li>
        ))}
      </ul>
    </Card>
  );
}

// ---- Devices ----

/** DevicesCard sums up where an account signed in and streamed from. */
export function DevicesCard({ who }: { who: Who }) {
  const [days, setDays] = useState(30);
  const devices = useDevices(who, days);
  const ips = new Set(devices.data?.map((d) => d.client_ip));
  return (
    <Card
      title="Devices and places"
      actions={
        <Toggle
          options={[
            { v: 7, label: "7 days" },
            { v: 30, label: "30 days" },
            { v: 90, label: "90 days" },
          ]}
          value={days}
          onChange={setDays}
        />
      }
    >
      <ErrorText error={devices.error} />
      {devices.data && (
        <p className="mb-3 text-sm text-muted">
          {devices.data.length} device{devices.data.length === 1 ? "" : "s"} at {ips.size} address{ips.size === 1 ? "" : "es"} in the last {days} days. Each app on
          each network is one row.
        </p>
      )}
      {devices.data?.length === 0 && <Empty>Nothing in this period.</Empty>}
      {devices.data && devices.data.length > 0 && (
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="text-left text-xs text-muted">
              <tr>
                <th className="pb-2 font-medium">Device</th>
                <th className="pb-2 font-medium">Address</th>
                <th className="pb-2 font-medium">Used for</th>
                <th className="pb-2 text-right font-medium">Streams</th>
                <th className="pb-2 text-right font-medium">Last seen</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-border">
              {devices.data.map((d) => (
                <tr key={d.device.label + d.client_ip}>
                  <td className="py-2 pr-3">
                    <DeviceName device={d.device} sub={`first seen ${relativeTime(d.first_seen)}`} />
                  </td>
                  <td className="py-2 pr-3 font-mono text-xs">{d.client_ip || "—"}</td>
                  <td className="py-2 pr-3">
                    <div className="flex flex-wrap gap-1">
                      {d.streaming_now > 0 && <Badge tone="bad">Watching now</Badge>}
                      {d.signed_in && <Badge tone="ok">Signed in</Badge>}
                      {d.sign_ins > 0 && <Badge>{d.sign_ins} sign-in{d.sign_ins === 1 ? "" : "s"}</Badge>}
                      {d.outputs.map((o) => (
                        <Badge key={o}>{outputLabel(o)}</Badge>
                      ))}
                    </div>
                  </td>
                  <td className="py-2 pr-3 text-right tabular-nums">{d.streams}</td>
                  <td className="py-2 text-right text-xs text-muted" title={formatDateTime(d.last_seen)}>
                    {d.streaming_now > 0 ? "now" : relativeTime(d.last_seen)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}

// ---- Logs ----

/** SignInLog is the sign-in and security log of an account, or of all
 * accounts ("all", with a user column). */
export function SignInLog({ who, userId, ip, title = "Sign-in history", onIP }: { who: Who | "all"; userId?: number; ip?: string; title?: string; onIP?: (ip: string) => void }) {
  const [action, setAction] = useState("");
  const log = useSecurityLog(who, { userId, ip, action }, 25);
  const all = who === "all";
  return (
    <Card title={title} actions={<Toggle options={LOG_FILTERS} value={action} onChange={setAction} />}>
      <ErrorText error={log.error} />
      {log.data?.length === 0 && <Empty>Nothing logged yet.</Empty>}
      {log.data && log.data.length > 0 && (
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="text-left text-xs text-muted">
              <tr>
                <th className="pb-2 font-medium">When</th>
                <th className="pb-2 font-medium">What</th>
                {all && <th className="pb-2 font-medium">Account</th>}
                <th className="pb-2 font-medium">Device</th>
                <th className="pb-2 font-medium">Address</th>
                <th className="pb-2 font-medium">Details</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-border">
              {log.data.map((e) => (
                <tr key={e.id} className="align-top">
                  <td className="whitespace-nowrap py-2 pr-3 text-xs text-muted" title={formatDateTime(e.at)}>
                    {relativeTime(e.at)}
                  </td>
                  <td className="py-2 pr-3">
                    <Badge tone={actionTone(e.action, e.ok)}>{actionLabel(e.action, e.ok)}</Badge>
                  </td>
                  {all && <td className="py-2 pr-3">{e.username || "—"}</td>}
                  <td className="py-2 pr-3 text-xs">{e.user_agent ? e.device.label : "—"}</td>
                  <td className="py-2 pr-3 font-mono text-xs">
                    {onIP && e.client_ip ? (
                      <button type="button" className="hover:text-accent-fg hover:underline" onClick={() => onIP(e.client_ip)} title="Only this address">
                        {e.client_ip}
                      </button>
                    ) : (
                      e.client_ip || "—"
                    )}
                  </td>
                  <td className="py-2 text-xs text-muted">{e.detail}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <MoreButton show={log.hasMore} onClick={log.more} busy={log.isFetching} />
    </Card>
  );
}

/** StreamLog lists what an account (or every account) watched. */
export function StreamLog({ who, userId, title = "Watch history" }: { who: Who | "all"; userId?: number; title?: string }) {
  const log = useStreamLog(who, userId, 25);
  const all = who === "all";
  return (
    <Card title={title}>
      <ErrorText error={log.error} />
      {log.data?.length === 0 && <Empty>Nothing watched yet.</Empty>}
      {log.data && log.data.length > 0 && (
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="text-left text-xs text-muted">
              <tr>
                <th className="pb-2 font-medium">Started</th>
                {all && <th className="pb-2 font-medium">Account</th>}
                <th className="pb-2 font-medium">Channel</th>
                <th className="pb-2 font-medium">Watched with</th>
                <th className="pb-2 font-medium">Address</th>
                <th className="pb-2 text-right font-medium">Length</th>
                <th className="pb-2 text-right font-medium">Data</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-border">
              {log.data.map((s) => {
                const len = sessionLength(s);
                return (
                  <tr key={s.id}>
                    <td className="whitespace-nowrap py-2 pr-3 text-xs text-muted" title={formatDateTime(s.started_at)}>
                      {formatDateTime(s.started_at)}
                    </td>
                    {all && <td className="py-2 pr-3">{s.username}</td>}
                    <td className="max-w-64 truncate py-2 pr-3 text-strong" title={s.channel}>
                      {s.channel || `#${s.channel_id}`}
                      {s.preset && <span className="ml-1.5 text-xs text-muted">({s.preset})</span>}
                    </td>
                    <td className="py-2 pr-3 text-xs">
                      {s.device.label} <span className="text-muted">· {outputLabel(s.output)}</span>
                    </td>
                    <td className="py-2 pr-3 font-mono text-xs">{s.client_ip}</td>
                    <td className="whitespace-nowrap py-2 pr-3 text-right text-xs tabular-nums">
                      {s.live && <Badge tone="bad">Live</Badge>} {len.seconds !== null ? formatDuration(len.seconds) : <span className="text-muted">{len.label}</span>}
                    </td>
                    <td className="whitespace-nowrap py-2 text-right text-xs tabular-nums text-muted">{s.bytes > 0 ? formatBytes(s.bytes) : "—"}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      <MoreButton show={log.hasMore} onClick={log.more} busy={log.isFetching} />
    </Card>
  );
}
