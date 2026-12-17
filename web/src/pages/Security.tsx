import { useState } from "react";
import { Link } from "react-router";
import { useBlocks, useSecuritySettings, useSecurityStatus, useUnblock, useUpdateSecuritySettings, useUsers } from "../api/queries";
import { SignInLog, StreamLog } from "../components/security";
import { Badge, Button, Card, Checkbox, Empty, ErrorText, Field, Input, PageHeader, Select } from "../components/ui";
import { formatDateTime, relativeTime } from "../lib/time";

/** SecurityPage is the admin's view of sign-in security across accounts. */
export default function SecurityPage() {
  const users = useUsers();
  const [userId, setUserId] = useState(0);
  const [ip, setIP] = useState("");
  return (
    <section className="flex max-w-6xl flex-col gap-4">
      <PageHeader title="Security" subtitle="Sign-in blocks, two-factor rules, and who signed in and watched from where. Logs keep 90 days." />
      <div className="grid gap-4 lg:grid-cols-2">
        <SettingsCard />
        <BlocksCard onIP={setIP} />
      </div>
      <Card>
        <div className="flex flex-wrap items-end gap-3">
          <Field label="Account">
            <Select value={userId} onChange={(e) => setUserId(Number(e.target.value))}>
              <option value={0}>Everyone</option>
              {users.data?.map((u) => (
                <option key={u.id} value={u.id}>
                  {u.username}
                </option>
              ))}
            </Select>
          </Field>
          <Field label="Address">
            <Input placeholder="Any IP" value={ip} onChange={(e) => setIP(e.target.value.trim())} className="w-48 font-mono" />
          </Field>
          {(userId !== 0 || ip) && (
            <Button
              variant="ghost"
              onClick={() => {
                setUserId(0);
                setIP("");
              }}
            >
              Clear
            </Button>
          )}
        </div>
      </Card>
      <SignInLog who="all" userId={userId || undefined} ip={ip || undefined} title="Sign-in and security log" onIP={setIP} />
      <StreamLog who="all" userId={userId || undefined} title="Streaming log" />
    </section>
  );
}

function SettingsCard() {
  const settings = useSecuritySettings();
  const mine = useSecurityStatus();
  const update = useUpdateSecuritySettings();
  const s = settings.data;
  const canRequire = mine.data?.two_factor.enabled ?? false;
  return (
    <Card title="Sign-in rules">
      <ErrorText error={settings.error ?? update.error} />
      {s && (
        <div className="flex flex-col gap-3 text-sm">
          <Checkbox
            label="Require two-factor sign-in for admins"
            checked={s.require_admin_2fa}
            onChange={(v) => update.mutate({ require_admin_2fa: v })}
          />
          {!s.require_admin_2fa && !canRequire && (
            <p className="text-xs text-muted">
              Turn on two-factor sign-in for your own account first, under{" "}
              <Link className="text-accent-fg hover:underline" to="/account/security">
                Account → Security
              </Link>
              .
            </p>
          )}
          {!s.secret_key && <p className="text-warn">RISKWATCH_SECRET_KEY is not set, so nobody can turn on two-factor sign-in.</p>}
          <ul className="list-disc space-y-1 pl-5 text-muted">
            <li>
              10 wrong passwords or codes from one address in 15 minutes block it: {s.block_minutes.map(minutes).join(", then ")} for repeat
              offenders within a week. Blocks survive restarts.
            </li>
            <li>20 failures for one username pause it, except from addresses that signed in as it in the last 30 days.</li>
            <li>Alerts (Notifications → Security): blocks, sign-ins from a new device, and an account streaming from {s.sharing_places} or more places at once.</li>
          </ul>
          <div className="rounded-lg border border-border bg-field/50 px-3 py-2 text-xs text-muted">
            <div className="mb-1 font-medium text-fg">Real client addresses</div>
            Addresses come from CF-Connecting-IP / X-Forwarded-For only when the connection comes from a trusted proxy (RISKWATCH_TRUSTED_PROXIES):{" "}
            <span className="font-mono">{s.trusted_proxies.length > 4 ? `${s.trusted_proxies.slice(0, 4).join(", ")} and ${s.trusted_proxies.length - 4} more` : s.trusted_proxies.join(", ") || "none"}</span>. A
            Cloudflare Tunnel is covered by default. If Cloudflare proxies to this server's public address, add <span className="font-mono">cloudflare</span> to that list, or
            every visitor looks like a Cloudflare address.
          </div>
        </div>
      )}
    </Card>
  );
}

function minutes(m: number): string {
  if (m >= 60 * 24) return `${m / 60 / 24} day${m === 1440 ? "" : "s"}`;
  if (m >= 60) return `${m / 60} hour${m === 60 ? "" : "s"}`;
  return `${m} minutes`;
}

function BlocksCard({ onIP }: { onIP: (ip: string) => void }) {
  const blocks = useBlocks();
  const unblock = useUnblock();
  const active = blocks.data?.filter((b) => b.active).length ?? 0;
  return (
    <Card title="Blocked addresses" actions={active > 0 && <Badge tone="bad">{active} blocked</Badge>}>
      <ErrorText error={blocks.error ?? unblock.error} />
      {blocks.data?.length === 0 && <Empty>No address has been blocked this week.</Empty>}
      <ul className="divide-y divide-border">
        {blocks.data?.map((b) => (
          <li key={b.client_ip} className="flex items-center justify-between gap-3 py-2 text-sm">
            <div className="min-w-0">
              <button type="button" className="font-mono text-strong hover:text-accent-fg hover:underline" onClick={() => onIP(b.client_ip)} title="Show this address in the log">
                {b.client_ip}
              </button>
              <div className="text-xs text-muted">
                {b.active ? (
                  <span className="text-accent-fg" title={formatDateTime(b.blocked_until)}>
                    blocked until {formatDateTime(b.blocked_until)}
                  </span>
                ) : (
                  "not blocked now"
                )}{" "}
                · {b.strikes} strike{b.strikes === 1 ? "" : "s"} · last {relativeTime(b.last_strike_at)}
                {b.last_username && <> · tried “{b.last_username}”</>}
              </div>
            </div>
            <Button variant="ghost" disabled={unblock.isPending} onClick={() => unblock.mutate(b.client_ip)}>
              {b.active ? "Unblock" : "Forget"}
            </Button>
          </li>
        ))}
      </ul>
    </Card>
  );
}
