import { useCallback, useState } from "react";

/** readStored returns a remembered JSON value merged over its default (objects) or the default. */
export function readStored<T>(key: string, def: T): T {
  try {
    const raw = localStorage.getItem(key);
    if (raw === null) return def;
    const v = JSON.parse(raw) as unknown;
    if (def && typeof def === "object" && !Array.isArray(def) && v && typeof v === "object" && !Array.isArray(v)) {
      return { ...def, ...(v as Partial<T>) };
    }
    return typeof v === typeof def ? (v as T) : def;
  } catch {
    return def;
  }
}

/**
 * useStoredView is page state remembered in localStorage (filters, collapsed
 * sections). Patches merge into the object.
 */
export function useStoredView<T extends object>(key: string, def: T): [T, (patch: Partial<T>) => void] {
  const [view, setView] = useState<T>(() => readStored(key, def));
  const update = useCallback(
    (patch: Partial<T>) =>
      setView((v) => {
        const next = { ...v, ...patch };
        try {
          localStorage.setItem(key, JSON.stringify(next));
        } catch {
          // not remembered
        }
        return next;
      }),
    [key],
  );
  return [view, update];
}

/** toggled adds or removes a value from a list. */
export function toggled<T>(list: T[], v: T): T[] {
  return list.includes(v) ? list.filter((x) => x !== v) : [...list, v];
}
