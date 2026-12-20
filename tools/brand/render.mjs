// Draws every Riskwatch brand image from one logo: the eye in a hexagon, after
// Havron Technology's H (Havron orange #f26b1d, ink #16181d). Run from the
// repository root with Playwright and Chromium available and the Inter font
// installed (Oxanium comes from web/src/assets/fonts):
//
//   node tools/brand/render.mjs
//
// It rewrites web/public (favicon.svg, app icons), the Roku images, the
// Android TV launcher icon and banner, and the Apple TV icon layers and top
// shelf images. Keep the mark in step with web/src/lib/theme.ts (logoSVG).
import { readFileSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";

// require() so a global Playwright install (NODE_PATH) is found too.
const { chromium } = createRequire(import.meta.url)("playwright");

const ORANGE = "#f26b1d";
const INK = "#16181d";
const BG = "#0b0c0f";
const HEX = "M52 4.62 99.96 32.69v54.62L52 115.38 4.04 87.31V32.69Z";
const EYE = "M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12z";

const mark = (h) =>
  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 104 120" height="${h}" width="${(h * 104) / 120}">` +
  `<path d="${HEX}" fill="${ORANGE}" stroke="${ORANGE}" stroke-width="8" stroke-linejoin="round"/>` +
  `<g transform="translate(17.8 25.8) scale(2.85)" fill="none" stroke="${INK}" stroke-width="3.3" stroke-linejoin="round">` +
  `<path d="${EYE}"/><circle cx="12" cy="12" r="3.3" fill="${INK}" stroke="none"/></g></svg>`;

writeFileSync(
  "web/public/favicon.svg",
  mark(120).replace(/ height="120" width="[\d.]+"/, "") + "\n",
);

// A centred mark on a background (none = transparent).
const icon = (w, h, markH, bg) =>
  `<div style="width:${w}px;height:${h}px;display:flex;align-items:center;justify-content:center;background:${bg}">${mark(markH)}</div>`;

// The mark beside the wordmark, centred, in Havron's horizontal proportions
// (X = icon height: gap 0.25 X, text 0.5 X): Oxanium Bold, caps, 0.05 em.
const OXANIUM = readFileSync("web/src/assets/fonts/oxanium-latin.woff2").toString("base64");
const FONT = `<style>@font-face{font-family:Oxanium;font-weight:600 700;src:url(data:font/woff2;base64,${OXANIUM}) format("woff2")}</style>`;
const lockup = (w, h, markH, bg) =>
  `<div style="width:${w}px;height:${h}px;display:flex;align-items:center;justify-content:center;gap:${markH * 0.25}px;background:${bg}">` +
  `${mark(markH)}<span style="font:700 ${markH * 0.5}px Oxanium;letter-spacing:0.05em;text-transform:uppercase;color:#ffffff">Riskwatch</span></div>`;

// The Apple TV icon's back layer: charcoal with a faint orange glow.
const back = (w, h) =>
  `<div style="width:${w}px;height:${h}px;background:radial-gradient(ellipse at 50% 45%, #2a1a10 0%, #14151a 55%, ${BG} 100%)"></div>`;

const shots = [
  ["web/public/icon-192.png", icon(192, 192, 150, BG)],
  ["web/public/icon-512.png", icon(512, 512, 400, BG)],
  // Maskable: the mark stays inside the central 80% circle.
  ["web/public/icon-maskable-512.png", icon(512, 512, 300, BG)],
  ["web/public/apple-touch-icon.png", icon(180, 180, 128, BG)],
  ["tv/roku/images/icon_focus_fhd.png", lockup(540, 405, 120, BG)],
  ["tv/roku/images/icon_focus_hd.png", lockup(290, 218, 64, BG)],
  ["tv/roku/images/splash_fhd.png", lockup(1920, 1080, 150, BG)],
  ["tv/roku/images/splash_hd.png", lockup(1280, 720, 100, BG)],
  ["tv/android/app/src/main/res/mipmap-xhdpi/ic_launcher.png", icon(96, 96, 80, "transparent")],
  ["tv/android/app/src/main/res/drawable/banner.png", lockup(320, 180, 60, BG)],
];

const apple = "tv/apple/Riskwatch/Assets.xcassets/App Icon & Top Shelf Image.brandassets";
for (const [stack, w, h, scales] of [
  ["App Icon", 400, 240, [1, 2]],
  ["App Icon - App Store", 1280, 768, [1]],
]) {
  for (const s of scales) {
    const suffix = s > 1 ? `@${s}x` : "";
    const dir = `${apple}/${stack}.imagestack`;
    shots.push([`${dir}/Back.imagestacklayer/Content.imageset/back${suffix}.png`, back(w * s, h * s)]);
    shots.push([`${dir}/Front.imagestacklayer/Content.imageset/front${suffix}.png`, icon(w * s, h * s, h * s * 0.62, "transparent")]);
  }
}
for (const [set, w, h] of [
  ["Top Shelf Image", 1920, 720],
  ["Top Shelf Image Wide", 2320, 720],
]) {
  shots.push([`${apple}/${set}.imageset/shelf.png`, lockup(w, h, h * 0.3, BG)]);
  shots.push([`${apple}/${set}.imageset/shelf@2x.png`, lockup(w * 2, h * 2, h * 0.6, BG)]);
}

const browser = await chromium.launch();
const page = await browser.newPage();
for (const [path, html] of shots) {
  await page.setContent(`${FONT}<body style="margin:0">${html}</body>`);
  await page.evaluate(() => document.fonts.ready);
  const el = await page.$("body > div");
  await el.screenshot({ path, omitBackground: true });
  console.log(path);
}
await browser.close();
