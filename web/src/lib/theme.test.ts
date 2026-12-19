import { describe, expect, it } from "vitest";
import html from "../../index.html?raw";
import { DEFAULT_THEME, logoSVG, themeOf, THEMES } from "./theme";

describe("themes", () => {
  it("falls back to the default for unknown ids", () => {
    expect(themeOf("nope").id).toBe(DEFAULT_THEME);
    expect(themeOf(null).id).toBe("havron");
    expect(themeOf("cobalt").label).toBe("Cobalt");
  });

  it("lists every other theme in the start-up script", () => {
    const others = THEMES.filter((t) => t.id !== DEFAULT_THEME).map((t) => t.id);
    const ids = /\^\(([a-z|]+)\)\$/.exec(html)?.[1]?.split("|");
    expect(ids?.sort()).toEqual([...others].sort());
  });

  it("draws the logo in the given colours", () => {
    const svg = logoSVG("#f26b1d", "#16181d");
    expect(svg).toContain('fill="#f26b1d"');
    expect(svg).toContain('stroke="#16181d"');
  });
});
