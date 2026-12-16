import { useState } from "react";
import { useProviders, useResetStreamHealth, useStreamHealth } from "../api/queries";
import type { StreamHealth } from "../api/types";
import { HealthBadge } from "../components/HealthBadge";
import { Button, Empty, ErrorText, PageHeader, Select } from "../components/ui";
import { healthDetail, problemLabel } from "../lib/health";
import { relativeTime } from "../lib/time";

const PAGE = 100;

export default function StreamHealthPage() {
  const [providerId, setProviderId] = useState(0);
  const [sort, setSort] = useState<"worst" | "best">("worst");
  const [offset, setOffset] = useState(0);
  const providers = useProviders();
  const list = useStreamHealth({ provider_id: providerId || undefined, sort, limit: PAGE, offset });
  const items = list.data?.items ?? [];
  const total = list.data?.total ?? 0;
  return (
    <section>
      <PageHeader
        title="Stream health"
        subtitle="How reliably each provider stream has played: failed starts, stalls, drops and time to start. Recent days count most. Channels try the most reliable streams first unless set to their listed order."
        actions={
          <>
            <Select value={providerId} onChange={(e) => (setProviderId(Number(e.target.value)), setOffset(0))} aria-label="Provider">
              <option value={0}>All providers</option>
              {providers.data?.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </Select>
            <Select value={sort} onChange={(e) => (setSort(e.target.value as "worst" | "best"), setOffset(0))} aria-label="Sort">
              <option value="worst">Least reliable first</option>
              <option value="best">Most reliable first</option>
            </Select>
          </>
        }
      />
      <ErrorText error={list.error} />
      {items.length === 0 && !list.isPending ? (
        <Empty>No stream has played yet. Scores appear here once people watch.</Empty>
      ) : (
        <div className="overflow-hidden rounded-lg border border-border">
          <table className="w-full text-sm">
            <thead className="bg-panel text-left text-[11px] uppercase tracking-wide text-muted">
              <tr>
                <th className="w-16 px-3 py-2">Score</th>
                <th className="px-2 py-2">Stream</th>
                <th className="px-2 py-2">Recent problems</th>
                <th className="px-2 py-2">Last problem</th>
                <th className="px-2 py-2">Last played</th>
                <th className="px-2 py-2" />
              </tr>
            </thead>
            <tbody>
              {items.map((s) => (
                <Row key={s.stream_id} s={s} />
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
    </section>
  );
}

function Row({ s }: { s: StreamHealth }) {
  const reset = useResetStreamHealth();
  const h = s.health;
  return (
    <tr className="border-t border-border align-top">
      <td className="px-3 py-2">
        <HealthBadge score={h} />
      </td>
      <td className="px-2 py-2">
        <div className="truncate">{s.stream_name}</div>
        <div className="truncate text-xs text-muted">
          {s.provider_name} · {s.group_title || "no group"}
          {s.channels > 0 ? ` · in ${s.channels} channel${s.channels > 1 ? "s" : ""}` : " · not in a channel"}
          {s.removed && " · no longer listed"}
        </div>
      </td>
      <td className="px-2 py-2 text-muted">{healthDetail(h)}</td>
      <td className="px-2 py-2 text-muted">{h.last_problem ? `${problemLabel(h.last_problem)}, ${relativeTime(h.last_problem_at)}` : "—"}</td>
      <td className="px-2 py-2 text-muted">{relativeTime(h.last_played_at)}</td>
      <td className="px-2 py-2 text-right">
        <Button variant="ghost" disabled={reset.isPending} onClick={() => reset.mutate(s.stream_id)} title="Forget this stream's history, for example after the provider fixed it">
          Reset
        </Button>
      </td>
    </tr>
  );
}
