import { describe, expect, it } from "vitest";
import type { SportsEvent } from "../api/types";
import {
  countdown,
  dayKey,
  dayLabel,
  eventSubtitle,
  eventTitle,
  groupByDay,
  homeSections,
  isFollowed,
  isLive,
  isOver,
  monthGrid,
  scoreLine,
  startLabel,
  statusText,
} from "./sports";

function ev(over: Partial<SportsEvent>): SportsEvent {
  return {
    id: 1,
    league_id: 1,
    league_name: "L",
    league_abbreviation: "L",
    sport: "",
    source: "espn",
    kind: "team",
    name: "Hawks at Owls",
    short_name: "",
    start_at: "2026-12-16T00:00:00Z",
    end_at: null,
    time_tbd: false,
    status: "scheduled",
    status_detail: "",
    home: null,
    away: null,
    meeting: "",
    session: "",
    session_label: "",
    venue: "",
    city: "",
    country: "",
    season: "",
    round: "",
    removed: false,
    home_score: "",
    away_score: "",
    estimated_end: "2026-12-16T03:00:00Z",
    streams: [],
    channels: [],
    ...over,
  };
}

const team = (id: number, name: string) => ({ id, name, short_name: "", abbreviation: "", logo_url: "" });

describe("sports helpers", () => {
  it("groups by the user's calendar day", () => {
    const list = [
      ev({ id: 1, start_at: "2026-12-15T23:00:00Z" }),
      ev({ id: 2, start_at: "2026-12-16T03:00:00Z" }),
      ev({ id: 3, start_at: "2026-12-16T06:00:00Z" }),
    ];
    expect(groupByDay(list, "UTC").map((g) => [g.day, g.events.length])).toEqual([
      ["2026-12-15", 1],
      ["2026-12-16", 2],
    ]);
    // 7 PM and 10 PM Eastern on Dec 15 are the same day there.
    expect(groupByDay(list, "America/New_York").map((g) => [g.day, g.events.length])).toEqual([
      ["2026-12-15", 2],
      ["2026-12-16", 1],
    ]);
  });

  it("labels days relative to now", () => {
    const now = new Date("2026-12-15T12:00:00Z");
    expect(dayLabel("2026-12-15", now, "UTC")).toBe("Today");
    expect(dayLabel("2026-12-16", now, "UTC")).toBe("Tomorrow");
    expect(dayLabel("2026-12-14", now, "UTC")).toBe("Yesterday");
    expect(dayLabel("2026-12-20", now, "UTC")).toContain("20");
    expect(dayKey("2026-12-16T03:00:00Z", "America/Los_Angeles")).toBe("2026-12-15");
  });

  it("titles team games and motorsport sessions", () => {
    expect(eventTitle(ev({ home: team(1, "Owls"), away: team(2, "Hawks") }))).toBe("Hawks at Owls");
    const fp1 = ev({ kind: "motorsport", name: "Sample GP - Practice 1", meeting: "Sample GP", session: "practice_1", session_label: "Practice 1" });
    expect(eventTitle(fp1)).toBe("Sample GP");
    expect(eventSubtitle(fp1)).toBe("Practice 1");
    expect(eventTitle(ev({ name: "Open Championship" }))).toBe("Open Championship");
    expect(eventTitle(ev({ source: "provider", name: "Owls vs Hawks", home: team(1, "Owls"), away: team(2, "Hawks") }))).toBe(
      "Owls vs Hawks",
    );
    expect(eventSubtitle(ev({}))).toBe("");
  });

  it("shows TBD when only the day is known", () => {
    expect(startLabel(ev({ time_tbd: true }))).toBe("TBD");
    expect(startLabel(ev({}), "UTC")).toMatch(/12:00/);
  });
});

