import { describe, expect, it } from "vitest";
import { exactPattern, matchGroups, mergeGroups, parseExact } from "./groups";

describe("group patterns", () => {
  it("round-trips exact group lists", () => {
    const groups = ["F1 Events", "US| Sports (HD)", "a.b", ""];
    const p = exactPattern(groups);
    expect(parseExact(p)).toEqual(groups);
    expect(parseExact("")).toEqual([]);
  });

  it("treats other patterns as custom", () => {
    expect(parseExact("^F1|Formula")).toBeNull();
    expect(parseExact("sports")).toBeNull();
    expect(parseExact("^F1.*$")).toBeNull();
  });

  it("previews what a pattern selects", () => {
    const groups = ["F1 Events", "Formula E", "NBA", "Motorsport"];
    expect([...matchGroups("^f1|formula", groups)!]).toEqual(["F1 Events", "Formula E"]);
    expect(matchGroups("", groups)!.size).toBe(4);
    expect(matchGroups("(", groups)).toBeNull();
    expect([...matchGroups(exactPattern(["NBA"]), groups)!]).toEqual(["NBA"]);
  });

  it("merges providers' groups", () => {
    expect(
      mergeGroups([
        [
          { name: "A", count: 1 },
          { name: "B", count: 5 },
        ],
        [{ name: "A", count: 9 }],
      ]),
    ).toEqual([
      { name: "A", count: 10 },
      { name: "B", count: 5 },
    ]);
  });
});
