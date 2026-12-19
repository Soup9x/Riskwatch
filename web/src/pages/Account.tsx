import { useState, type FormEvent } from "react";
import { Link } from "react-router";
import {
  useAPIKeys,
  useChangePassword,
  useCreateAPIKey,
  useDeleteAPIKey,
  useMyOutputs,
  useMySports,
  useRotateMyOutputs,
  useUpdateMySports,
} from "../api/queries";
import { Badge, Button, Card, Checkbox, CopyField, Empty, ErrorText, Field, Input, PageHeader } from "../components/ui";
import { PhoneAppCard } from "../components/Push";
import { AppearanceCard } from "../components/Appearance";
import { DevicesCard, SessionsCard, SignInLog, StreamLog, TwoFactorCard } from "../components/security";
import { relativeTime } from "../lib/time";
import { PairTVCard } from "./Pair";
import { useUser } from "../lib/user";

type Tab = "profile" | "security" | "activity";

const TABS: { tab: Tab; to: string; label: string }[] = [
  { tab: "profile", to: "/account", label: "Profile and apps" },
  { tab: "security", to: "/account/security", label: "Security" },
  { tab: "activity", to: "/account/activity", label: "Activity" },
];

/** AccountTabs switches between the account pages (shared with the user menu). */
function AccountTabs({ tab }: { tab: Tab }) {
  return (
    <nav className="mb-5 flex flex-wrap gap-1 border-b border-border" aria-label="Account">
      {TABS.map((t) => (
        <Link
          key={t.tab}
          to={t.to}
          aria-current={t.tab === tab ? "page" : undefined}
          className={`-mb-px border-b-2 px-3 py-2 text-sm font-medium transition-colors ${
            t.tab === tab ? "border-accent-fg text-strong" : "border-transparent text-muted hover:text-fg"
          }`}
        >
          {t.label}
        </Link>
      ))}
    </nav>
  );
}

export default function AccountPage({ tab = "profile" }: { tab?: Tab }) {
  const user = useUser();
  return (
    <section className={`flex flex-col gap-4 ${tab === "activity" ? "max-w-6xl" : "max-w-3xl"}`}>
      <PageHeader
        title="Your account"
        subtitle={
          <>
            Signed in as <span className="text-fg">{user.username}</span> ({user.role}).
            {user.max_streams > 0 && ` You can watch ${user.max_streams} stream${user.max_streams === 1 ? "" : "s"} at once.`}
          </>
        }
      />
      <AccountTabs tab={tab} />
      {tab === "profile" && (
        <>
          <SportsCard />
          <AppearanceCard />
          <PhoneAppCard />
          <PairTVCard />
          <OutputsCard />
          <APIKeysCard />
        </>
      )}
      {tab === "security" && (
        <>
          <TwoFactorCard />
          <PasswordCard />
          <SessionsCard who="me" />
        </>
      )}
      {tab === "activity" && (
        <>
          <DevicesCard who="me" />
          <StreamLog who="me" />
          <SignInLog who="me" />
        </>
      )}
    </section>
  );
}

function SportsCard() {
  const mine = useMySports();
  const update = useUpdateMySports();
  const n = mine.data ? mine.data.teams.length + mine.data.leagues.length : 0;
  return (
    <Card
      title="Sports"
      actions={
        <Link to="/teams" className="text-xs text-muted hover:text-fg">
          My teams
        </Link>
      }
    >
      <ErrorText error={mine.error ?? update.error} />
      {mine.data && (
        <div className="flex flex-col gap-2">
          <Checkbox
            label="Spoiler-free: hide scores and results"
            checked={mine.data.spoiler_free}
            onChange={(v) => update.mutate({ spoiler_free: v })}
          />
          <p className="text-sm text-muted">
            You follow {n === 0 ? "nothing yet" : `${n} team${n === 1 ? "" : "s"} or series`}.
          </p>
        </div>
      )}
    </Card>
  );
}

