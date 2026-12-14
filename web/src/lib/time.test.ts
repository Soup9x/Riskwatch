import { describe, expect, it } from "vitest";
import { formatDateTime, relativeTime } from "./time";

describe("relativeTime", () => {
  const now = new Date("2026-12-14T20:00:00Z");
  it.each([
    [null, "never"],
    ["garbage", "unknown"],
    ["2026-12-14T19:59:50Z", "just now"],
    ["2026-12-14T19:55:00Z", "5m ago"],
    ["2026-12-14T17:40:00Z", "2h 20m ago"],
    ["2026-12-14T22:20:00Z", "in 2h 20m"],
    ["2026-12-12T20:00:00Z", "2d ago"],
    ["2026-12-11T17:00:00Z", "3d 3h ago"],
  ])("%s → %s", (iso, want) => {
    expect(relativeTime(iso, now)).toBe(want);
  });
});

describe("formatDateTime", () => {
  it("uses the given time zone", () => {
    expect(formatDateTime("2026-12-14T20:00:00Z", "America/New_York")).toContain("3:00");
  });
  it("handles missing values", () => {
    expect(formatDateTime(null)).toBe("—");
  });
});
