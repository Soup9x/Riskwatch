import { useRef, useState, type FormEvent } from "react";
import {
  useDeleteProvider,
  useProviderRefreshes,
  useProviders,
  useRefreshProvider,
  useSaveProvider,
  useUploadPlaylist,
} from "../api/queries";
import type { Provider, ProviderInput, ProviderKind, Refresh } from "../api/types";
import { Badge, Button, Checkbox, Drawer, Empty, ErrorText, Field, Input, PageHeader, Select } from "../components/ui";
import { formatDateTime, relativeTime } from "../lib/time";

const kindLabel: Record<ProviderKind, string> = {
  m3u_url: "M3U URL",
  m3u_upload: "M3U upload",
  xtream: "Xtream Codes",
};

export default function ProvidersPage() {
  const providers = useProviders();
  const [editing, setEditing] = useState<Provider | "new" | null>(null);
  const [history, setHistory] = useState<Provider | null>(null);

  return (
    <section>
      <PageHeader
        title="Providers"
        subtitle="Where your streams come from. Refreshes never wipe your list: a failed or empty response keeps the last good one."
        actions={
          <Button variant="primary" onClick={() => setEditing("new")}>
            + Add provider
          </Button>
        }
      />
      <ErrorText error={providers.error} />
      {providers.data?.length === 0 && (
        <Empty>No providers yet. Add an M3U URL, upload a playlist, or connect an Xtream Codes account.</Empty>
      )}
      <div className="grid gap-3">
        {providers.data?.map((p) => (
          <ProviderRow key={p.id} p={p} onEdit={() => setEditing(p)} onHistory={() => setHistory(p)} />
        ))}
      </div>
      {editing && <ProviderForm provider={editing === "new" ? null : editing} onClose={() => setEditing(null)} />}
      {history && <HistoryDrawer provider={history} onClose={() => setHistory(null)} />}
    </section>
  );
}

function statusBadge(p: Provider) {
  if (p.refreshing) return <Badge tone="warn">Refreshing…</Badge>;
  if (!p.enabled) return <Badge>Disabled</Badge>;
  if (p.last_error) return <Badge tone="bad">Problem</Badge>;
  if (!p.last_success_at) return <Badge>Not loaded</Badge>;
  return <Badge tone="ok">OK</Badge>;
}

function ProviderRow({ p, onEdit, onHistory }: { p: Provider; onEdit: () => void; onHistory: () => void }) {
  const refresh = useRefreshProvider();
  const upload = useUploadPlaylist();
  const fileRef = useRef<HTMLInputElement>(null);
  const [notice, setNotice] = useState<string>("");

  const conns =
    p.max_connections === 0 ? "unlimited" : `${p.max_connections}${p.account_max_connections != null ? ` (panel: ${p.account_max_connections})` : ""}`;

  return (
    <div className="rounded-lg border border-border bg-panel px-4 py-3">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <div className="min-w-48 flex-1">
          <div className="flex items-center gap-2">
            <span className="font-semibold">{p.name}</span>
            {statusBadge(p)}
            <Badge>{kindLabel[p.kind]}</Badge>
          </div>
          <div className="mt-0.5 text-xs text-muted">
            {p.source_host || (p.kind === "m3u_upload" ? "uploaded file" : "—")}
            {p.username && ` · ${p.username}`}
          </div>
        </div>
        <Stat label="Streams" value={p.stream_count.toLocaleString()} />
        <Stat label="Groups" value={p.group_count.toLocaleString()} />
        <Stat label="Max conns" value={conns} />
        <Stat label="Last refresh" value={relativeTime(p.last_refresh_at)} title={formatDateTime(p.last_refresh_at)} />
        {p.account_expires_at && <Stat label="Expires" value={formatDateTime(p.account_expires_at)} />}
        <div className="flex items-center gap-1.5">
          {p.kind === "m3u_upload" ? (
            <>
              <input
                ref={fileRef}
                type="file"
                accept=".m3u,.m3u8,audio/x-mpegurl,application/x-mpegurl,text/plain"
                className="hidden"
                onChange={(e) => {
                  const file = e.target.files?.[0];
                  e.target.value = "";
                  if (!file) return;
                  upload.mutate(
                    { id: p.id, file },
                    { onSuccess: (r) => setNotice(summary(r)), onError: (err) => setNotice(err.message) },
                  );
                }}
              />
              <Button onClick={() => fileRef.current?.click()} disabled={upload.isPending}>
                {upload.isPending ? "Uploading…" : "Upload playlist"}
              </Button>
            </>
          ) : (
            <Button
              onClick={() => refresh.mutate({ id: p.id }, { onError: (err) => setNotice(err.message) })}
              disabled={p.refreshing || refresh.isPending}
            >
              Refresh
            </Button>
          )}
          <Button variant="ghost" onClick={onHistory}>
            History
          </Button>
          <Button variant="ghost" onClick={onEdit}>
            Edit
          </Button>
        </div>
      </div>
      {p.last_error && !p.refreshing && (
        <p className="mt-2 text-xs text-warn">
          {p.last_error}
          {p.last_error.includes("force") && (
            <Button variant="ghost" className="ml-2 !py-0 text-xs" onClick={() => refresh.mutate({ id: p.id, force: true })}>
              Accept anyway
            </Button>
          )}
        </p>
      )}
      {notice && <p className="mt-2 text-xs text-muted">{notice}</p>}
    </div>
  );
}

