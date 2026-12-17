import { describe, expect, it } from "vitest";
import type { RedZoneGame, RedZoneStatus } from "../api/types";
import { excitement, leaguesLabel, onAir, reasonsFor } from "./redzone";

const game = (id: number): RedZoneGame => ({
  event_id: id,
  name: `Game ${id}`,
  league: "NFL",
  start_at: "2026-12-20T18:00:00Z",
  score: 80,
  clock: "4th 2:00",
  break: false,
  moment: true,
  followed: false,
  channel_id: id * 10,
  reasons: [
    { text: "One-score game", spoiler: true, moment: false },
    { text: "Red zone", spoiler: false, moment: true },
  ],
});

describe("redzone", () => {
  it("names leagues", () => {
    const leagues = [
      { id: 1, name: "National Football League", abbreviation: "NFL" },
      { id: 2, name: "NFL", abbreviation: "NFL" },
      { id: 3, name: "Hockey", abbreviation: "" },
    ];
    expect(leaguesLabel([], leagues)).toBe("All leagues");
    expect(leaguesLabel([1, 2], leagues)).toBe("NFL");
    expect(leaguesLabel([1, 3, 9], leagues)).toBe("NFL, Hockey, League 9");
  });
  it("hides spoilers", () => {
    expect(reasonsFor(game(1), true)).toEqual(["Red zone"]);
    expect(reasonsFor(game(1), false)).toEqual(["One-score game", "Red zone"]);
  });
  it("clamps excitement", () => {
    expect(excitement(130)).toBe(100);
    expect(excitement(-1)).toBe(0);
    expect(excitement(42.4)).toBe(42);
  });
  it("finds the game on air", () => {
    const s = { playing: true, on_air_event_id: 2, games: [game(1), game(2)] } as unknown as RedZoneStatus;
    expect(onAir(s)?.event_id).toBe(2);
    expect(onAir({ ...s, playing: false })).toBeUndefined();
  });
});
