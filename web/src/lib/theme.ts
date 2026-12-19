// Colour themes. Each theme is a set of CSS variables in index.css
// (`:root[data-theme="<id>"]`); the default one (Havron) is the @theme block
// itself, so it needs no attribute. The choice is per browser, kept in
// localStorage and applied by an inline script in index.html before the first
// paint, so a page load never flashes the default colours.

export type ThemeId = "havron" | "oled" | "crimson" | "cobalt" | "violet";

export interface Theme {
  id: ThemeId;
  label: string;
  hint: string;
  /** Swatch colours for the picker: page, panel, accent, text on accent. */
  surface: string;
  panel: string;
  accent: string;
  onAccent: string;
}

export const THEMES: Theme[] = [
  { id: "havron", label: "Havron", hint: "Havron orange on charcoal (default)", surface: "#0b0c0f", panel: "#13151a", accent: "#f26b1d", onAccent: "#16181d" },
  { id: "oled", label: "Havron OLED", hint: "Havron orange on pure black, for OLED screens", surface: "#000000", panel: "#0b0b0d", accent: "#f26b1d", onAccent: "#16181d" },
  { id: "crimson", label: "Crimson", hint: "The original black and dark red", surface: "#09090b", panel: "#121215", accent: "#b91c1c", onAccent: "#ffffff" },
  { id: "cobalt", label: "Cobalt", hint: "Blue on charcoal", surface: "#0a0c10", panel: "#12151b", accent: "#2563eb", onAccent: "#ffffff" },
  { id: "violet", label: "Violet", hint: "Purple on charcoal", surface: "#0c0b10", panel: "#15131b", accent: "#7c3aed", onAccent: "#ffffff" },
];

export const DEFAULT_THEME: ThemeId = "havron";
export const THEME_KEY = "riskwatch.theme";

export function themeOf(id: string | null | undefined): Theme {
  return THEMES.find((t) => t.id === id) ?? THEMES.find((t) => t.id === DEFAULT_THEME)!;
}

export function savedTheme(): Theme {
  try {
    return themeOf(localStorage.getItem(THEME_KEY));
  } catch {
    return themeOf(null);
  }
}

/** The logo (Riskwatch's eye in a hexagon, after Havron's H) as SVG markup. */
export function logoSVG(accent: string, ink: string): string {
  return (
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 104 120">` +
    `<path d="${HEX_PATH}" fill="${accent}" stroke="${accent}" stroke-width="8" stroke-linejoin="round"/>` +
    `<g transform="${EYE_TRANSFORM}" fill="none" stroke="${ink}" stroke-width="3.3" stroke-linejoin="round">` +
    `<path d="${EYE_PATH}"/><circle cx="12" cy="12" r="3.3" fill="${ink}" stroke="none"/></g></svg>`
  );
}

// Shared with icons.tsx (HexLogo) so the favicon and the sidebar never differ.
export const HEX_PATH = "M52 4.62 99.96 32.69v54.62L52 115.38 4.04 87.31V32.69Z";
export const EYE_PATH = "M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12z";
export const EYE_TRANSFORM = "translate(17.8 25.8) scale(2.85)";

/** Applies a theme to the page: CSS variables, browser chrome colour and favicon. */
export function applyTheme(t: Theme) {
  const root = document.documentElement;
  if (t.id === DEFAULT_THEME) root.removeAttribute("data-theme");
  else root.setAttribute("data-theme", t.id);
  document.querySelector('meta[name="theme-color"]')?.setAttribute("content", t.surface);
  const icon = document.querySelector<HTMLLinkElement>('link[rel="icon"]');
  if (icon) icon.href = t.id === DEFAULT_THEME ? "/favicon.svg" : "data:image/svg+xml," + encodeURIComponent(logoSVG(t.accent, t.onAccent));
}

export function saveTheme(id: ThemeId) {
  try {
    if (id === DEFAULT_THEME) localStorage.removeItem(THEME_KEY);
    else localStorage.setItem(THEME_KEY, id);
  } catch {
    // Private mode: the choice lasts for this page only.
  }
  applyTheme(themeOf(id));
}
