import { useRef, useState, type FormEvent } from "react";
import { Link } from "react-router";
import {
  useDeleteGuideSource,
  useGuideRefreshes,
  useGuideSources,
  useProviders,
  useRefreshGuideSource,
  useSaveGuideSource,
  useUploadGuide,
} from "../api/queries";
import type { GuideRefresh, GuideSource, GuideSourceInput, GuideSourceKind } from "../api/types";
import { Badge, Button, Checkbox, Drawer, Empty, ErrorText, Field, Input, PageHeader, Select } from "../components/ui";
import { formatDateTime, relativeTime } from "../lib/time";

const kindLabel: Record<GuideSourceKind, string> = {
  xmltv_url: "XMLTV URL",
  xmltv_upload: "XMLTV upload",
  provider: "Provider guide",
};

export default function GuideSourcesPage() {
  const sources = useGuideSources();
  const [editing, setEditing] = useState<GuideSource | "new" | null>(null);
  const [history, setHistory] = useState<GuideSource | null>(null);

  return (
    <section>
      <PageHeader
        title="Guide sources"
        subtitle={
          <>
            XMLTV guides to match against your channels. A failed, empty or suspiciously small guide never replaces the last good one. Review matches under{" "}
            <Link to="/guide/matching" className="text-fg underline decoration-border underline-offset-2">
              Guide matching
            </Link>
            .
          </>
        }
        actions={
          <Button variant="primary" onClick={() => setEditing("new")}>
            + Add guide
          </Button>
        }
      />
      <ErrorText error={sources.error} />
      {sources.data?.length === 0 && (
        <Empty>No guide sources yet. Add an XMLTV URL, upload a file, or use an Xtream provider&apos;s own guide.</Empty>
      )}
      <div className="grid gap-3">
        {sources.data?.map((s) => (
          <SourceRow key={s.id} s={s} onEdit={() => setEditing(s)} onHistory={() => setHistory(s)} />
        ))}
      </div>
      {editing && <SourceForm source={editing === "new" ? null : editing} onClose={() => setEditing(null)} />}
      {history && <HistoryDrawer source={history} onClose={() => setHistory(null)} />}
    </section>
  );
}

function statusBadge(s: GuideSource) {
  if (s.refreshing) return <Badge tone="warn">Importing…</Badge>;
  if (!s.enabled) return <Badge>Disabled</Badge>;
  if (s.last_error) return <Badge tone="bad">Problem</Badge>;
  if (!s.last_success_at) return <Badge>Not loaded</Badge>;
  return <Badge tone="ok">OK</Badge>;
}

function Stat({ label, value, title }: { label: string; value: string; title?: string }) {
  return (
    <div className="min-w-20" title={title}>
      <div className="text-[11px] uppercase tracking-wide text-muted">{label}</div>
      <div className="text-sm tabular-nums">{value}</div>
    </div>
  );
}

function summary(r: GuideRefresh): string {
  if (r.status !== "ok") return r.message;
  return `Imported ${r.channels.toLocaleString()} channels and ${r.programmes.toLocaleString()} programmes.`;
}

