/** Helpers for picking provider groups, stored as a case-insensitive Go (RE2) pattern. */

/** escapeRe escapes text for use inside a regular expression. */
export function escapeRe(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

/** unescapeRe undoes escapeRe; null if the text has unescaped pattern characters. */
function unescapeRe(s: string): string | null {
  let out = "";
  for (let i = 0; i < s.length; i++) {
    const c = s[i]!;
    if (c === "\\") {
      const n = s[i + 1];
      if (n === undefined || !/[.*+?^${}()|[\]\\]/.test(n)) return null;
      out += n;
      i++;
    } else if (/[.*+?^${}()|[\]]/.test(c)) {
      return null;
    } else {
      out += c;
    }
  }
  return out;
}

/** exactPattern matches exactly these group names: ^A$|^B$. An empty list gives "" (every group). */
export function exactPattern(groups: string[]): string {
  return groups.map((g) => `^${escapeRe(g)}$`).join("|");
}

/** parseExact reads a pattern made by exactPattern back into group names, or null for any other pattern. */
export function parseExact(pattern: string): string[] | null {
  if (pattern === "") return [];
  const out: string[] = [];
  // Split on | that is not escaped.
  const parts = pattern.split(/(?<!\\)\|/);
  for (const p of parts) {
    if (!p.startsWith("^") || !p.endsWith("$") || p.endsWith("\\$")) return null;
    const name = unescapeRe(p.slice(1, -1));
    if (name === null) return null;
    out.push(name);
  }
  return out;
}

/** matchGroups returns the groups a pattern selects (case-insensitive, like the server), or null if the pattern is invalid here. */
export function matchGroups(pattern: string, groups: string[]): Set<string> | null {
  if (pattern === "") return new Set(groups);
  let re: RegExp;
  try {
    re = new RegExp(pattern, "i");
  } catch {
    return null;
  }
  return new Set(groups.filter((g) => re.test(g)));
}

export type GroupCount = { name: string; count: number };

/** mergeGroups adds up groups of several providers by name, largest first. */
export function mergeGroups(lists: GroupCount[][]): GroupCount[] {
  const m = new Map<string, number>();
  for (const l of lists) for (const g of l) m.set(g.name, (m.get(g.name) ?? 0) + g.count);
  return [...m.entries()].map(([name, count]) => ({ name, count })).sort((a, b) => b.count - a.count || a.name.localeCompare(b.name));
}
