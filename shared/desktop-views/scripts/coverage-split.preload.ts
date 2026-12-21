// Coverage measurement only. measure-coverage.ts loads this file with `bun test --preload`.
// The view tests import `index.ts?tag` many times. The module mounts when it loads and keeps state, so each test needs its own instance.
// Bun lists one coverage row per file path and keeps only the last instance of a file.
// This plugin gives each `?tag` import its own copy of the file. Bun then lists each instance.
// The copies must exist before the first import: the bun resolver caches the directory listing.
import { plugin } from "bun";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { basename, dirname, join, resolve } from "node:path";

const OUT = process.env.SPLIT_OUT as string;
const ROOT = process.env.SPLIT_ROOT as string;
const POOL = Number(process.env.SPLIT_POOL ?? "200");
mkdirSync(OUT, { recursive: true });

const KINDS = ["setup", "wizard"];
const next: Record<string, number> = { setup: 0, wizard: 0 };
const copyName = (kind: string, n: number) => join(OUT, `${kind}-index-${String(n).padStart(3, "0")}.ts`);

for (const kind of KINDS) {
  const abs = join(ROOT, "shared/desktop-views", kind, "index.ts");
  // A copy lives in another directory, so each relative import becomes an absolute path.
  // The copy keeps the line numbers of the original.
  const src = readFileSync(abs, "utf8").replace(
    /(from\s+")(\.{1,2}\/[^"]+)(")/g,
    (_m, a: string, p: string, c: string) => `${a}${resolve(dirname(abs), p)}${c}`,
  );
  for (let i = 0; i < POOL; i++) writeFileSync(copyName(kind, i), src);
}

plugin({
  name: "split-instances",
  setup(build) {
    build.onResolve({ filter: /\/index\.ts\?.+$/ }, (args) => {
      const rel = args.path.split("?")[0] as string;
      const kind = basename(dirname(resolve(dirname(args.importer), rel)));
      const n = next[kind];
      if (n === undefined) return undefined;
      if (n >= POOL) throw new Error(`the copy pool of ${kind} is empty: set SPLIT_POOL above ${POOL}`);
      next[kind] = n + 1;
      return { path: copyName(kind, n), namespace: "file" };
    });
  },
});
