// Writes dist/licences-web.txt with the licences of everything in the built
// app. The `licences` command in the folder above adds the server's.
import { existsSync, readFileSync, readdirSync } from "node:fs";
import { dirname, join } from "node:path";
import type { Plugin } from "vite";

// These only reach the app through its styles, which don't show as modules.
const styles = ["tailwindcss", "@fontsource-variable/figtree"];
const starts = /^(licen[sc]e|copying|notice|unlicense)/i;

/** The folder of the package a file belongs to. */
function home(file: string) {
  for (let dir = dirname(file); dir.includes("node_modules"); dir = dirname(dir)) {
    const about = join(dir, "package.json");
    if (existsSync(about) && JSON.parse(readFileSync(about, "utf8")).name) return dir;
  }
}

export function licences(): Plugin {
  return {
    name: "licences",
    apply: "build",
    generateBundle() {
      const homes = new Set(styles.map((s) => join(import.meta.dirname, "node_modules", s)));
      for (const id of this.getModuleIds()) {
        const file = id.replace(/^\0/, "").replace(/\?.*$/, "");
        const dir = file.includes("node_modules") && home(file);
        if (dir) homes.add(dir);
      }
      const texts = new Map<string, string[]>();
      const bare: string[] = [];
      for (const dir of homes) {
        const about = JSON.parse(readFileSync(join(dir, "package.json"), "utf8"));
        const name = `${about.name} ${about.version} (${about.license ?? "see its text"})`;
        const files = readdirSync(dir).filter((f) => starts.test(f));
        if (!files.length) bare.push(`${name} https://www.npmjs.com/package/${about.name}`);
        for (const f of files) {
          const text = readFileSync(join(dir, f), "utf8").trim();
          const names = texts.get(text) ?? [];
          if (!names.includes(name)) texts.set(text, [...names, name]);
        }
      }
      const line = `\n${"=".repeat(78)}\n`;
      let out = [...texts].map(([text, names]) => `${line}${names.sort().join("\n")}\n${"-".repeat(78)}\n${text}\n`).sort().join("");
      if (bare.length) out += `${line}These name their licence but come without its text:\n${bare.sort().join("\n")}\n`;
      this.emitFile({ type: "asset", fileName: "licences-web.txt", source: out });
    },
  };
}
