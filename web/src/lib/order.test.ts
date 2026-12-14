import { describe, expect, it } from "vitest";
import { highlightParts, move, toggle } from "./order";

describe("move", () => {
  it("moves items", () => {
    expect(move([1, 2, 3], 0, 2)).toEqual([2, 3, 1]);
    expect(move([1, 2, 3], 2, 0)).toEqual([3, 1, 2]);
    expect(move([1, 2, 3], 5, 0)).toEqual([1, 2, 3]);
  });
});

describe("toggle", () => {
  it("adds and removes", () => {
    const s = toggle(new Set([1]), 2);
    expect([...s]).toEqual([1, 2]);
    expect([...toggle(s, 1)]).toEqual([2]);
  });
});

describe("highlightParts", () => {
  it("marks every search word, ignoring punctuation and case", () => {
    expect(highlightParts("NBA 01: Raptors vs Hornets", "hornets raptors")).toEqual([
      { text: "NBA 01: ", hit: false },
      { text: "Raptors", hit: true },
      { text: " vs ", hit: false },
      { text: "Hornets", hit: true },
    ]);
  });
  it("escapes regex characters", () => {
    expect(highlightParts("a+b", "")).toEqual([{ text: "a+b", hit: false }]);
    expect(highlightParts("C++ (HD)", "(hd)")).toEqual([
      { text: "C++ (", hit: false },
      { text: "HD", hit: true },
      { text: ")", hit: false },
    ]);
  });
});
