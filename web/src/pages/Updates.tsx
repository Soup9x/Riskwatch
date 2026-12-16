import { useEffect, useRef, useState, type ReactNode } from "react";
import { useCheckForUpdates, useStartUpdate, useUpdateLog, useUpdateStatus } from "../api/queries";
import type { UpdateChange, UpdateRun, UpdateStatus } from "../api/types";
import { Badge, Button, Card, Empty, ErrorText, Modal, PageHeader } from "../components/ui";
import { shortCommit } from "../lib/format";
import { formatDateTime, relativeTime } from "../lib/time";
import { active, stateLabel, updateStep, updateSteps } from "../lib/updates";

export default function UpdatesPage() {
  const [following, setFollowing] = useState(false);
  const status = useUpdateStatus(following);
  const st = status.data;
  const run = st?.update;
  const running = active(run?.state);
  // The commit this page was loaded with: once the server runs another one,
  // the page offers a reload to pick up the new interface.
  const [loadedCommit, setLoadedCommit] = useState<string | null>(null);
  if (st && loadedCommit === null) setLoadedCommit(st.running.commit);
  const newBuild = !!st && !!loadedCommit && st.running.commit !== loadedCommit;

  // Keep polling fast for a while after an update finishes, until the
  // restarted server answers with its new build.
  if (running && !following) setFollowing(true);
  useEffect(() => {
    if (!following || running) return;
    const t = setTimeout(() => setFollowing(false), 30_000);
    return () => clearTimeout(t);
  }, [following, running]);

  const [confirm, setConfirm] = useState(false);
  const check = useCheckForUpdates();
  const start = useStartUpdate();

  return (
    <section>
      <PageHeader
        title="Updates"
        subtitle="See what's new on the branch this server follows and update with one click. The database is backed up first, and a version that doesn't start is rolled back."
        actions={
          st?.available && (
            <>
              <Button onClick={() => check.mutate()} disabled={check.isPending || st.check?.pending || running}>
                {st.check?.pending ? "Checking…" : "Check now"}
              </Button>
              <Button variant="primary" onClick={() => setConfirm(true)} disabled={running || start.isPending}>
                Update now
              </Button>
            </>
          )
        }
      />
      {status.isPending && <p className="text-muted">Loading…</p>}
      {status.isError && !st && <ErrorText error={status.error} />}
      <ErrorText error={check.error ?? start.error} />

      {newBuild && (
        <div className="mb-4 flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-accent-line bg-accent-soft px-5 py-3">
          <p className="text-sm text-strong">
            Riskwatch restarted on <span className="font-mono">{shortCommit(st.running.commit)}</span>. Reload to load the new version of this page.
          </p>
          <Button variant="primary" onClick={() => window.location.reload()}>
            Reload
          </Button>
        </div>
      )}

      {st && (
        <div className="grid gap-4 lg:grid-cols-2">
          <VersionCard st={st} />
          {st.available ? <AvailableCard st={st} /> : <SetupCard problem={st.problem} />}
          {run && <RunCard key={run.id} run={run} repoURL={st.host?.repo_url} reconnecting={running && status.isError} />}
          {st.available && <ChangelogCard st={st} />}
        </div>
      )}

      {confirm && st && (
        <ConfirmUpdate
          st={st}
          pending={start.isPending}
          onCancel={() => setConfirm(false)}
          onConfirm={() =>
            start.mutate(undefined, {
              onSuccess: () => {
                setConfirm(false);
                setFollowing(true);
              },
            })
          }
        />
      )}
    </section>
  );
}

function Rows({ rows }: { rows: [string, ReactNode][] }) {
  return (
    <dl className="grid grid-cols-[9rem_1fr] gap-y-1.5 text-sm">
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-muted">{k}</dt>
          <dd className="min-w-0 break-words">{v}</dd>
        </div>
      ))}
    </dl>
  );
}

function CommitLink({ sha, repoURL }: { sha?: string; repoURL?: string }) {
  if (!sha) return <span className="text-muted">unknown</span>;
  const label = <span className="font-mono text-xs">{shortCommit(sha)}</span>;
  return repoURL ? (
    <a href={`${repoURL}/commit/${sha}`} target="_blank" rel="noreferrer" className="text-accent-fg hover:underline">
      {label}
    </a>
  ) : (
    label
  );
}

