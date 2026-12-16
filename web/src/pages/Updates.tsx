import { useEffect, useRef, useState, type ReactNode } from "react";
import { useCheckForUpdates, useStartUpdate, useUpdateHistory, useUpdateLog, useUpdateStatus } from "../api/queries";
import type { UpdateChange, UpdateHistoryEntry, UpdateRun, UpdateStatus } from "../api/types";
import { Badge, Button, Empty, ErrorText, Modal, PageHeader } from "../components/ui";
import { shortCommit } from "../lib/format";
import { relativeTime } from "../lib/time";
import { active, checkState, formatDay, formatStamp, stateLabel, updateStep, updateSteps, type RunState } from "../lib/updates";

type Tab = "version" | "history";

export default function UpdatesPage() {
  const [tab, setTab] = useState<Tab>("version");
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

  return (
    <section>
      <PageHeader title="Updates" subtitle="What this server runs, what's new on the branch it follows, and installing it." />
      <nav className="mb-5 flex gap-6 border-b border-border" aria-label="Updates">
        {(["version", "history"] as const).map((t) => (
          <button
            key={t}
            type="button"
            onClick={() => setTab(t)}
            className={`-mb-px border-b-2 px-1 pb-2.5 text-sm font-medium transition-colors ${
              tab === t ? "border-accent-fg text-strong" : "border-transparent text-muted hover:text-fg"
            }`}
          >
            {t === "version" ? "Version" : "History"}
          </button>
        ))}
      </nav>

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

      {status.isPending && <p className="text-muted">Loading…</p>}
      {status.isError && !st && <ErrorText error={status.error} />}

      {st && tab === "version" && (
        <div className="grid gap-5">
          <VersionPanel st={st} />
          <WhatsNew st={st} />
          <InstallPanel st={st} running={running} reconnecting={running && status.isError} onStarted={() => setFollowing(true)} />
        </div>
      )}
      {st && tab === "history" && <HistoryPanel st={st} />}
    </section>
  );
}

function Panel({ title, actions, children, flush }: { title: ReactNode; actions?: ReactNode; children: ReactNode; flush?: boolean }) {
  return (
    <div className="rounded-2xl border border-border bg-panel">
      <div className="flex flex-wrap items-center justify-between gap-3 border-b border-border px-6 py-4">
        <h2 className="flex flex-wrap items-center gap-2 text-[15px] font-semibold text-strong">{title}</h2>
        {actions && <div className="flex items-center gap-2">{actions}</div>}
      </div>
      <div className={flush ? "" : "px-6 py-5"}>{children}</div>
    </div>
  );
}

function CommitIcon() {
  return (
    <svg viewBox="0 0 16 16" className="h-3.5 w-3.5 text-muted" aria-hidden>
      <path fill="currentColor" d="M10.5 7.75a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0Zm1.43.75a4 4 0 0 1-7.86 0H.75a.75.75 0 1 1 0-1.5h3.32a4 4 0 0 1 7.86 0h3.32a.75.75 0 1 1 0 1.5h-3.32Z" />
    </svg>
  );
}

function CommitRef({ sha, date, repoURL }: { sha?: string; date?: string | null; repoURL?: string }) {
  if (!sha) return <span className="text-muted">unknown</span>;
  const label = <span className="font-mono text-[13px]">{shortCommit(sha)}</span>;
  return (
    <span className="inline-flex flex-wrap items-center gap-1.5">
      <CommitIcon />
      {repoURL ? (
        <a href={`${repoURL}/commit/${sha}`} target="_blank" rel="noreferrer" className="text-accent-fg hover:underline">
          {label}
        </a>
      ) : (
        label
      )}
      {date && <span className="text-muted">· {formatStamp(date)}</span>}
    </span>
  );
}

function Rows({ rows }: { rows: [string, ReactNode][] }) {
  return (
    <dl className="grid grid-cols-[8.5rem_1fr] gap-x-4 gap-y-2.5 text-sm">
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-muted">{k}</dt>
          <dd className="min-w-0 break-words text-fg">{v}</dd>
        </div>
      ))}
    </dl>
  );
}

