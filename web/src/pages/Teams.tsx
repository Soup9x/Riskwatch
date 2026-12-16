import { useMemo, useState } from "react";
import { Link } from "react-router";
import { useLeagues, useMySports, useSportsEvents, useSportsTeams, useUpdateMySports } from "../api/queries";
import { EventRow, FollowButton, NoLeagues } from "../components/sports";
import { useOpenEvent, useSpoilerFree } from "../lib/sportsHooks";
import { Card, Checkbox, Empty, ErrorText, Input, Logo, PageHeader, Select } from "../components/ui";
import { useDebounced } from "../lib/useDebounced";
import { useMinute } from "../lib/useMinute";

const DAY = 86_400_000;

/** My teams: follow teams and whole leagues, see their next games, and set spoiler-free mode. */
export default function TeamsPage() {
  const leagues = useLeagues();
  const mine = useMySports();
  const update = useUpdateMySports();
  const spoilerFree = useSpoilerFree();
  const open = useOpenEvent();
  const [leagueId, setLeagueId] = useState<number | "">("");
  const [q, setQ] = useState("");
  const query = useDebounced(q.trim());
  const teams = useSportsTeams({ league_id: leagueId || undefined, q: query || undefined, limit: 300 }, query !== "" || leagueId !== "");
  const now = useMinute();
  const hour = Math.floor(now.getTime() / 3_600_000) * 3_600_000;
  const win = useMemo(() => ({ from: new Date(hour - 6 * 3_600_000).toISOString(), to: new Date(hour + 21 * DAY).toISOString() }), [hour]);
  const hasFollows = !!mine.data && mine.data.teams.length + mine.data.leagues.length > 0;
  const upcoming = useSportsEvents({ ...win, followed: true, limit: 40 });
  const teamLeagues = (leagues.data ?? []).filter((l) => l.kind === "team" && l.team_count > 0);

  return (
    <section className="flex flex-col gap-6">
      <PageHeader title="My teams" subtitle="Follow teams and whole series. They come first on Live Events and fill your calendar." />
      <ErrorText error={leagues.error ?? mine.error ?? update.error} />
      {leagues.data?.length === 0 && <NoLeagues />}

      <div className="grid gap-6 xl:grid-cols-[minmax(0,1fr)_minmax(0,1.2fr)]">
        <div className="flex flex-col gap-6">
          <Card title="Following">
            {mine.data && !hasFollows && <p className="text-sm text-muted">Nothing yet. Pick teams or series on the right.</p>}
            {mine.data && hasFollows && (
              <ul className="flex flex-col gap-1.5">
                {mine.data.leagues.map((l) => (
                  <li key={`l${l.id}`} className="flex items-center gap-3 rounded-xl border border-border bg-field px-3 py-2">
                    <Logo src={l.logo_url} name={l.abbreviation || l.name} />
                    <span className="min-w-0 flex-1 truncate text-sm font-medium text-strong">{l.name}</span>
                    <span className="text-xs text-muted">whole {l.kind === "motorsport" ? "series" : "league"}</span>
                    <FollowButton kind="league" id={l.id} />
                  </li>
                ))}
                {mine.data.teams.map((t) => (
                  <li key={`t${t.id}`} className="flex items-center gap-3 rounded-xl border border-border bg-field px-3 py-2">
                    <Logo src={t.logo_url} name={t.abbreviation || t.name} />
                    <span className="min-w-0 flex-1 truncate text-sm font-medium text-strong">{t.name}</span>
                    <span className="text-xs text-muted">{t.league_name}</span>
                    <FollowButton kind="team" id={t.id} />
                  </li>
                ))}
              </ul>
            )}
            {mine.data && (
              <div className="mt-4 border-t border-border pt-4">
                <Checkbox
                  label="Spoiler-free: hide scores and results"
                  checked={mine.data.spoiler_free}
                  onChange={(v) => update.mutate({ spoiler_free: v })}
                />
                <p className="mt-1 pl-6 text-xs text-muted">
                  Ended games say only "Ended". You can still reveal one score at a time. Your calendar feed follows this too.
                </p>
              </div>
            )}
          </Card>
          {hasFollows && (
            <Card
              title="Coming up"
              actions={
                <Link to="/calendar?mine=1" className="text-xs text-muted hover:text-fg">
                  Calendar
                </Link>
              }
            >
              <ErrorText error={upcoming.error} />
              {upcoming.data?.items.length === 0 && <p className="text-sm text-muted">Nothing in the next three weeks.</p>}
              <div className="-mx-5 -my-2 divide-y divide-border">
                {upcoming.data?.items.map((e) => (
                  <EventRow key={e.id} e={e} spoilerFree={spoilerFree} onOpen={open} showDay />
                ))}
              </div>
            </Card>
          )}
        </div>

        <Card title="Find teams and series">
          <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-muted">Whole leagues and series</h3>
          <div className="mb-5 flex flex-wrap gap-1.5">
            {leagues.data?.map((l) => (
              <span key={l.id} className="inline-flex items-center gap-1.5 rounded-full border border-border bg-field py-0.5 pr-0.5 pl-3 text-sm">
                {l.abbreviation || l.name}
                <FollowButton kind="league" id={l.id} label="" />
              </span>
            ))}
          </div>
          <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-muted">Teams</h3>
          <div className="mb-3 flex flex-wrap gap-2">
            <Input value={q} onChange={(e) => setQ(e.target.value)} type="search" placeholder="Team or city…" className="min-w-0 flex-1" />
            <Select value={leagueId} onChange={(e) => setLeagueId(e.target.value ? Number(e.target.value) : "")} aria-label="League">
              <option value="">All leagues</option>
              {teamLeagues.map((l) => (
                <option key={l.id} value={l.id}>
                  {l.name}
                </option>
              ))}
            </Select>
          </div>
          <ErrorText error={teams.error} />
          {query === "" && leagueId === "" && <Empty>Type a name or pick a league to list its teams.</Empty>}
          {teams.data && (query !== "" || leagueId !== "") && teams.data.length === 0 && <Empty>No teams match.</Empty>}
          {(query !== "" || leagueId !== "") && (
            <ul className="grid gap-1.5 md:grid-cols-2">
              {teams.data?.map((t) => (
                <li key={t.id} className="flex items-center gap-2.5 rounded-xl border border-border bg-field px-3 py-2">
                  <Logo src={t.logo_url} name={t.abbreviation || t.name} />
                  <div className="min-w-0 flex-1">
                    <div className="truncate text-sm font-medium text-strong">{t.name}</div>
                    <div className="truncate text-xs text-muted">{t.league_name}</div>
                  </div>
                  <FollowButton kind="team" id={t.id} />
                </li>
              ))}
            </ul>
          )}
        </Card>
      </div>
    </section>
  );
}
