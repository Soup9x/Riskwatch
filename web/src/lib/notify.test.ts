import { describe, expect, it } from "vitest";
import { defaultTopicKeys, groupTopics, topicSummary } from "./notify";

const topics = [
  { key: "stream.started", label: "Stream started", group: "Streams", default: true, personal: false },
  { key: "stream.stopped", label: "Stream stopped", group: "Streams", default: false, personal: false },
  { key: "limit.user", label: "User limit", group: "Limits", default: true, personal: false },
  { key: "sports.game", label: "Game starting", group: "Sports", default: false, personal: false },
];

describe("notification topics", () => {
  it("groups in catalog order", () => {
    const g = groupTopics(topics);
    expect(g.map((x) => x.group)).toEqual(["Streams", "Limits", "Sports"]);
    expect(g[0]?.topics).toHaveLength(2);
  });
  it("picks defaults", () => {
    expect(defaultTopicKeys(topics)).toEqual(["stream.started", "limit.user"]);
  });
  it("summarises", () => {
    expect(topicSummary([], topics)).toBe("No topics selected");
    expect(topicSummary(["stream.started", "unknown"], topics)).toBe("Stream started, unknown");
    expect(topicSummary(["stream.started", "stream.stopped", "limit.user", "sports.game"], topics)).toBe(
      "Stream started, Stream stopped and 2 more",
    );
  });
});