function VersionPanel({ st }: { st: UpdateStatus }) {
  const check = useCheckForUpdates();
  const r = st.remote;
  const state = checkState(st);
  const badge = {
    available: <Badge tone="warn">Update available</Badge>,
    current: <Badge tone="ok">Up to date</Badge>,
    unchecked: <Badge>Not checked yet</Badge>,
    error: <Badge tone="bad">Check failed</Badge>,
  }[state];
  const builtAt = st.running.build_date && st.running.build_date !== "unknown" ? st.running.build_date : undefined;
  const checkedAt = r?.checked_at ?? st.check?.checked_at;
  const repo = st.repo_url ? (
    <a href={st.repo_url} target="_blank" rel="noreferrer" className="text-accent-fg hover:underline">
      {st.repo}
    </a>
  ) : (
    st.repo
  );
  return (
    <Panel
      title={
        <>
          <svg viewBox="0 0 20 20" className="h-4 w-4 text-muted" aria-hidden>
            <path fill="none" stroke="currentColor" strokeWidth="1.6" d="M10 17.5a7.5 7.5 0 1 0 0-15 7.5 7.5 0 0 0 0 15Zm0-11v7m-3-4 3-3 3 3" />
          </svg>
          Riskwatch version {badge}
        </>
      }
      actions={
        <Button onClick={() => check.mutate()} disabled={check.isPending}>
          <svg viewBox="0 0 20 20" className={`h-4 w-4 ${check.isPending ? "animate-spin" : ""}`} aria-hidden>
            <path fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" d="M16 10a6 6 0 1 1-1.76-4.24M16 4v3.5h-3.5" />
          </svg>
          {check.isPending ? "Checking…" : "Check now"}
        </Button>
      }
    >
      <Rows
        rows={[
          ["Running", <CommitRef sha={st.running.commit} date={r?.running.date ?? builtAt} repoURL={st.repo_url} />],
          [
            `Latest on ${st.branch}`,
            r?.latest.sha ? <CommitRef sha={r.latest.sha} date={r.latest.date} repoURL={st.repo_url} /> : <span className="text-muted">not checked yet</span>,
          ],
          [
            "Checks",
            <span>
              {repo} · {st.branch} · {checkedAt ? <>last checked {formatStamp(checkedAt)}</> : "never checked"}
            </span>,
          ],
          ...(st.host ? ([["Image", st.host.ffmpeg ? "With FFmpeg (kept across updates)" : "Standard (no FFmpeg)"]] as [string, ReactNode][]) : []),
        ]}
      />
      <div className="mt-4">
        <ErrorText error={check.error} />
      </div>
      {r?.error && <p className="mt-4 text-sm text-warn">{r.error}</p>}
      <p className="mt-4 text-xs text-muted">Riskwatch also checks by itself every 6 hours. It never installs anything on its own.</p>
    </Panel>
  );
}

function WhatsNew({ st }: { st: UpdateStatus }) {
  const items = st.changelog;
  const r = st.remote;
  const behind = r && !r.error ? r.behind : (st.check?.behind ?? 0);
  const count = behind === 1 ? "1 change since this build" : `${behind} changes since this build`;
  const checked = !!r || !!st.check?.checked_at;
  return (
    <Panel
      flush
      title={
        <>
          What's new {checked && <span className="text-sm font-normal text-muted">{count}</span>}
        </>
      }
      actions={
        r?.compare_url && (
          <a href={r.compare_url} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 text-sm text-accent-fg hover:underline">
            Full comparison on GitHub
            <svg viewBox="0 0 16 16" className="h-3.5 w-3.5" aria-hidden>
              <path fill="none" stroke="currentColor" strokeWidth="1.5" d="M9 3h4v4m0-4L7 9m-1-5H3v9h9v-3" />
            </svg>
          </a>
        )
      }
    >
      {items.length === 0 ? (
        <div className="px-6 py-5">
          <Empty>{behind ? "No details for these commits." : checked ? "Nothing new since this build." : "Check for updates to see what's new."}</Empty>
        </div>
      ) : (
        <ul className="divide-y divide-border">
          {items.map((c) => (
            <ChangeRow key={c.sha} c={c} />
          ))}
        </ul>
      )}
    </Panel>
  );
}

