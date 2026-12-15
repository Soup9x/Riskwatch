/** move returns a copy of list with the item at from moved to to. */
export function move<T>(list: readonly T[], from: number, to: number): T[] {
  if (from < 0 || from >= list.length || to < 0 || to >= list.length || from === to) return [...list];
  const out = [...list];
  const item = out.splice(from, 1)[0] as T;
  out.splice(to, 0, item);
  return out;
}

/** toggle adds or removes id from a set, returning a new set. */
export function toggle<T>(set: ReadonlySet<T>, id: T): Set<T> {
  const out = new Set(set);
  if (out.has(id)) out.delete(id);
  else out.add(id);
  return out;
}

/** highlightParts splits text into parts, marking those that match any search word. */
export function highlightParts(text: string, query: string): { text: string; hit: boolean }[] {
  const words = query
    .toLowerCase()
    .split(/[^\p{L}\p{N}]+/u)
    .filter(Boolean)
    .map((w) => w.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"));
  if (words.length === 0) return [{ text, hit: false }];
  const re = new RegExp(`(${words.join("|")})`, "giu");
  return text
    .split(re)
    .filter((p) => p !== "")
    .map((p) => ({ text: p, hit: words.some((w) => new RegExp(`^${w}$`, "iu").test(p)) }));
}
