import { useState } from "react";
import { Card } from "./ui";
import { logoSVG, saveTheme, savedTheme, THEMES, type Theme } from "../lib/theme";

/** AppearanceCard picks the colour theme for this browser. */
export function AppearanceCard() {
  const [current, setCurrent] = useState(() => savedTheme().id);
  const pick = (t: Theme) => {
    saveTheme(t.id);
    setCurrent(t.id);
  };
  return (
    <Card title="Appearance">
      <p className="mb-3 text-sm text-muted">Colour theme for this browser. Each device keeps its own choice.</p>
      <div role="radiogroup" aria-label="Colour theme" className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-5">
        {THEMES.map((t) => {
          const on = t.id === current;
          return (
            <button
              key={t.id}
              type="button"
              role="radio"
              aria-checked={on}
              aria-label={t.label}
              title={t.hint}
              onClick={() => pick(t)}
              className={`flex flex-col gap-2 rounded-xl border p-2 text-left transition-colors ${
                on ? "border-raised-line bg-raised" : "border-border hover:border-raised-line hover:bg-panel-hover"
              }`}
            >
              <ThemeSwatch t={t} />
              <span className="flex items-center justify-between gap-1 text-sm font-medium text-strong">
                {t.label}
                {on && <span className="text-xs font-normal text-muted">In use</span>}
              </span>
            </button>
          );
        })}
      </div>
    </Card>
  );
}

/** A small picture of the theme: page, a panel, the logo and a live badge. */
function ThemeSwatch({ t }: { t: Theme }) {
  return (
    <span className="flex h-16 items-center gap-2 overflow-hidden rounded-lg px-2.5" style={{ background: t.surface }}>
      <img src={"data:image/svg+xml," + encodeURIComponent(logoSVG(t.accent, t.onAccent))} alt="" className="h-8 w-7" />
      <span className="flex flex-1 flex-col gap-1.5 rounded-md p-1.5" style={{ background: t.panel }}>
        <span className="h-1.5 w-3/4 rounded-full bg-white/25" />
        <span className="w-fit rounded px-1 text-[9px] font-bold" style={{ background: t.accent, color: t.onAccent }}>
          LIVE
        </span>
      </span>
    </span>
  );
}