function ChangeRow({ c }: { c: UpdateChange }) {
  const ref = c.pr ? `#${c.pr}` : shortCommit(c.sha);
  return (
    <li className="flex items-baseline gap-5 px-6 py-3.5 text-sm">
      <span className="w-14 shrink-0 font-mono text-[13px] text-accent-fg">{ref}</span>
      <span className="min-w-0 flex-1">
        {c.url ? (
          <a href={c.url} target="_blank" rel="noreferrer" className="text-strong hover:text-accent-fg hover:underline">
            {c.title}
          </a>
        ) : (
          <span className="text-strong">{c.title}</span>
        )}
      </span>
      <span className="shrink-0 text-xs text-muted">{formatDay(c.date)}</span>
    </li>
  );
}

function InstallPanel({ st, running, reconnecting, onStarted }: { st: UpdateStatus; running: boolean; reconnecting: boolean; onStarted: () => void }) {
  const [confirm, setConfirm] = useState(false);
  const start = useStartUpdate();
  const run = st.update;
  return (
    <Panel
      title="Install the update"
      actions={
        st.available && (
          <Button variant={st.update_available ? "primary" : "default"} onClick={() => setConfirm(true)} disabled={running || start.isPending}>
            {running ? "Updating…" : st.update_available ? "Update now" : "Reinstall"}
          </Button>
        )
      }
    >
      {st.available ? (
        <p className="text-sm text-muted">
          The server fetches <span className="font-mono text-xs text-fg">{st.branch}</span>, rebuilds the image{st.host?.ffmpeg ? " with FFmpeg" : ""}, backs up the
          database and restarts. If the new version doesn't come back healthy within 2 minutes, the previous version and its database are restored. Streams drop for
          about a minute during the restart.
        </p>
      ) : (
        <SetupSteps problem={st.problem} />
      )}
      <div className="mt-3">
        <ErrorText error={start.error} />
      </div>
      {run && <RunView key={run.id} run={run} repoURL={st.repo_url} reconnecting={reconnecting} />}
      {confirm && (
        <ConfirmUpdate
          st={st}
          pending={start.isPending}
          onCancel={() => setConfirm(false)}
          onConfirm={() =>
            start.mutate(undefined, {
              onSuccess: () => {
                setConfirm(false);
                onStarted();
              },
            })
          }
        />
      )}
    </Panel>
  );
}

function SetupSteps({ problem }: { problem?: string }) {
  return (
    <div className="space-y-3 text-sm">
      <p className="text-strong">{problem ?? "Installing from here needs a one-time setup on the server."}</p>
      <p className="text-muted">
        Riskwatch runs in a container, which can't rebuild itself. A small updater on the server does that when you press Update now. To set it up, sign in to the
        server and run:
      </p>
      <pre className="overflow-x-auto rounded-lg border border-border bg-field px-4 py-3 font-mono text-xs text-strong">
        {"sudo /opt/riskwatch/deploy/install.sh\nsudo /opt/riskwatch/deploy/install.sh"}
      </pre>
      <p className="text-muted">
        Twice this first time: the first run fetches the new script, the second installs the updater (and updates Riskwatch). After that, Update now appears here.
      </p>
    </div>
  );
}

function RunView({ run, repoURL, reconnecting }: { run: UpdateRun; repoURL?: string; reconnecting: boolean }) {
  const live = active(run.state);
  const log = useUpdateLog(live);
  const step = run.state === "succeeded" ? updateSteps.length : updateStep(run.phase);
  const tone = run.state === "succeeded" ? "ok" : run.state === "failed" || run.state === "rolled_back" ? "bad" : "warn";
  const [showLog, setShowLog] = useState(live);
  const pre = useRef<HTMLPreElement>(null);
  useEffect(() => {
    if (pre.current) pre.current.scrollTop = pre.current.scrollHeight;
  }, [log, showLog]);

  return (
    <div className="mt-5 rounded-xl border border-border bg-surface/40 p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="flex flex-wrap items-center gap-2 text-sm text-strong">
          {live ? "Update in progress" : "Last update"} <Badge tone={tone}>{stateLabel[run.state]}</Badge>
          <span className="text-muted">
            {run.started_at ? `${formatStamp(run.started_at)}${run.requested_by ? ` by ${run.requested_by}` : ""}` : "waiting for the server's updater"}
          </span>
        </p>
        <Button variant="ghost" onClick={() => setShowLog((v) => !v)}>
          {showLog ? "Hide log" : "Show log"}
        </Button>
      </div>
      {run.from_commit && (
        <p className="mt-2 text-sm">
          <CommitRef sha={run.from_commit} repoURL={repoURL} />
          {run.to_commit && run.to_commit !== run.from_commit && (
            <>
              <span className="mx-2 text-muted">→</span>
              <CommitRef sha={run.to_commit} repoURL={repoURL} />
            </>
          )}
        </p>
      )}
      <ol className="mt-3 flex flex-wrap gap-2">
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
      {!live && run.message && <p className="mt-3 text-sm text-muted">{run.message}</p>}
      {run.backup && (
        <p className="mt-1 text-xs text-muted">
          Database backup: <span className="font-mono">{run.backup}</span>
        </p>
      )}
      {showLog && (
        <pre ref={pre} className="mt-3 h-72 overflow-auto rounded-lg border border-border bg-field p-3 font-mono text-[11px] leading-4 text-fg">
          {log || (live ? "Waiting for output…" : "No log.")}
        </pre>
      )}
    </div>
  );
}