describe("M6 helpers", () => {
  const start = "2026-12-16T00:00:00Z";
  const at = (iso: string) => new Date(iso);

  it("knows what is live and over", () => {
    const e = ev({ start_at: start, estimated_end: "2026-12-16T03:00:00Z" });
    expect(isLive(e, at("2026-12-15T23:59:00Z"))).toBe(false);
    expect(isLive(e, at("2026-12-16T01:00:00Z"))).toBe(true);
    expect(isLive(e, at("2026-12-16T03:00:00Z"))).toBe(false);
    expect(isOver(e, at("2026-12-16T03:00:00Z"))).toBe(true);
    expect(isLive(ev({ status: "live" }), at("2030-01-01T00:00:00Z"))).toBe(true);
    expect(isLive(ev({ time_tbd: true }), at("2026-12-16T01:00:00Z"))).toBe(false);
    expect(isOver(ev({ status: "final" }), at("2026-12-15T00:00:00Z"))).toBe(true);
  });

  it("sorts the home page", () => {
    const now = at("2026-12-15T20:00:00Z");
    const mk = (id: number, s: string, over: Partial<SportsEvent> = {}) =>
      ev({ id, start_at: s, estimated_end: new Date(new Date(s).getTime() + 3 * 3_600_000).toISOString(), ...over });
    const s = homeSections(
      [
        mk(1, "2026-12-15T19:00:00Z"),
        mk(2, "2026-12-15T21:30:00Z"),
        mk(3, "2026-12-15T23:30:00Z"),
        mk(4, "2026-12-17T01:00:00Z"),
        mk(5, "2026-12-15T10:00:00Z", { status: "final" }),
        mk(6, "2026-12-15T20:30:00Z", { status: "postponed" }),
      ],
      now,
      3,
      "UTC",
    );
    expect(s.live.map((e) => e.id)).toEqual([1]);
    expect(s.soon.map((e) => e.id)).toEqual([2]);
    expect(s.today.map((e) => e.id)).toEqual([3]);
    expect(s.next.map((e) => e.id)).toEqual([4]);
  });

  it("filters followed teams and leagues", () => {
    const e = ev({ league_id: 5, home: team(1, "Owls"), away: team(2, "Hawks") });
    expect(isFollowed(e, { teams: [{ id: 2 }], leagues: [] })).toBe(true);
    expect(isFollowed(e, { teams: [], leagues: [{ id: 5 }] })).toBe(true);
    expect(isFollowed(e, { teams: [{ id: 3 }], leagues: [{ id: 6 }] })).toBe(false);
    expect(isFollowed(e, undefined)).toBe(false);
  });

  it("hides results in spoiler-free mode", () => {
    const e = ev({ status: "final", status_detail: "Final/OT", home: team(1, "Owls"), away: team(2, "Hawks"), home_score: "3", away_score: "2" });
    expect(scoreLine(e, false)).toBe("Hawks 2 · Owls 3");
    expect(scoreLine(e, true)).toBe("");
    expect(statusText(e, true)).toBe("Ended");
    expect(statusText(e, false)).toBe("Final/OT");
    expect(statusText(ev({ status: "live", status_detail: "3rd 4:12" }), true)).toBe("Live");
    expect(statusText(ev({ status: "canceled" }), true)).toBe("Canceled");
  });

  it("counts down", () => {
    expect(countdown(ev({ start_at: start }), at("2026-12-15T23:35:00Z"))).toBe("in 25m");
    expect(countdown(ev({ start_at: start }), at("2026-12-15T21:55:00Z"))).toBe("in 2h 5m");
    expect(countdown(ev({ start_at: start }), at("2026-12-16T00:05:00Z"))).toBe("");
  });

  it("lays out a month", () => {
    // December 2026 starts on a Tuesday.
    const sun = monthGrid(2026, 11, 0);
    expect(sun[0]![0]).toBe("2026-11-29");
    expect(sun[0]![2]).toBe("2026-12-01");
    expect(sun.every((w) => w.length === 7)).toBe(true);
    expect(sun[sun.length - 1]![6]).toBe("2027-01-02");
    const mon = monthGrid(2026, 11, 1);
    expect(mon[0]![0]).toBe("2026-11-30");
    expect(monthGrid(2027, 1, 0).flat().includes("2027-02-28")).toBe(true);
  });
});
