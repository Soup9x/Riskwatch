import { describe, expect, it } from "vitest";
import { formatBytes, formatDuration, shortCommit, sinceSeconds } from "./format";

describe("formatDuration", () => {
  it.each([
    [0, "0s"],
    [-5, "0s"],
    [59, "59s"],
    [61, "1m 1s"],
    [3_600, "1h 0m"],
    [3_725, "1h 2m"],
    [90_000, "1d 1h"],
  ])("%i -> %s", (input, want) => {
    expect(formatDuration(input)).toBe(want);
  });
});

describe("shortCommit", () => {
  it("trims long SHAs and handles empty", () => {
    expect(shortCommit("0123456789abcdef")).toBe("0123456");
    expect(shortCommit("")).toBe("unknown");
  });
});

describe("formatBytes", () => {
  it.each([
    [0, "0 B"],
    [999, "999 B"],
    [1_500, "1.5 KB"],
    [25_000_000, "25 MB"],
    [3_200_000_000, "3.2 GB"],
  ])("%i -> %s", (input, want) => {
    expect(formatBytes(input)).toBe(want);
  });
});

describe("sinceSeconds", () => {
  it("counts whole seconds and never goes negative", () => {
    const now = new Date("2026-01-01T00:01:30Z");
    expect(sinceSeconds("2026-01-01T00:00:00Z", now)).toBe(90);
    expect(sinceSeconds("2026-01-01T00:05:00Z", now)).toBe(0);
  });
});
