import { describe, expect, it } from "vitest";
import { playLinks } from "./play";

describe("playLinks", () => {
  it("fills in the channel id", () => {
    expect(playLinks("http://tv.test:9191/o/abc/stream/{channel_id}.ts", 42)).toEqual({
      stream: "http://tv.test:9191/o/abc/stream/42.ts",
      playlist: "http://tv.test:9191/o/abc/channel/42.m3u",
    });
  });
});