function summary(r: Refresh): string {
  if (r.status !== "ok") return r.message;
  return `Loaded ${r.total.toLocaleString()} streams: ${r.added} added, ${r.removed} removed, ${r.changed} changed.`;
}

function Stat({ label, value, title }: { label: string; value: string; title?: string }) {
  return (
    <div className="min-w-20" title={title}>
      <div className="text-[11px] uppercase tracking-wide text-muted">{label}</div>
      <div className="text-sm tabular-nums">{value}</div>
    </div>
  );
}

const intervals = [
  { v: 0, label: "Manual only" },
  { v: 60, label: "Every hour" },
  { v: 180, label: "Every 3 hours" },
  { v: 360, label: "Every 6 hours" },
  { v: 720, label: "Every 12 hours" },
  { v: 1440, label: "Daily" },
];

function ProviderForm({ provider, onClose }: { provider: Provider | null; onClose: () => void }) {
  const save = useSaveProvider();
  const del = useDeleteProvider();
  const isNew = provider === null;
  const [kind, setKind] = useState<ProviderKind>(provider?.kind ?? "xtream");
  const [name, setName] = useState(provider?.name ?? "");
  const [url, setUrl] = useState("");
  const [server, setServer] = useState("");
  const [username, setUsername] = useState(provider?.username ?? "");
  const [password, setPassword] = useState("");
  const [userAgent, setUserAgent] = useState(provider?.user_agent ?? "");
  const [maxConns, setMaxConns] = useState(String(provider?.max_connections ?? 1));
  const [interval, setRefreshEvery] = useState(provider?.refresh_interval_minutes ?? 720);
  const [enabled, setEnabled] = useState(provider?.enabled ?? true);
  const [confirmDelete, setConfirmDelete] = useState(false);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const input: ProviderInput = {
      name,
      enabled,
      user_agent: userAgent,
      max_connections: Number(maxConns) || 0,
    };
    if (isNew) input.kind = kind;
    if (kind !== "m3u_upload") input.refresh_interval_minutes = interval;
    if (kind === "m3u_url" && (isNew || url)) input.url = url;
    if (kind === "xtream") {
      if (isNew || server) input.server = server;
      input.username = username;
      if (password) input.password = password;
    }
    save.mutate({ id: provider?.id, input }, { onSuccess: onClose });
  };

  return (
    <Drawer title={isNew ? "Add provider" : `Edit ${provider.name}`} onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        {isNew && (
          <Field label="Type">
            <Select value={kind} onChange={(e) => setKind(e.target.value as ProviderKind)}>
              <option value="xtream">Xtream Codes account</option>
              <option value="m3u_url">M3U playlist URL</option>
              <option value="m3u_upload">Upload an M3U file</option>
            </Select>
          </Field>
        )}
        <Field label="Name">
          <Input value={name} onChange={(e) => setName(e.target.value)} required maxLength={100} placeholder="My provider" />
        </Field>
        {kind === "m3u_url" && (
          <Field label="Playlist URL" hint={isNew ? "Stored encrypted." : `Currently ${provider.source_host}. Leave blank to keep.`}>
            <Input value={url} onChange={(e) => setUrl(e.target.value)} required={isNew} type="url" placeholder="http://…/get.php?…" autoComplete="off" />
          </Field>
        )}
        {kind === "xtream" && (
          <>
            <Field label="Server" hint={isNew ? "Like http://host:8080" : `Currently ${provider.source_host}. Leave blank to keep.`}>
              <Input value={server} onChange={(e) => setServer(e.target.value)} required={isNew} placeholder="http://host:port" autoComplete="off" />
            </Field>
            <div className="grid grid-cols-2 gap-3">
              <Field label="Username">
                <Input value={username} onChange={(e) => setUsername(e.target.value)} required autoComplete="off" />
              </Field>
              <Field label="Password" hint={isNew ? "Stored encrypted." : "Leave blank to keep."}>
                <Input value={password} onChange={(e) => setPassword(e.target.value)} type="password" required={isNew} autoComplete="new-password" />
              </Field>
            </div>
          </>
        )}
        {kind === "m3u_upload" && isNew && (
          <p className="text-sm text-muted">After saving, use “Upload playlist” on the provider to load your file. Upload it again to refresh.</p>
        )}
        <div className="grid grid-cols-2 gap-3">
          <Field label="Max connections" hint="Concurrent streams your plan allows; 0 = unlimited.">
            <Input value={maxConns} onChange={(e) => setMaxConns(e.target.value)} type="number" min={0} max={1000} />
          </Field>
          {kind !== "m3u_upload" && (
            <Field label="Refresh">
              <Select value={interval} onChange={(e) => setRefreshEvery(Number(e.target.value))}>
                {intervals.map((i) => (
                  <option key={i.v} value={i.v}>
                    {i.label}
                  </option>
                ))}
                {!intervals.some((i) => i.v === interval) && <option value={interval}>Every {interval} min</option>}
              </Select>
            </Field>
          )}
        </div>
        <Field label="User agent" hint="Only if your provider requires a specific one.">
          <Input value={userAgent} onChange={(e) => setUserAgent(e.target.value)} placeholder="default" />
        </Field>
        <Checkbox label="Enabled" checked={enabled} onChange={setEnabled} />
        <ErrorText error={save.error ?? del.error} />
        <div className="flex items-center justify-between gap-2 pt-2">
          <div>
            {!isNew &&
              (confirmDelete ? (
                <Button variant="danger" onClick={() => del.mutate(provider.id, { onSuccess: onClose })}>
                  Delete provider and its streams?
                </Button>
              ) : (
                <Button variant="ghost" onClick={() => setConfirmDelete(true)}>
                  Delete…
                </Button>
              ))}
          </div>
          <div className="flex gap-2">
            <Button onClick={onClose}>Cancel</Button>
            <Button variant="primary" type="submit" disabled={save.isPending}>
              {save.isPending ? "Saving…" : isNew ? "Add provider" : "Save"}
            </Button>
          </div>
        </div>
      </form>
    </Drawer>
  );
}