function HistoryPanel({ st }: { st: UpdateStatus }) {
  const history = useUpdateHistory(true);
  const items = history.data ?? [];
  return (
    <Panel flush title="History">
      <ErrorText error={history.error} />
      {history.isPending && <p className="px-6 py-5 text-sm text-muted">Loading…</p>}
      {history.data && items.length === 0 && (
        <div className="px-6 py-5">
          <Empty>Nothing yet. Builds and updates show up here from now on.</Empty>
        </div>
      )}
      <ul className="divide-y divide-border">
        {items.map((h, i) => (
          <HistoryRow key={`${h.at}-${i}`} h={h} repoURL={st.repo_url} current={h.kind === "started" && h.commit === st.running.commit} />
        ))}
      </ul>
    </Panel>
  );
}

function HistoryRow({ h, repoURL, current }: { h: UpdateHistoryEntry; repoURL?: string; current: boolean }) {
  let what: ReactNode;
  let badge: ReactNode = null;
  if (h.kind === "started") {
    what = (
      <>
        Started running <CommitRef sha={h.commit} repoURL={repoURL} />
        {h.version && !h.commit?.startsWith(h.version) && <span className="ml-2 font-mono text-xs text-muted">{h.version}</span>}
      </>
    );
    if (current) badge = <Badge tone="ok">Running now</Badge>;
  } else {
    const state = h.state as RunState | undefined;
    const tone = state === "succeeded" ? "ok" : state === "failed" || state === "rolled_back" ? "bad" : "muted";
    what = (
      <>
        {h.via === "web" ? "Update from the web UI" : "Update from the server's shell"}
        {h.requested_by && <span className="text-muted"> by {h.requested_by}</span>}
        {h.from_commit && (
          <span className="ml-2">
            <CommitRef sha={h.from_commit} repoURL={repoURL} />
            {h.to_commit && h.to_commit !== h.from_commit && (
              <>
                <span className="mx-1.5 text-muted">→</span>
                <CommitRef sha={h.to_commit} repoURL={repoURL} />
              </>
            )}
          </span>
        )}
      </>
    );
    badge = <Badge tone={tone}>{state && stateLabel[state] ? stateLabel[state] : h.state}</Badge>;
  }
  return (
    <li className="flex flex-wrap items-baseline gap-x-5 gap-y-1 px-6 py-3.5 text-sm">
      <span className="w-48 shrink-0 text-xs text-muted" title={relativeTime(h.at)}>
        {formatStamp(h.at)}
      </span>
      <span className="min-w-0 flex-1 text-strong">{what}</span>
      {badge}
      {h.kind === "update" && h.message && h.state !== "succeeded" && <p className="w-full text-xs text-muted sm:pl-[13.25rem]">{h.message}</p>}
    </li>
  );
}

function ConfirmUpdate({ st, pending, onCancel, onConfirm }: { st: UpdateStatus; pending: boolean; onCancel: () => void; onConfirm: () => void }) {
  const behind = st.remote && !st.remote.error ? st.remote.behind : (st.check?.behind ?? 0);
  return (
    <Modal title={st.update_available ? "Install the update now?" : "Reinstall this version?"} onClose={onCancel}>
      <div className="space-y-3 text-sm">
        <p>
          The server will fetch <span className="font-mono text-xs">{st.branch}</span>
          {behind > 0 ? ` (${behind} new ${behind === 1 ? "change" : "changes"})` : " (nothing new: this rebuilds the current version)"}, rebuild the image
          {st.host?.ffmpeg ? " with FFmpeg" : ""}, back up the database and restart.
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
