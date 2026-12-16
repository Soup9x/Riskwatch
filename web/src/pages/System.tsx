import type { ReactNode } from "react";
import { Link } from "react-router";
import { useHealth, useSystemInfo } from "../api/queries";
import { TranscodeSettings } from "../components/TranscodeSettings";
import { formatDuration, shortCommit } from "../lib/format";

export default function SystemPage() {
  const info = useSystemInfo();
  const health = useHealth();

  return (
    <section>
      <h1 className="font-display text-2xl font-bold tracking-tight text-strong">System</h1>
      <div className="mt-4 grid gap-4 md:grid-cols-2">
        <Card title="Build">
          {info.isPending && <p className="text-muted">Loading…</p>}
          {info.isError && <p className="text-warn">Could not load system info.</p>}
          {info.data && (
            <Rows
              rows={[
                ["Version", info.data.version],
                ["Commit", shortCommit(info.data.commit)],
                ["Built", info.data.build_date || "unknown"],
                ["Go", info.data.go_version],
                ["Uptime", formatDuration(info.data.uptime_seconds)],
              ]}
            />
          )}
          <Link to="/system/updates" className="mt-3 inline-block text-sm text-accent-fg hover:underline">
            Check for updates →
          </Link>
        </Card>
        <Card title="Health">
          {health.isPending && <p className="text-muted">Checking…</p>}
          {health.isError && <p className="text-warn">Server unreachable.</p>}
          {health.data && (
            <Rows
              rows={[
                ["Status", health.data.status],
                ...Object.entries(health.data.checks).map(([k, v]) => [k, v] as [string, string]),
              ]}
            />
          )}
        </Card>
        <Card title="Transcoding (FFmpeg)" className="md:col-span-2">
          <TranscodeSettings />
        </Card>
      </div>
    </section>
  );
}

function Card({ title, children, className = "" }: { title: string; children: ReactNode; className?: string }) {
  return (
    <div className={`rounded-2xl border border-border bg-panel p-4 ${className}`}>
      <h2 className="mb-3 text-xs font-medium uppercase tracking-wide text-muted">{title}</h2>
      <div className="text-sm">{children}</div>
    </div>
  );
}

function Rows({ rows }: { rows: [string, string][] }) {
  return (
    <dl className="grid grid-cols-[8rem_1fr] gap-y-1.5">
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-muted capitalize">{k}</dt>
          <dd className="font-mono text-xs leading-5">{v}</dd>
        </div>
      ))}
    </dl>
  );
}
