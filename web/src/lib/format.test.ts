import { describe, expect, it } from "vitest";
import { formatDuration, shortCommit } from "./format";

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
