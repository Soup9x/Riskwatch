import { useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router";
import {
  useGuideChannels,
  useGuideMappings,
  useGuideSettings,
  useGuideSuggestions,
  useRunGuideMatch,
  useSaveGuideSettings,
  useSetChannelGuide,
  type GuideMappingQuery,
} from "../api/queries";
import type { GuideChannel, GuideMapping, GuideMappingInput, GuideSettings } from "../api/types";
import { Badge, Button, Card, Checkbox, Drawer, Empty, ErrorText, Field, Highlight, Input, Logo, PageHeader, Select } from "../components/ui";
import { confidenceTone, percent } from "../lib/guide";
import { useDebounced } from "../lib/useDebounced";

const PAGE = 100;

type Status = NonNullable<GuideMappingQuery["status"]> | "all";

const tabs: { key: Status; label: string; summary: keyof SummaryCounts }[] = [
  { key: "all", label: "All", summary: "total" },
  { key: "review", label: "Needs review", summary: "review" },
  { key: "unmatched", label: "Unmatched", summary: "unmatched" },
  { key: "matched", label: "Auto-matched", summary: "matched" },
  { key: "manual", label: "Manual", summary: "manual" },
  { key: "dummy", label: "Placeholder", summary: "dummy" },
  { key: "none", label: "No guide", summary: "none" },
];

type SummaryCounts = { total: number; matched: number; review: number; unmatched: number; manual: number; dummy: number; none: number };

export default function GuideMatchingPage() {
  const [params, setParams] = useSearchParams();
  const status = (params.get("status") as Status | null) ?? "all";
  const [q, setQ] = useState(params.get("q") ?? "");
  const query = useDebounced(q);
  const [offset, setOffset] = useState(0);
  const [open, setOpen] = useState<GuideMapping | null>(null);
  const [showSettings, setShowSettings] = useState(false);
  const match = useRunGuideMatch();

  const mappings = useGuideMappings({ status: status === "all" ? undefined : status, q: query || undefined, limit: PAGE, offset });
  const items = mappings.data?.items ?? [];
  const total = mappings.data?.total ?? 0;
  const sum = mappings.data?.summary;

  const setStatus = (s: Status) => {
    setOffset(0);
    const next = new URLSearchParams(params);
    if (s === "all") next.delete("status");
    else next.set("status", s);
    setParams(next, { replace: true });
  };

  return (
    <section>
      <PageHeader
        title="Guide matching"
        subtitle={
          <>
            Each channel is matched to a guide channel by tvg-id first, then by name, with a confidence score. Your manual choices are never
            overwritten. Guides come from{" "}
            <Link to="/guide/sources" className="text-fg underline decoration-border underline-offset-2">
              Guide sources
            </Link>
            .
          </>
        }
        actions={
          <>
            <Button variant="ghost" onClick={() => setShowSettings((v) => !v)}>
              Settings
            </Button>
            <Button onClick={() => match.mutate()} disabled={match.isPending}>
              {match.isPending ? "Matching…" : "Re-match now"}
            </Button>
          </>
        }
      />
      {showSettings && <SettingsCard />}
      {match.data && (
        <p className="mb-3 text-xs text-muted">
          Matched {match.data.matched}, unmatched {match.data.unmatched}, {match.data.changed} changed. {match.data.manual} set by you were left alone.
        </p>
      )}
      <ErrorText error={match.error ?? mappings.error} />
      <div className="mb-3 flex flex-wrap gap-1">
        {tabs.map((t) => (
          <button
            key={t.key}
            type="button"
            onClick={() => setStatus(t.key)}
            className={`rounded-md px-2.5 py-1 text-sm ${status === t.key ? "bg-panel-hover text-fg" : "text-muted hover:bg-panel-hover hover:text-fg"}`}
          >
            {t.label}
            {sum && <span className="ml-1.5 text-xs tabular-nums text-muted">{sum[t.summary].toLocaleString()}</span>}
          </button>
        ))}
      </div>
      <Input
        type="search"
        value={q}
        onChange={(e) => {
          setQ(e.target.value);
          setOffset(0);
        }}
        placeholder="Search channels or guide names"
        className="mb-3 w-full"
      />
      {items.length === 0 && !mappings.isPending ? (
        <Empty>{query || status !== "all" ? "Nothing here." : "No channels yet."}</Empty>
      ) : (
        <div className="overflow-hidden rounded-lg border border-border">
          <table className="w-full text-sm">
            <thead className="bg-panel text-left text-[11px] uppercase tracking-wide text-muted">
              <tr>
                <th className="w-16 px-3 py-2">#</th>
                <th className="px-2 py-2">Channel</th>
                <th className="px-2 py-2">Guide channel</th>
                <th className="px-2 py-2">Confidence</th>
                <th className="px-2 py-2">Shows</th>
                <th className="px-2 py-2" />
              </tr>
            </thead>
            <tbody>
              {items.map((m) => (
                <MappingRow key={m.channel_id} m={m} query={query} onOpen={() => setOpen(m)} />
              ))}
            </tbody>
          </table>
        </div>
      )}
      {total > PAGE && (
        <div className="mt-3 flex items-center gap-2 text-sm text-muted">
          <Button disabled={offset === 0} onClick={() => setOffset(Math.max(0, offset - PAGE))}>
            ← Prev
          </Button>
          {offset + 1}–{Math.min(offset + PAGE, total)} of {total.toLocaleString()}
          <Button disabled={offset + PAGE >= total} onClick={() => setOffset(offset + PAGE)}>
            Next →
          </Button>
        </div>
      )}
      {open && <MappingDrawer initial={open} onClose={() => setOpen(null)} />}
    </section>
  );
}

const effectiveLabel = { guide: "Guide", dummy: "Placeholder", none: "Nothing", event: "Event" } as const;

function MappingRow({ m, query, onOpen }: { m: GuideMapping; query: string; onOpen: () => void }) {
  const gc = m.guide_channel;
  return (
    <tr className={`cursor-pointer border-t border-border hover:bg-panel-hover ${m.enabled ? "" : "opacity-50"}`} onClick={onOpen}>
      <td className="px-3 py-1.5 tabular-nums text-muted">{m.number ?? "—"}</td>
      <td className="px-2 py-1.5">
        <div className="flex items-center gap-2">
          <Logo src={m.logo_url} name={m.channel_name} />
          <span className="font-medium">
            <Highlight text={m.channel_name} query={query} />
          </span>
        </div>
      </td>
      <td className="px-2 py-1.5">
        {gc ? (
          <div className={gc.removed ? "text-live" : ""} title={gc.removed ? "The guide no longer lists this channel" : gc.xmltv_id}>
            <Highlight text={gc.name} query={query} />
            <span className="ml-1.5 text-xs text-muted">{gc.source_name}</span>
          </div>
        ) : (
          <span className="text-muted" title={m.reason}>
            —
          </span>
        )}
      </td>
      <td className="px-2 py-1.5">
        {m.mode === "manual" ? (
          <Badge>manual</Badge>
        ) : m.mode === "auto" && gc ? (
          <Badge tone={confidenceTone(m.confidence)} title={m.reason}>
            {percent(m.confidence)}
          </Badge>
        ) : m.mode === "auto" && m.confidence > 0 ? (
          <span className="text-xs text-muted" title={m.reason}>
            best {percent(m.confidence)}
          </span>
        ) : null}
      </td>
      <td className="px-2 py-1.5">
        <Badge tone={m.effective === "guide" ? "ok" : m.effective === "dummy" ? "muted" : "warn"}>{effectiveLabel[m.effective]}</Badge>
        {m.shift_minutes !== 0 && <span className="ml-1 text-xs text-muted">{m.shift_minutes > 0 ? `+${m.shift_minutes}` : m.shift_minutes} min</span>}
      </td>
      <td className="px-2 py-1.5 text-right text-muted">›</td>
    </tr>
  );
}

function MappingDrawer({ initial, onClose }: { initial: GuideMapping; onClose: () => void }) {
  const [m, setM] = useState(initial);
  const set = useSetChannelGuide();
  const suggestions = useGuideSuggestions(m.channel_id);
  const [q, setQ] = useState("");
  const query = useDebounced(q);
  const search = useGuideChannels({ q: query, limit: 20 }, query.trim() !== "");
  const [shift, setShift] = useState(String(m.shift_minutes));

  const apply = (input: GuideMappingInput) =>
    set.mutate({ id: m.channel_id, input: { shift_minutes: Number(shift) || 0, ...input } }, { onSuccess: (next) => setM(next) });
  const use = (gc: GuideChannel) => apply({ mode: "manual", guide_channel_id: gc.id });

  const modeButton = (mode: "auto" | "dummy" | "none", label: string, hint: string) => (
    <Button variant={m.mode === mode ? "primary" : "default"} onClick={() => apply({ mode })} disabled={set.isPending} title={hint}>
      {label}
    </Button>
  );

  return (
    <Drawer title={`Guide for ${m.channel_name}`} onClose={onClose} wide>
      <div className="flex flex-col gap-5 text-sm">
        <Card title="Current">
          <div className="flex flex-col gap-1.5">
            <div className="flex flex-wrap items-center gap-2">
              <Badge>{m.mode}</Badge>
              {m.guide_channel ? (
                <>
                  <span className="font-medium">{m.guide_channel.name}</span>
                  <span className="text-xs text-muted">
                    {m.guide_channel.xmltv_id} · {m.guide_channel.source_name} · {m.guide_channel.programme_count.toLocaleString()} programmes
                  </span>
                  {m.guide_channel.removed && <Badge tone="bad">no longer in the guide</Badge>}
                </>
              ) : (
                <span className="text-muted">No guide channel</span>
              )}
            </div>
            {m.reason && <p className="text-xs text-muted">{m.reason}</p>}
            <p className="text-xs text-muted">
              Shows: <span className="text-fg">{effectiveLabel[m.effective]}</span>
              {m.effective === "dummy" && " (placeholder blocks named after the channel)"}
            </p>
          </div>
          <div className="mt-3 flex flex-wrap gap-2">
            {modeButton("auto", "Auto", "Let Riskwatch pick the best match and keep it current")}
            {modeButton("dummy", "Placeholder", "Always show placeholder blocks named after the channel")}
            {modeButton("none", "No guide", "Show no guide data at all")}
          </div>
          <div className="mt-3 flex items-end gap-2">
            <Field label="Shift (minutes)" hint="For a +1 channel, or when this channel runs at a different time than its guide.">
              <Input value={shift} onChange={(e) => setShift(e.target.value)} type="number" min={-1440} max={1440} step={15} className="w-32" />
            </Field>
            <Button
              onClick={() =>
                apply(m.mode === "manual" && m.guide_channel ? { mode: "manual", guide_channel_id: m.guide_channel.id } : { mode: m.mode })
              }
              disabled={set.isPending || Number(shift) === m.shift_minutes}
            >
              Save shift
            </Button>
          </div>
          <ErrorText error={set.error} />
        </Card>

        <div>
          <h3 className="mb-2 text-xs font-medium uppercase tracking-wide text-muted">Suggestions</h3>
          <ErrorText error={suggestions.error} />
          {suggestions.data?.length === 0 && <Empty>No similar guide channels. Search below.</Empty>}
          <ul className="flex flex-col gap-1.5">
            {suggestions.data?.map((s) => (
              <GuideChannelItem
                key={s.guide_channel.id}
                gc={s.guide_channel}
                current={m.guide_channel?.id === s.guide_channel.id}
                onUse={() => use(s.guide_channel)}
                extra={
                  <>
                    <Badge tone={confidenceTone(s.confidence)}>{percent(s.confidence)}</Badge>
                    <span className="text-xs text-muted">{s.reason}</span>
                  </>
                }
              />
            ))}
          </ul>
        </div>

        <div>
          <h3 className="mb-2 text-xs font-medium uppercase tracking-wide text-muted">Search all guide channels</h3>
          <Input type="search" value={q} onChange={(e) => setQ(e.target.value)} placeholder="e.g. espn or sky sports" className="mb-2 w-full" />
          <ErrorText error={search.error} />
          {query && search.data?.items.length === 0 && <Empty>No guide channels match.</Empty>}
          <ul className="flex flex-col gap-1.5">
            {search.data?.items.map((gc) => (
              <GuideChannelItem key={gc.id} gc={gc} current={m.guide_channel?.id === gc.id} onUse={() => use(gc)} query={query} />
            ))}
          </ul>
        </div>
      </div>
    </Drawer>
  );
}

function GuideChannelItem({
  gc,
  current,
  onUse,
  extra,
  query = "",
}: {
  gc: GuideChannel;
  current: boolean;
  onUse: () => void;
  extra?: ReactNode;
  query?: string;
}) {
  return (
    <li className="flex items-center gap-3 rounded-md border border-border px-3 py-2">
      <Logo src={gc.icon_url} name={gc.name} />
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-medium">
            <Highlight text={gc.name} query={query} />
          </span>
          {extra}
        </div>
        <div className="truncate text-xs text-muted">
          {gc.xmltv_id} · {gc.source_name} · {gc.programme_count.toLocaleString()} programmes
          {gc.alt_names.length > 0 && ` · also “${gc.alt_names.join("”, “")}”`}
        </div>
      </div>
      {current ? <Badge tone="ok">in use</Badge> : <Button onClick={onUse}>Use</Button>}
    </li>
  );
}

function SettingsCard() {
  const settings = useGuideSettings();
  const save = useSaveGuideSettings();
  const s = settings.data;
  if (!s) return <ErrorText error={settings.error} />;
  return (
    <Card title="Matching settings" className="mb-4">
      <div className="flex flex-wrap items-end gap-6">
        <Field label="Auto-match threshold" hint="Matches below this confidence are left unmatched for you to review.">
          <Select value={s.match_threshold.toFixed(2)} onChange={(e) => save.mutate({ match_threshold: Number(e.target.value) })}>
            {[0.6, 0.65, 0.7, 0.75, 0.8, 0.85, 0.9, 0.95, 1].map((v) => (
              <option key={v} value={v.toFixed(2)}>
                {percent(v)}
                {v === 0.75 ? " (default)" : v === 1 ? " (tvg-id only)" : ""}
              </option>
            ))}
          </Select>
        </Field>
        <div className="flex flex-col gap-2">
          <Checkbox
            label="Show placeholder blocks for channels without a guide"
            checked={s.dummy_unmatched}
            onChange={(v) => save.mutate({ dummy_unmatched: v })}
          />
          <Field label="Placeholder block length">
            <Select value={s.dummy_minutes} onChange={(e) => save.mutate({ dummy_minutes: Number(e.target.value) as GuideSettings["dummy_minutes"] })}>
              {[30, 60, 90, 120, 180, 240, 360].map((v) => (
                <option key={v} value={v}>
                  {v < 60 ? `${v} min` : `${v / 60} h`}
                </option>
              ))}
            </Select>
          </Field>
        </div>
      </div>
      <ErrorText error={save.error} />
    </Card>
  );
}
