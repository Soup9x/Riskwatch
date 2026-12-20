import { describe, expect, it } from "vitest";
import { describeOffset, fromOffset, toOffset } from "./avsync";

describe("avsync", () => {
  it("turns early sound into a positive offset, late into negative", () => {
    expect(toOffset("early", 3)).toBe(3000);
    expect(toOffset("late", 1.25)).toBe(-1300);
    expect(toOffset("early", 0)).toBe(0);
    expect(toOffset("early", Number.NaN)).toBe(0);
    expect(toOffset("early", 25)).toBe(10000);
  });
  it("round-trips and describes", () => {
    expect(fromOffset(-1500)).toEqual({ timing: "late", seconds: 1.5 });
    expect(fromOffset(3000)).toEqual({ timing: "early", seconds: 3 });
    expect(describeOffset(3000)).toBe("Sound delayed 3.0 s");
    expect(describeOffset(-500)).toBe("Picture delayed 0.5 s");
    expect(describeOffset(0)).toBe("");
  });
});