function HistoryDrawer({ provider, onClose }: { provider: Provider; onClose: () => void }) {
  const refreshes = useProviderRefreshes(provider.id);
  return (
    <Drawer title={`${provider.name}: refresh history`} onClose={onClose}>
      <ErrorText error={refreshes.error} />
      {refreshes.data?.length === 0 && <Empty>No refreshes yet.</Empty>}
      <ol className="flex flex-col gap-2">
        {refreshes.data?.map((r) => (
          <li key={r.id} className="rounded-md border border-border px-3 py-2">
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <Badge tone={r.status === "ok" ? "ok" : r.status === "kept" ? "warn" : "bad"}>
                {r.status === "kept" ? "kept last good" : r.status}
              </Badge>
              <span title={formatDateTime(r.started_at)}>{relativeTime(r.started_at)}</span>
              {r.status === "ok" && (
                <span className="text-muted">
                  {r.total.toLocaleString()} streams · <span className="text-ok">+{r.added}</span> · <span className="text-live">−{r.removed}</span> ·{" "}
                  <span className="text-warn">~{r.changed}</span>
                </span>
              )}
            </div>
            {r.message && <p className="mt-1 text-xs text-warn">{r.message}</p>}
            {(r.sample.added.length > 0 || r.sample.removed.length > 0 || r.sample.changed.length > 0) && (
              <details className="mt-1 text-xs">
                <summary className="cursor-pointer text-muted">Show changes</summary>
                <SampleList label="Added" names={r.sample.added} more={r.added} />
                <SampleList label="Removed" names={r.sample.removed} more={r.removed} />
                <SampleList label="Changed" names={r.sample.changed} more={r.changed} />
              </details>
            )}
          </li>
        ))}
      </ol>
    </Drawer>
  );
}

function SampleList({ label, names, more }: { label: string; names: string[]; more: number }) {
  if (names.length === 0) return null;
  return (
    <div className="mt-1">
      <span className="text-muted">{label}: </span>
      {names.join(", ")}
      {more > names.length && <span className="text-muted"> and {more - names.length} more</span>}
    </div>
  );
}
