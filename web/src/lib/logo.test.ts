import { describe, expect, it } from "vitest";
import { logoSrc } from "./logo";

describe("logoSrc", () => {
  it.each([
    ["http://provider.test:8080/images/a.png?x=1&y=2", "/api/v1/logo?url=http%3A%2F%2Fprovider.test%3A8080%2Fimages%2Fa.png%3Fx%3D1%26y%3D2"],
    [" HTTPS://cdn.test/b.svg ", "/api/v1/logo?url=HTTPS%3A%2F%2Fcdn.test%2Fb.svg"],
    ["data:image/png;base64,AAAA", "data:image/png;base64,AAAA"],
    ["//provider.test/c.png", ""],
    ["javascript:alert(1)", ""],
    ["", ""],
  ])("%s", (raw, want) => {
    expect(logoSrc(raw)).toBe(want);
  });
});
