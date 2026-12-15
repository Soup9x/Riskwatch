import type { NotificationTopic } from "../api/types";

/** groupTopics keeps catalog order and groups topics by their group label. */
export function groupTopics(topics: readonly NotificationTopic[]): { group: string; topics: NotificationTopic[] }[] {
  const out: { group: string; topics: NotificationTopic[] }[] = [];
  for (const t of topics) {
    let g = out.find((x) => x.group === t.group);
    if (!g) {
      g = { group: t.group, topics: [] };
      out.push(g);
    }
    g.topics.push(t);
  }
  return out;
}

/** defaultTopicKeys returns the keys preselected for a new destination. */
export function defaultTopicKeys(topics: readonly NotificationTopic[]): string[] {
  return topics.filter((t) => t.default).map((t) => t.key);
}

/** topicSummary is a short description of a destination's selection. */
export function topicSummary(keys: readonly string[], topics: readonly NotificationTopic[]): string {
  if (keys.length === 0) return "No topics selected";
  const labels = keys.map((k) => topics.find((t) => t.key === k)?.label ?? k);
  if (labels.length <= 2) return labels.join(", ");
  return `${labels.slice(0, 2).join(", ")} and ${labels.length - 2} more`;
}
