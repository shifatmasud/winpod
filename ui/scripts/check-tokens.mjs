// Token lint: no plain CSS borders anywhere in the WinPod UI.
// Allowed: `border: none` / `border: "none"` / `border: 'none'` resets
// (the Shade-DS getBorder1px technique returns exactly that), borderRadius,
// and the exact-copy RippleLayer's borderWidth/borderStyle ring animation.
// Everything else must go through theme getBorder1px (diffused) tokens.
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL("../src", import.meta.url));
const files = [];
const walk = (dir) => {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) walk(p);
    else if (/\.(ts|tsx|css)$/.test(name)) files.push(p);
  }
};
walk(root);

let failures = 0;
for (const file of files) {
  const lines = readFileSync(file, "utf8").split("\n");
  lines.forEach((line, i) => {
    // CSS `border:` / `border-top:` etc. and JS `border:` style keys.
    const m = line.match(/(^|[\s{;])border(-top|-right|-bottom|-left)?\s*:\s*([^;,}]+)/);
    if (!m) return;
    const value = m[3].trim().replace(/["']/g, "").replace(/\s+as const$/, "");
    if (value === "none") return;
    // theme.ts `border: shadeTokens...` is a token alias, not a CSS border.
    if (file.endsWith("theme.ts") && value.startsWith("shadeTokens")) return;
    // theme-shim `border: {` is the token namespace object.
    if (value === "{") return;
    console.error(`${relative(root, file)}:${i + 1}: plain border not allowed: ${line.trim()}`);
    failures++;
  });
}

if (failures) {
  console.error(`check-tokens: ${failures} plain border(s). Use getBorder1px diffused tokens.`);
  process.exit(1);
}
console.log(`check-tokens: ok (${files.length} files, no plain CSS borders)`);
