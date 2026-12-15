import { describe, expect, it } from "vitest";
import { confidenceTone, floorTo, formatRange, isAiring, percent, place, progress, slots } from "./guide";

const t = (iso: string) => new Date(iso);

describe("guide helpers", () => {
  it("floors to the step", () => {
    expect(floorTo(t("2026-12-15T18:44:10Z")).toISOString()).toBe("2026-12-15T18:30:00.000Z");
    expect(floorTo(t("2026-12-15T18:44:10Z"), 60).toISOString()).toBe("2026-12-15T18:00:00.000Z");
  });

  it("lists slots", () => {
    const s = slots(t("2026-12-15T18:00:00Z"), 2);
    expect(s).toHaveLength(4);
    expect(s[3]?.toISOString()).toBe("2026-12-15T19:30:00.000Z");
  });

  it("places programmes inside, across and outside the window", () => {
    const ws = t("2026-12-15T18:00:00Z");
    const we = t("2026-12-15T21:00:00Z");
    expect(place("2026-12-15T18:30:00Z", "2026-12-15T19:00:00Z", ws, we, 4)).toEqual({
      left: 120,
      width: 120,
      clippedStart: false,
      clippedEnd: false,
    });
    expect(place("2026-12-15T17:00:00Z", "2026-12-15T18:30:00Z", ws, we, 4)).toMatchObject({ left: 0, width: 120, clippedStart: true });
    expect(place("2026-12-15T20:30:00Z", "2026-12-15T23:00:00Z", ws, we, 4)).toMatchObject({ width: 120, clippedEnd: true });
    expect(place("2026-12-15T16:00:00Z", "2026-12-15T18:00:00Z", ws, we, 4)).toBeNull();
    expect(place("2026-12-15T21:00:00Z", "2026-12-15T22:00:00Z", ws, we, 4)).toBeNull();
  });

  it("knows what is airing", () => {
    const now = t("2026-12-15T18:30:00Z");
    expect(isAiring("2026-12-15T18:00:00Z", "2026-12-15T19:00:00Z", now)).toBe(true);
    expect(isAiring("2026-12-15T18:30:00Z", "2026-12-15T19:00:00Z", now)).toBe(true);
    expect(isAiring("2026-12-15T18:00:00Z", "2026-12-15T18:30:00Z", now)).toBe(false);
    expect(progress("2026-12-15T18:00:00Z", "2026-12-15T19:00:00Z", now)).toBe(0.5);
  });

  it("formats ranges and confidence", () => {
    expect(formatRange("2026-12-15T18:00:00Z", "2026-12-15T19:30:00Z", "UTC")).toMatch(/\(1h 30m\)$/);
    expect(confidenceTone(1)).toBe("ok");
    expect(confidenceTone(0.75)).toBe("warn");
    expect(confidenceTone(0.5)).toBe("bad");
    expect(percent(0.874)).toBe("87%");
  });
});