function VersionCard({ st }: { st: UpdateStatus }) {
  const repo = st.host?.repo_url;
  const hostCommit = st.check?.current_commit;
  return (
    <Card title="This server">
      <Rows
        rows={[
          ["Version", <span className="font-mono text-xs">{st.running.version}</span>],
          ["Commit", <CommitLink sha={st.running.commit} repoURL={repo} />],
          ["Built", st.running.build_date && st.running.build_date !== "unknown" ? formatDateTime(st.running.build_date) : "unknown"],
          ...(st.host
            ? ([
                ["Follows", <span className="font-mono text-xs">{st.host.ref}</span>],
                ["Image", st.host.ffmpeg ? "With FFmpeg (kept across updates)" : "Standard (no FFmpeg)"],
                ["Installed in", <span className="font-mono text-xs">{st.host.dir}</span>],
              ] as [string, ReactNode][])
            : []),
        ]}
      />
      {hostCommit && st.running.commit && hostCommit !== st.running.commit && (
        <p className="mt-3 text-xs text-warn">
          The server's checkout is at {shortCommit(hostCommit)} but the running build is {shortCommit(st.running.commit)}. The last update may not have finished; updating again rebuilds it.
        </p>
      )}
    </Card>
  );
}

function SetupCard({ problem }: { problem?: string }) {
  return (
    <Card title="Updates from the web UI">
      <p className="text-sm text-muted">{problem ?? "Updates from the web UI are not set up."}</p>
      <p className="mt-3 text-sm text-muted">
        On the server, run the install script once (twice if it is an older copy, so the new script runs) to install the small host updater:
      </p>
      <pre className="mt-2 overflow-x-auto rounded-lg bg-field px-3 py-2 font-mono text-xs text-strong">sudo /opt/riskwatch/deploy/install.sh</pre>
    </Card>
  );
}

function AvailableCard({ st }: { st: UpdateStatus }) {
  const c = st.check;
  let headline: ReactNode;
  if (!c?.checked_at) headline = <span className="text-muted">Not checked yet.</span>;
  else if (c.behind > 0)
    headline = (
      <span className="text-strong">
        <Badge tone="bad">{c.behind} new</Badge> {c.behind === 1 ? "commit" : "commits"} on {st.host?.ref} since this version.
      </span>
    );
  else headline = <span className="text-strong">Up to date with {st.host?.ref}.</span>;
  return (
    <Card title="Available">
      <p className="text-sm">{headline}</p>
      <div className="mt-3">
        <Rows
          rows={[
            ["Last checked", c?.checked_at ? `${relativeTime(c.checked_at)} (${formatDateTime(c.checked_at)})` : "never"],
            ["Latest commit", <CommitLink sha={c?.remote_commit} repoURL={st.host?.repo_url} />],
            ["Latest release", c?.latest_tag ? <span className="font-mono text-xs">{c.latest_tag}</span> : <span className="text-muted">none</span>],
            ...(c?.new_tags.length
              ? ([["New releases", <span className="font-mono text-xs">{c.new_tags.join(", ")}</span>]] as [string, ReactNode][])
              : []),
          ]}
        />
      </div>
      {c?.error && <p className="mt-3 text-xs text-warn">{c.error}</p>}
      <p className="mt-3 text-xs text-muted">The server also checks by itself every 6 hours. It never updates on its own.</p>
    </Card>
  );
}

