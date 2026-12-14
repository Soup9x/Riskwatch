// Vite empties dist/ on build. Recreate the placeholder that keeps the
// directory in git, so `go build` (which embeds dist/) works on a fresh clone.
import { writeFileSync } from "node:fs";
writeFileSync(new URL("../dist/.keep", import.meta.url), "");
