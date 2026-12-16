import { useMemo, useState } from "react";
import { useGroupsOf } from "../api/queries";
import { exactPattern, matchGroups, mergeGroups, parseExact } from "../lib/groups";
import { ErrorText, Input } from "./ui";

/**
 * GroupPicker chooses provider groups from the selected provider's real
 * groups (searchable, with stream counts) and writes them as a pattern. A
 * custom pattern can still be typed; the list then shows what it selects.
 * providerId 0 means every provider.
 */
export function GroupPicker({
  label,
  hint,
  providerId,
  value,
  onChange,
  emptyMeans,
}: {
  label: string;
  hint?: string;
  providerId: number;
  value: string;
  onChange: (pattern: string) => void;
  /** What an empty selection means, e.g. "every group" or "no groups skipped". */
  emptyMeans: string;
}) {
  const { lists, pending, error } = useGroupsOf(providerId);
  const groups = useMemo(() => mergeGroups(lists), [lists]);
  const names = useMemo(() => groups.map((g) => g.name), [groups]);
  const exact = parseExact(value);
  const [custom, setCustom] = useState(exact === null);
  const [filter, setFilter] = useState("");
  const selected = useMemo(() => matchGroups(value, names), [value, names]);
  const chosen = exact ?? (selected ? [...selected] : []);
  const isAll = value === "";
  const shown = groups.filter((g) => !filter || g.name.toLowerCase().includes(filter.toLowerCase()));
  const streams = groups.filter((g) => !isAll && selected?.has(g.name)).reduce((n, g) => n + g.count, 0);

  const toggle = (name: string) => {
    const base = isAll ? [] : chosen;
    const next = base.includes(name) ? base.filter((n) => n !== name) : [...base, name];
    setCustom(false);
    onChange(exactPattern(next));
  };

  return (
    <div className="flex flex-col gap-1.5 text-sm">
      <div className="flex items-baseline gap-2">
        <span className="text-[13px] font-semibold text-fg/90">{label}</span>
        <span className="text-xs text-muted">
          {isAll ? emptyMeans : selected ? `${selected.size} group${selected.size === 1 ? "" : "s"}, ${streams.toLocaleString()} streams` : "pattern not valid"}
        </span>
        <button type="button" onClick={() => setCustom(!custom)} className="ml-auto text-xs text-muted underline decoration-border underline-offset-2 hover:text-fg">
          {custom ? "Pick from the list" : "Type a pattern"}
        </button>
      </div>
      {custom && (
        <Input value={value} onChange={(e) => onChange(e.target.value)} className="font-mono" placeholder="^F1|Formula|Motorsport" />
      )}
      <ErrorText error={error} />
      <div className="rounded-lg border border-border bg-field">
        <div className="flex items-center gap-2 border-b border-border px-2 py-1.5">
          <input
            type="search"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            placeholder={pending ? "Loading groups…" : `Search ${groups.length} groups…`}
            className="min-w-0 flex-1 bg-transparent text-sm text-fg placeholder:text-muted/70 focus:outline-none"
          />
          {!isAll && (
            <button type="button" onClick={() => onChange("")} className="text-xs text-muted hover:text-fg">
              Clear
            </button>
          )}
        </div>
        <ul className="max-h-52 overflow-y-auto py-1">
          {!pending && groups.length === 0 && <li className="px-3 py-2 text-xs text-muted">This provider lists no groups yet (refresh it first).</li>}
          {shown.map((g) => {
            const on = !isAll && !!selected?.has(g.name);
            return (
              <li key={g.name}>
                <label className="flex cursor-pointer items-center gap-2 px-3 py-1 hover:bg-panel-hover">
                  <input type="checkbox" checked={on} onChange={() => toggle(g.name)} className="h-4 w-4 accent-accent" />
                  <span className="min-w-0 flex-1 truncate">{g.name || "(no group)"}</span>
                  <span className="text-xs tabular-nums text-muted">{g.count.toLocaleString()}</span>
                </label>
              </li>
            );
          })}
        </ul>
      </div>
      {hint && <span className="text-xs text-muted">{hint}</span>}
    </div>
  );
}
