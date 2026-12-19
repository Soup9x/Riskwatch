/** watchClass styles a Watch link: solid red for something live, an
 * outline (ghost) for a game that hasn't started, so live stands out. */
export function watchClass(compact: boolean, ghost: boolean): string {
  const size = compact ? "px-2.5 py-0.5 text-xs" : "px-3.5 py-1.5 text-sm";
  const tone = ghost
    ? "border border-border text-fg hover:border-raised-line hover:bg-panel-hover hover:text-strong"
    : "border border-transparent bg-accent text-on-accent shadow-sm shadow-accent/30 hover:bg-accent-hover";
  return `inline-flex shrink-0 items-center gap-1.5 rounded-full font-semibold transition-colors ${size} ${tone}`;
}
