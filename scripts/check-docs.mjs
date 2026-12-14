// Check the tracked Markdown graph and the raw links used by setup agents.
import { execFileSync } from "node:child_process";
import { existsSync, readFileSync } from "node:fs";
import { posix } from "node:path";
import { fileURLToPath } from "node:url";

process.chdir(fileURLToPath(new URL("../", import.meta.url)));
const files = new Set(execFileSync("git", ["ls-files", "--cached", "--others", "--exclude-standard", "-z"], { encoding: "utf8" }).split("\0").filter(path => path && existsSync(path)));
const raw = "https://raw.githubusercontent.com/Neofox/relay-park/main/";
const read = file => readFileSync(file, "utf8").replace(/^```[^\n]*\n[\s\S]*?^```\s*$/gm, "");
const anchors = new Map();
function headings(file) {
  if (!anchors.has(file)) {
    const slugs = new Set();
    for (const [, title] of read(file).matchAll(/^#{1,6} (.+)$/gm)) {
      const base = title.trim().toLowerCase().replace(/\[([^\]]+)\]\([^)]+\)/g, "$1")
        .replace(/[^\p{L}\p{N}_ -]/gu, "").replaceAll(" ", "-");
      let slug = base;
      for (let n = 1; slugs.has(slug); n++) slug = base + "-" + n;
      slugs.add(slug);
    }
    anchors.set(file, slugs);
  }
  return anchors.get(file);
}

let checked = 0;
for (const file of files) {
  if (!file.endsWith(".md") && file !== "llms.txt") continue;
  for (const [, ref] of read(file).matchAll(/\]\(([^)\s]+)\)/g)) {
    if (!ref.startsWith(raw) && /^(?:\w+:|\/\/)/.test(ref)) continue;
    const [path, fragment] = decodeURIComponent(ref).split("#");
    let target = path.startsWith(raw) ? path.slice(raw.length) : path ? posix.join(posix.dirname(file), path) : file;
    if (target.endsWith("/") && !fragment && [...files].some(entry => entry.startsWith(target))) continue;
    checked++;
    if (!files.has(target) || (fragment && !headings(target).has(fragment))) {
      console.error(file, "→", ref);
      process.exitCode = 1;
    }
  }
}
console.log("Checked", checked, "documentation links.");