function SourceRow({ s, onEdit, onHistory }: { s: GuideSource; onEdit: () => void; onHistory: () => void }) {
  const refresh = useRefreshGuideSource();
  const upload = useUploadGuide();
  const fileRef = useRef<HTMLInputElement>(null);
  const [notice, setNotice] = useState("");

  return (
    <div className="rounded-lg border border-border bg-panel px-4 py-3">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <div className="min-w-48 flex-1">
          <div className="flex items-center gap-2">
            <span className="font-semibold">{s.name}</span>
            {statusBadge(s)}
            <Badge>{kindLabel[s.kind]}</Badge>
          </div>
          <div className="mt-0.5 text-xs text-muted">
            {s.kind === "provider" ? `from ${s.provider_name || "a deleted provider"}` : s.source_host || "uploaded file"}
            {s.time_offset_minutes !== 0 && ` · shifted ${s.time_offset_minutes > 0 ? "+" : ""}${s.time_offset_minutes} min`}
          </div>
        </div>
        <Stat label="Priority" value={String(s.priority)} />
        <Stat label="Channels" value={s.channel_count.toLocaleString()} />
        <Stat label="Programmes" value={s.programme_count.toLocaleString()} />
        <Stat label="Covers until" value={s.guide_end ? formatDateTime(s.guide_end) : "—"} />
        <Stat label="Last import" value={relativeTime(s.last_refresh_at)} title={formatDateTime(s.last_refresh_at)} />
        <div className="flex items-center gap-1.5">
          {s.kind === "xmltv_upload" ? (
            <>
              <input
                ref={fileRef}
                type="file"
                accept=".xml,.gz,.xmltv,application/xml,text/xml,application/gzip"
                className="hidden"
                onChange={(e) => {
                  const file = e.target.files?.[0];
                  e.target.value = "";
                  if (!file) return;
                  upload.mutate({ id: s.id, file }, { onSuccess: (r) => setNotice(summary(r)), onError: (err) => setNotice(err.message) });
                }}
              />
              <Button onClick={() => fileRef.current?.click()} disabled={upload.isPending}>
                {upload.isPending ? "Uploading…" : "Upload guide"}
              </Button>
            </>
          ) : (
            <Button
              onClick={() => refresh.mutate({ id: s.id }, { onError: (err) => setNotice(err.message) })}
              disabled={s.refreshing || refresh.isPending}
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
      {s.last_error && !s.refreshing && (
        <p className="mt-2 text-xs text-warn">
          {s.last_error}
          {s.last_error.includes("force") && (
            <Button variant="ghost" className="ml-2 !py-0 text-xs" onClick={() => refresh.mutate({ id: s.id, force: true })}>
              Accept anyway
            </Button>
          )}
        </p>
      )}
      {notice && <p className="mt-2 text-xs text-muted">{notice}</p>}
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

function SourceForm({ source, onClose }: { source: GuideSource | null; onClose: () => void }) {
  const save = useSaveGuideSource();
  const del = useDeleteGuideSource();
  const providers = useProviders();
  const xtream = providers.data?.filter((p) => p.kind === "xtream") ?? [];
  const isNew = source === null;
  const [kind, setKind] = useState<GuideSourceKind>(source?.kind ?? "xmltv_url");
  const [name, setName] = useState(source?.name ?? "");
  const [url, setUrl] = useState("");
  const [providerId, setProviderId] = useState<number | "">(source?.provider_id ?? "");
  const [priority, setPriority] = useState(String(source?.priority ?? 0));
  const [offset, setOffset] = useState(String(source?.time_offset_minutes ?? 0));
  const [interval, setRefreshEvery] = useState(source?.refresh_interval_minutes ?? 360);
  const [enabled, setEnabled] = useState(source?.enabled ?? true);
  const [confirmDelete, setConfirmDelete] = useState(false);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const input: GuideSourceInput = {
      name,
      enabled,
      priority: Number(priority) || 0,
      time_offset_minutes: Number(offset) || 0,
    };
    if (isNew) input.kind = kind;
    if (kind !== "xmltv_upload") input.refresh_interval_minutes = interval;
    if (kind === "xmltv_url" && (isNew || url)) input.url = url;
    if (kind === "provider" && isNew && providerId !== "") input.provider_id = providerId;
    save.mutate({ id: source?.id, input }, { onSuccess: onClose });
  };

  return (
    <Drawer title={isNew ? "Add guide source" : `Edit ${source.name}`} onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        {isNew && (
          <Field label="Type">
            <Select value={kind} onChange={(e) => setKind(e.target.value as GuideSourceKind)}>
              <option value="xmltv_url">XMLTV URL (.xml or .xml.gz)</option>
              <option value="provider">An Xtream provider&apos;s own guide</option>
              <option value="xmltv_upload">Upload an XMLTV file</option>
            </Select>
          </Field>
        )}
        <Field label="Name">
          <Input value={name} onChange={(e) => setName(e.target.value)} required maxLength={100} placeholder="My guide" />
        </Field>
        {kind === "xmltv_url" && (
          <Field label="Guide URL" hint={isNew ? "Stored encrypted. Gzip files are fine." : `Currently ${source.source_host}. Leave blank to keep.`}>
            <Input value={url} onChange={(e) => setUrl(e.target.value)} required={isNew} type="url" placeholder="https://…/guide.xml.gz" autoComplete="off" />
          </Field>
        )}
        {kind === "provider" &&
          (isNew ? (
            <Field label="Provider" hint="Uses the provider's xmltv.php with its stored credentials.">
              <Select value={providerId} onChange={(e) => setProviderId(e.target.value ? Number(e.target.value) : "")} required>
                <option value="">Choose…</option>
                {xtream.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </Select>
            </Field>
          ) : (
            <p className="text-sm text-muted">Guide of {source.provider_name || "a deleted provider"}.</p>
          ))}
        {kind === "xmltv_upload" && isNew && (
          <p className="text-sm text-muted">After saving, use “Upload guide” on the source to load your file. Upload it again to update.</p>
        )}
        <div className="grid grid-cols-2 gap-3">
          <Field label="Priority" hint="Lower wins when two guides have the same channel.">
            <Input value={priority} onChange={(e) => setPriority(e.target.value)} type="number" min={0} max={1000} />
          </Field>
          {kind !== "xmltv_upload" && (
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
        <Field label="Time offset (minutes)" hint="Only if every listing is off by the same amount, e.g. -60 when shows appear an hour late.">
          <Input value={offset} onChange={(e) => setOffset(e.target.value)} type="number" min={-1440} max={1440} step={15} />
        </Field>
        <Checkbox label="Enabled" checked={enabled} onChange={setEnabled} />
        <ErrorText error={save.error ?? del.error} />
        <div className="flex items-center justify-between gap-2 pt-2">
          <div>
            {!isNew &&
              (confirmDelete ? (
                <Button variant="danger" onClick={() => del.mutate(source.id, { onSuccess: onClose })}>
                  Delete guide and its listings?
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
              {save.isPending ? "Saving…" : isNew ? "Add guide" : "Save"}
            </Button>
          </div>
        </div>
      </form>
    </Drawer>
  );
}

function HistoryDrawer({ source, onClose }: { source: GuideSource; onClose: () => void }) {
  const refreshes = useGuideRefreshes(source.id);
  return (
    <Drawer title={`${source.name}: import history`} onClose={onClose}>
      <ErrorText error={refreshes.error} />
      {refreshes.data?.length === 0 && <Empty>No imports yet.</Empty>}
      <ol className="flex flex-col gap-2">
        {refreshes.data?.map((r) => (
          <li key={r.id} className="rounded-md border border-border px-3 py-2">
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <Badge tone={r.status === "ok" ? "ok" : r.status === "kept" ? "warn" : "bad"}>{r.status === "kept" ? "kept last good" : r.status}</Badge>
              <span title={formatDateTime(r.started_at)}>{relativeTime(r.started_at)}</span>
              {r.status === "ok" && (
                <span className="text-muted">
                  {r.channels.toLocaleString()} channels · {r.programmes.toLocaleString()} programmes
                  {r.skipped > 0 && ` · ${r.skipped.toLocaleString()} skipped`}
                </span>
              )}
            </div>
            {r.message && <p className="mt-1 text-xs text-warn">{r.message}</p>}
          </li>
        ))}
      </ol>
    </Drawer>
  );
}