function RunCard({ run, repoURL, reconnecting }: { run: UpdateRun; repoURL?: string; reconnecting: boolean }) {
  const live = active(run.state);
  const log = useUpdateLog(live);
  const step = run.state === "succeeded" ? updateSteps.length : updateStep(run.phase);
  const tone = run.state === "succeeded" ? "ok" : run.state === "failed" || run.state === "rolled_back" ? "bad" : "muted";
  const pre = useRef<HTMLPreElement>(null);
  const [stick, setStick] = useState(true);
  useEffect(() => {
    if (stick && pre.current) pre.current.scrollTop = pre.current.scrollHeight;
  }, [log, stick]);

  return (
    <Card
      className="lg:col-span-2"
      title={
        <span className="flex items-center gap-2">
          {live ? "Update in progress" : "Last update"} <Badge tone={tone}>{stateLabel[run.state]}</Badge>
        </span>
      }
    >
      <Rows
        rows={[
          ["Started", run.started_at ? `${formatDateTime(run.started_at)}${run.requested_by ? ` by ${run.requested_by}` : ""}` : "waiting for the host updater"],
          ...(run.finished_at ? ([["Finished", formatDateTime(run.finished_at)]] as [string, ReactNode][]) : []),
          ...(run.from_commit
            ? ([
                [
                  "Commits",
                  <span>
                    <CommitLink sha={run.from_commit} repoURL={repoURL} />
                    {run.to_commit && run.to_commit !== run.from_commit && (
                      <>
                        {" → "}
                        <CommitLink sha={run.to_commit} repoURL={repoURL} />
                      </>
                    )}
                  </span>,
                ],
              ] as [string, ReactNode][])
            : []),
          ...(run.backup ? ([["Database backup", <span className="font-mono text-xs">{run.backup}</span>]] as [string, ReactNode][]) : []),
          ...(run.message ? ([["Result", run.message]] as [string, ReactNode][]) : []),
        ]}
      />
      <ol className="mt-4 flex flex-wrap gap-2">
        {updateSteps.map((label, i) => {
          const done = i < step;
          const now = live && i === step;
          return (
            <li
              key={label}
              className={`flex items-center gap-1.5 rounded-full px-3 py-1 text-xs ${
                done ? "bg-panel-hover text-strong" : now ? "bg-accent-soft text-accent-fg ring-1 ring-accent-line" : "bg-field text-muted"
              }`}
            >
              <span aria-hidden>{done ? "✓" : now ? "●" : "○"}</span>
              {label}
            </li>
          );
        })}
      </ol>
      {live && run.phase && <p className="mt-3 text-sm text-strong">{run.phase}…</p>}
      {reconnecting && <p className="mt-1 text-sm text-muted">Riskwatch is restarting. Reconnecting…</p>}
      <div className="mt-4">
        <div className="mb-1 flex items-center justify-between text-xs text-muted">
          <span>Log</span>
          <label className="flex items-center gap-1.5">
            <input type="checkbox" checked={stick} onChange={(e) => setStick(e.target.checked)} />
            Follow
          </label>
        </div>
        <pre ref={pre} className="h-80 overflow-auto rounded-lg border border-border bg-field p-3 font-mono text-[11px] leading-4 text-fg">
          {log || (live ? "Waiting for output…" : "No log.")}
        </pre>
      </div>
    </Card>
  );
}

function ChangelogCard({ st }: { st: UpdateStatus }) {
  const items = st.changelog;
  return (
    <Card title="What's new" className="lg:col-span-2">
      {items.length === 0 ? (
        <Empty>{st.check?.behind ? "No details for these commits." : "Nothing new since this version."}</Empty>
      ) : (
        <ul className="divide-y divide-border">
          {items.map((c) => (
            <ChangeRow key={c.sha} c={c} />
          ))}
        </ul>
      )}
      {(st.check?.behind ?? 0) > items.length && items.length > 0 && (
        <p className="mt-2 text-xs text-muted">Showing the newest {items.length} of {st.check?.behind}.</p>
      )}
    </Card>
  );
}

function ChangeRow({ c }: { c: UpdateChange }) {
  const title = c.url ? (
    <a href={c.url} target="_blank" rel="noreferrer" className="text-strong hover:text-accent-fg hover:underline">
      {c.title}
    </a>
  ) : (
    <span className="text-strong">{c.title}</span>
  );
  return (
    <li className="flex flex-wrap items-baseline gap-x-3 gap-y-0.5 py-2 text-sm">
      <span className="w-14 shrink-0 font-mono text-xs text-muted">{c.pr ? `#${c.pr}` : shortCommit(c.sha)}</span>
      <span className="min-w-0 flex-1">{title}</span>
      <span className="text-xs text-muted">
        {c.author} · {formatDateTime(c.date)}
      </span>
    </li>
  );
}

function ConfirmUpdate({ st, pending, onCancel, onConfirm }: { st: UpdateStatus; pending: boolean; onCancel: () => void; onConfirm: () => void }) {
  const behind = st.check?.behind ?? 0;
  return (
    <Modal title="Update Riskwatch now?" onClose={onCancel}>
      <div className="space-y-3 text-sm">
        <p>
          The server will fetch <span className="font-mono text-xs">{st.host?.ref}</span>
          {behind > 0 ? ` (${behind} new ${behind === 1 ? "commit" : "commits"})` : " (no new commits: this rebuilds the current version)"}, rebuild
          the image{st.host?.ffmpeg ? " with FFmpeg" : ""}, back up the database and restart.
        </p>
        <ul className="list-disc space-y-1 pl-5 text-muted">
          <li>Building takes a few minutes; Riskwatch keeps running meanwhile.</li>
          <li>Streams and the web UI drop for about a minute during the restart. This page reconnects by itself.</li>
          <li>If the new version doesn't become healthy within 2 minutes, the previous version and its database backup are restored.</li>
        </ul>
        <div className="flex justify-end gap-2 pt-2">
          <Button onClick={onCancel}>Cancel</Button>
          <Button variant="primary" onClick={onConfirm} disabled={pending}>
            {pending ? "Starting…" : "Update now"}
          </Button>
        </div>
      </div>
    </Modal>
  );
}