function OutputsCard() {
  const out = useMyOutputs();
  const rotate = useRotateMyOutputs();
  const doRotate = () => {
    if (window.confirm("Revoke your current URLs? Every app using them stops working until you give it the new ones.")) rotate.mutate();
  };
  return (
    <Card
      title="Client URLs"
      actions={
        <Button variant="danger" onClick={doRotate} disabled={rotate.isPending}>
          Revoke and regenerate
        </Button>
      }
    >
      <p className="mb-3 text-sm text-muted">
        Use these in IPTV apps, Plex, Jellyfin, Emby or Channels. They contain your private token, so treat them like a password.
      </p>
      <ErrorText error={out.error ?? rotate.error} />
      {out.data && (
        <div className="flex flex-col gap-3">
          <CopyField label="M3U playlist" value={out.data.m3u_url} />
          <CopyField label="XMLTV guide" value={out.data.xmltv_url} hint="Most apps pick this up from the playlist automatically." />
          <CopyField
            label="Sports calendar (iCal)"
            value={out.data.calendar_url}
            hint="Subscribe in Google, Apple or Outlook calendar. Lists the teams you follow; add ?scope=all for every league."
          />
          <CopyField
            label="HDHomeRun tuner"
            value={out.data.hdhomerun_url}
            hint="In Plex, Jellyfin or Emby, add an HDHomeRun tuner with this address, and the XMLTV URL above as its guide."
          />
          <div className="grid gap-3 sm:grid-cols-3">
            <CopyField label="Xtream server" value={out.data.xtream.server} />
            <CopyField label="Xtream username" value={out.data.xtream.username} />
            <CopyField label="Xtream password" value={out.data.xtream.password} hint="Not your sign-in password." />
          </div>
        </div>
      )}
    </Card>
  );
}

function APIKeysCard() {
  const keys = useAPIKeys();
  const create = useCreateAPIKey();
  const del = useDeleteAPIKey();
  const [name, setName] = useState("");
  const submit = (e: FormEvent) => {
    e.preventDefault();
    create.mutate(name.trim(), { onSuccess: () => setName("") });
  };
  return (
    <Card title="API keys">
      <p className="mb-3 text-sm text-muted">
        Keys act as you for scripts and integrations: send <code className="text-fg">Authorization: Bearer &lt;key&gt;</code>. Every endpoint is described on the{" "}
        <Link className="text-accent-fg hover:underline" to="/api-docs">
          API docs
        </Link>{" "}
        page.
      </p>
      <form onSubmit={submit} className="mb-3 flex gap-2">
        <Input placeholder="Key name, e.g. Home Assistant" value={name} onChange={(e) => setName(e.target.value)} className="flex-1" />
        <Button type="submit" variant="primary" disabled={!name.trim() || create.isPending}>
          Create key
        </Button>
      </form>
      <ErrorText error={create.error ?? del.error ?? keys.error} />
      {create.data && (
        <div className="mb-3 rounded-md border border-warn/40 bg-warn/10 p-3">
          <CopyField label={`New key "${create.data.name}"`} value={create.data.key} hint="Copy it now: it won't be shown again." />
        </div>
      )}
      {keys.data?.length === 0 && <Empty>No API keys.</Empty>}
      <ul className="divide-y divide-border">
        {keys.data?.map((k) => (
          <li key={k.id} className="flex items-center justify-between gap-3 py-2 text-sm">
            <div className="min-w-0">
              <div className="truncate font-medium">{k.name}</div>
              <div className="text-xs text-muted">
                <code>{k.prefix}…</code> · created {relativeTime(k.created_at)} ·{" "}
                {k.last_used_at ? `last used ${relativeTime(k.last_used_at)}` : <Badge>never used</Badge>}
              </div>
            </div>
            <Button variant="danger" onClick={() => window.confirm(`Revoke "${k.name}"?`) && del.mutate(k.id)}>
              Revoke
            </Button>
          </li>
        ))}
      </ul>
    </Card>
  );
}

function PasswordCard() {
  const change = useChangePassword();
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const submit = (e: FormEvent) => {
    e.preventDefault();
    change.mutate(
      { current_password: current, new_password: next },
      {
        onSuccess: () => {
          setCurrent("");
          setNext("");
        },
      },
    );
  };
  return (
    <Card title="Password">
      <form onSubmit={submit} className="flex flex-col gap-3 sm:flex-row sm:items-end">
        <Field label="Current password">
          <Input type="password" autoComplete="current-password" value={current} onChange={(e) => setCurrent(e.target.value)} required />
        </Field>
        <Field label="New password">
          <Input type="password" autoComplete="new-password" minLength={8} value={next} onChange={(e) => setNext(e.target.value)} required />
        </Field>
        <Button type="submit" disabled={change.isPending}>
          Change password
        </Button>
      </form>
      <div className="mt-2">
        <ErrorText error={change.error} />
        {change.isSuccess && <p className="text-sm text-ok">Password changed. Your other sessions were signed out.</p>}
      </div>
    </Card>
  );
}
