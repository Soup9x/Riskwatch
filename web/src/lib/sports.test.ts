import { describe, expect, it } from "vitest";
import type { SportsEvent } from "../api/types";
import { dayKey, dayLabel, eventSubtitle, eventTitle, groupByDay, startLabel } from "./sports";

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
    streams: [],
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
