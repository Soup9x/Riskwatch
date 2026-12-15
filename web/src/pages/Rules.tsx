import { useState, type FormEvent } from "react";
import {
  useApplyRules,
  useChannelGroups,
  useDeleteRule,
  useProviderGroups,
  useProviders,
  useRulePreview,
  useSaveRule,
  useSyncRules,
} from "../api/queries";
import type { SyncRule, SyncRuleInput } from "../api/types";
import { Badge, Button, Checkbox, Drawer, Empty, ErrorText, Field, Input, PageHeader, Select } from "../components/ui";
import { useDebounced } from "../lib/useDebounced";

const stripPresets = [
  { label: "Country prefix (US: , UK | )", re: String.raw`^[A-Z]{2,3}\s*[:|\-]\s*` },
  { label: "Quality tags (HD, FHD, 4K…)", re: String.raw`\s*[\[(]?\b(F?HD|UHD|4K|SD|HEVC|H\.?265)\b[\])]?` },
];

export default function RulesPage() {
  const rules = useSyncRules();
  const providers = useProviders();
  const apply = useApplyRules();
  const [editing, setEditing] = useState<SyncRule | "new" | null>(null);
  const providerName = (id: number | null) => (id === null ? "All providers" : (providers.data?.find((p) => p.id === id)?.name ?? `#${id}`));

  return (
    <section>
      <PageHeader
        title="Sync rules"
        subtitle="Rules turn provider streams into channels and run after every refresh. They only add: your renames, numbers, removed streams and deleted channels are kept."
        actions={
          <>
            <Button onClick={() => apply.mutate()} disabled={apply.isPending}>
              Run rules now
            </Button>
            <Button variant="primary" onClick={() => setEditing("new")}>
              + New rule
            </Button>
          </>
        }
      />
      {apply.data && (
        <p className="mb-3 text-sm text-muted">
          Created {apply.data.channels_created} channels and linked {apply.data.streams_linked} streams.
        </p>
      )}
      <ErrorText error={rules.error ?? apply.error} />
      {rules.data?.length === 0 && <Empty>No rules yet. A rule like “group matches sports” builds your channel list from a provider automatically.</Empty>}
      <div className="grid gap-2">
        {rules.data?.map((r) => (
          <button
            type="button"
            key={r.id}
            onClick={() => setEditing(r)}
            className={`flex flex-wrap items-center gap-3 rounded-lg border border-border bg-panel px-4 py-2.5 text-left hover:bg-panel-hover ${r.enabled ? "" : "opacity-60"}`}
          >
            <span className="font-semibold">{r.name}</span>
            {!r.enabled && <Badge>disabled</Badge>}
            {r.merge_by_name && <Badge tone="warn">merges by name</Badge>}
            <span className="text-sm text-muted">{providerName(r.provider_id)}</span>
            <span className="font-mono text-xs text-muted">
              {[r.group_include && `group ~ ${r.group_include}`, r.name_include && `name ~ ${r.name_include}`].filter(Boolean).join(" · ") || "all streams"}
            </span>
            <span className="ml-auto text-sm tabular-nums text-muted">{r.channel_count} channels</span>
          </button>
        ))}
      </div>
      {editing && <RuleDrawer rule={editing === "new" ? null : editing} onClose={() => setEditing(null)} />}
    </section>
  );
}

