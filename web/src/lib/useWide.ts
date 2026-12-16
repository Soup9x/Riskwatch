import { useSyncExternalStore } from "react";

/** WIDE is the width from which pages lay out in columns with a details pane beside them. */
export const WIDE = "(min-width: 1800px)";

function subscribe(query: string) {
  return (cb: () => void) => {
    const m = window.matchMedia(query);
    m.addEventListener("change", cb);
    return () => m.removeEventListener("change", cb);
  };
}

/** useMedia follows a CSS media query. */
export function useMedia(query: string): boolean {
  return useSyncExternalStore(
    subscribe(query),
    () => window.matchMedia(query).matches,
    () => false,
  );
}

/** useWide is true on wide screens (ultrawide monitors), where details open beside the list. */
export function useWide(): boolean {
  return useMedia(WIDE);
}