function RuleDrawer({ rule, onClose }: { rule: SyncRule | null; onClose: () => void }) {
  const save = useSaveRule();
  const del = useDeleteRule();
  const providers = useProviders();
  const groups = useChannelGroups();
  const [f, setF] = useState<Required<Omit<SyncRuleInput, "sort_order">>>({
    name: rule?.name ?? "",
    enabled: rule?.enabled ?? true,
    provider_id: rule?.provider_id ?? 0,
    group_include: rule?.group_include ?? "",
    group_exclude: rule?.group_exclude ?? "",
    name_include: rule?.name_include ?? "",
    name_exclude: rule?.name_exclude ?? "",
    name_strip: rule?.name_strip ?? "",
    group_mode: (rule?.group_mode ?? "source") as "none" | "fixed" | "source",
    target_group_id: rule?.target_group_id ?? 0,
    number_start: rule?.number_start ?? 0,
    merge_by_name: rule?.merge_by_name ?? false,
  });
  const set = <K extends keyof typeof f>(k: K, v: (typeof f)[K]) => setF({ ...f, [k]: v });
  const [confirmDelete, setConfirmDelete] = useState(false);
  const providerGroups = useProviderGroups(f.provider_id || null);

  const previewInput = useDebounced({ ...f, name: f.name || "preview", rule_id: rule?.id });
  const preview = useRulePreview(previewInput, true);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate({ id: rule?.id, input: f }, { onSuccess: onClose });
  };

  const addGroup = (g: string) => {
    const esc = "^" + g.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + "$";
    set("group_include", f.group_include ? `${f.group_include}|${esc}` : esc);
  };

  return (
    <Drawer title={rule ? `Rule: ${rule.name}` : "New sync rule"} onClose={onClose} wide>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <div className="grid grid-cols-2 gap-3">
          <Field label="Name">
            <Input value={f.name} onChange={(e) => set("name", e.target.value)} required maxLength={100} placeholder="US sports" />
          </Field>
          <Field label="Provider">
            <Select value={f.provider_id} onChange={(e) => set("provider_id", Number(e.target.value))}>
              <option value={0}>All providers</option>
              {providers.data?.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </Select>
          </Field>
        </div>
        <p className="-mt-2 text-xs text-muted">Patterns are case-insensitive regular expressions. Leave a box empty to skip it.</p>
        <div className="grid grid-cols-2 gap-3">
          <Field label="Group matches">
            <Input value={f.group_include} onChange={(e) => set("group_include", e.target.value)} placeholder="sports|nba" className="font-mono" />
          </Field>
          <Field label="Group does not match">
            <Input value={f.group_exclude} onChange={(e) => set("group_exclude", e.target.value)} placeholder="adult|xxx" className="font-mono" />
          </Field>
          <Field label="Name matches">
            <Input value={f.name_include} onChange={(e) => set("name_include", e.target.value)} placeholder="espn|fox" className="font-mono" />
          </Field>
          <Field label="Name does not match">
            <Input value={f.name_exclude} onChange={(e) => set("name_exclude", e.target.value)} placeholder="\bSD\b" className="font-mono" />
          </Field>
        </div>
        {providerGroups.data && providerGroups.data.length > 0 && (
          <details className="text-sm">
            <summary className="cursor-pointer text-muted">Pick from this provider's {providerGroups.data.length} groups</summary>
            <div className="mt-2 flex max-h-40 flex-wrap gap-1 overflow-y-auto">
              {providerGroups.data.map((g) => (
                <button type="button" key={g.name} onClick={() => addGroup(g.name)} className="rounded bg-panel-hover px-1.5 py-0.5 text-xs hover:bg-border">
                  {g.name || "(no group)"} <span className="text-muted">{g.count}</span>
                </button>
              ))}
            </div>
          </details>
        )}
        <Field
          label="Clean up channel names (optional)"
          hint="Text matching this pattern is removed from the provider's name. Leave empty to keep provider names exactly as they are."
        >
          <Input value={f.name_strip} onChange={(e) => set("name_strip", e.target.value)} className="font-mono" />
          <div className="flex flex-wrap gap-1">
            {stripPresets.map((p) => (
              <button
                type="button"
                key={p.label}
                className="rounded bg-panel-hover px-1.5 py-0.5 text-xs text-muted hover:text-fg"
                onClick={() => set("name_strip", f.name_strip ? `${f.name_strip}|${p.re}` : p.re)}
              >
                + {p.label}
              </button>
            ))}
          </div>
        </Field>
        <div className="grid grid-cols-3 gap-3">
          <Field label="Put channels in">
            <Select value={f.group_mode} onChange={(e) => set("group_mode", e.target.value as typeof f.group_mode)}>
              <option value="source">Same group as provider</option>
              <option value="fixed">One group…</option>
              <option value="none">No group</option>
            </Select>
          </Field>
          {f.group_mode === "fixed" && (
            <Field label="Group">
              <Select value={f.target_group_id} onChange={(e) => set("target_group_id", Number(e.target.value))} required>
                <option value={0}>Choose…</option>
                {groups.data?.map((g) => (
                  <option key={g.id} value={g.id}>
                    {g.name}
                  </option>
                ))}
              </Select>
            </Field>
          )}
          <Field label="Numbers start at">
            <Input value={f.number_start || ""} onChange={(e) => set("number_start", Number(e.target.value) || 0)} type="number" min={0} placeholder="lowest free" />
          </Field>
        </div>
        <div className="flex flex-col gap-1">
          <Checkbox label="Merge streams with the same cleaned name into one channel" checked={f.merge_by_name} onChange={(v) => set("merge_by_name", v)} />
          <p className="pl-6 text-xs text-muted">
            Off: one channel per provider stream, named as the provider names it. On: “US: ESPN HD” and “ESPN FHD” become one channel with both streams for failover.
          </p>
          <Checkbox label="Enabled" checked={f.enabled} onChange={(v) => set("enabled", v)} />
        </div>

        <Preview preview={preview.data} error={preview.error} loading={preview.isFetching} />

        <ErrorText error={save.error ?? del.error} />
        <div className="flex items-center justify-between">
          <div>
            {rule &&
              (confirmDelete ? (
                <Button variant="danger" onClick={() => del.mutate(rule.id, { onSuccess: onClose })}>
                  Delete rule? Its channels are kept.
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
              {rule ? "Save and run" : "Create and run"}
            </Button>
          </div>
        </div>
      </form>
    </Drawer>
  );
}

function Preview({ preview, error, loading }: { preview?: import("../api/types").RulePreview; error: unknown; loading: boolean }) {
  return (
    <div className="rounded-lg border border-border bg-surface p-3">
      <div className="mb-2 flex items-center justify-between text-xs uppercase tracking-wide text-muted">
        <span>Preview</span>
        {loading && <span>updating…</span>}
      </div>
      {error ? (
        <ErrorText error={error} />
      ) : !preview ? (
        <p className="text-sm text-muted">…</p>
      ) : (
        <>
          <p className="mb-2 text-sm">
            {preview.matched_streams.toLocaleString()} streams → <strong>{preview.channel_count.toLocaleString()} channels</strong>
          </p>
          <ul className="max-h-64 overflow-y-auto text-sm">
            {preview.channels.map((c, i) => (
              <li key={i} className="flex items-baseline gap-2 border-t border-border/50 py-1">
                <span className="font-medium">{c.name}</span>
                {c.exists && <Badge>exists</Badge>}
                {c.stream_count > 1 && <Badge tone="ok">{c.stream_count} streams</Badge>}
                {c.stream_names.some((n) => n !== c.name) && <span className="truncate text-xs text-muted">from {c.stream_names.join(", ")}</span>}
              </li>
            ))}
          </ul>
          {preview.channel_count > preview.channels.length && (
            <p className="mt-1 text-xs text-muted">and {preview.channel_count - preview.channels.length} more</p>
          )}
        </>
      )}
    </div>
  );
}
