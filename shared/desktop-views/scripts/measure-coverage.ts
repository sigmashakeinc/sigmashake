// Merged coverage of setup/index.ts and wizard/index.ts. Run it through the gate:
//   bun run gate:test bun shared/desktop-views/scripts/measure-coverage.ts [--min=90]
// `bun test --coverage` shows these two files with a low number. The reason: the tests import each file many times
// (`index.ts?tag`), and bun keeps only the last instance of a file. This script runs the setup and wizard tests with
// coverage-split.preload.ts. Each instance gets its own copy. The script then merges the instances: a line or a
// function is covered when any instance ran it. The exit code is not 0 when a line or function value is below --min.
// The function value is an estimate: a function counts as covered when its first body line ran in any instance.
import { mkdtempSync, readdirSync, readFileSync, rmdirSync, unlinkSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

type TypeScript = typeof import("typescript");

const KINDS = ["setup", "wizard"] as const;

export interface Row {
  path: string;
  funcs: number;
  lines: number;
  unc: Set<number>;
}

/** Read the rows of the bun text coverage table. */
export function parseRows(text: string): Row[] {
  const rows: Row[] = [];
  for (const raw of text.split("\n")) {
    const m = /^\s*(\S.*?)\s+\|\s+([\d.]+)\s+\|\s+([\d.]+)\s+\|\s*(.*)$/.exec(raw);
    if (!m) continue;
    const unc = new Set<number>();
    for (const part of (m[4] ?? "").split(",").map((s) => s.trim()).filter(Boolean)) {
      const [a, b] = part.split("-").map(Number) as [number, number | undefined];
      for (let i = a; i <= (b ?? a); i++) unc.add(i);
    }
    rows.push({ path: m[1] as string, funcs: Number(m[2]), lines: Number(m[3]), unc });
  }
  return rows;
}

export interface Merged {
  rows: number;
  linesTotal: number;
  linesCovered: number;
  fnsTotal: number;
  fnsCovered: number;
}

/** First body line of each function in the source. */
export function functionLines(ts: TypeScript, source: string): number[] {
  const sf = ts.createSourceFile("index.ts", source, ts.ScriptTarget.ES2022, true);
  const found: number[] = [];
  const visit = (n: import("typescript").Node) => {
    if (ts.isFunctionDeclaration(n) || ts.isFunctionExpression(n) || ts.isArrowFunction(n) || ts.isMethodDeclaration(n)) {
      const body = n.body;
      if (body) {
        const first = ts.isBlock(body) ? (body.statements[0] ?? body) : body;
        found.push(sf.getLineAndCharacterOfPosition(first.getStart(sf)).line + 1);
      }
    }
    ts.forEachChild(n, visit);
  };
  visit(sf);
  return found;
}

/** Merge the instance rows of one view. A line is covered when any instance ran it. */
export function mergeKind(rows: Row[], kind: string, fnLines: number[]): Merged {
  const mine = rows.filter(
    (r) => new RegExp(`(^|/)${kind}-index-\\d+\\.ts`).test(r.path) || r.path.endsWith(`desktop-views/${kind}/index.ts`),
  );
  const empty: Merged = { rows: 0, linesTotal: 0, linesCovered: 0, fnsTotal: fnLines.length, fnsCovered: 0 };
  const base = [...mine].sort((a, b) => a.lines - b.lines)[0];
  if (!base) return empty;
  // The row with the most uncovered lines gives the count of executable lines.
  const total = base.lines >= 100 ? 0 : Math.round(base.unc.size / (1 - base.lines / 100));
  let both = new Set(base.unc);
  for (const r of mine) both = new Set([...both].filter((n) => r.unc.has(n)));
  return {
    rows: mine.length,
    linesTotal: total,
    linesCovered: total - both.size,
    fnsTotal: fnLines.length,
    fnsCovered: fnLines.filter((n) => !both.has(n)).length,
  };
}

const pct = (covered: number, total: number) => (total === 0 ? 100 : (covered / total) * 100);

/** Remove the files of one scratch directory, then the directory. No recursive delete. */
function removeScratch(dir: string) {
  for (const name of readdirSync(dir)) unlinkSync(join(dir, name));
  rmdirSync(dir);
}

async function main() {
  const minArg = process.argv.find((a) => a.startsWith("--min="));
  const min = minArg ? Number(minArg.slice("--min=".length)) : 90;
  const root = resolve(import.meta.dir, "../../..");
  const ts = (await import(join(root, "sigmashake-gov/node_modules/typescript/lib/typescript.js"))) as TypeScript;
  const copies = mkdtempSync(join(tmpdir(), "dv-cov-copies-"));
  let code = 0;
  try {
    const run = Bun.spawnSync(
      [
        process.execPath,
        "test",
        "--preload",
        join(import.meta.dir, "coverage-split.preload.ts"),
        "--coverage",
        "--coverage-reporter=text",
        ...KINDS.map((k) => `shared/desktop-views/${k}`),
      ],
      { cwd: root, env: { ...process.env, SPLIT_OUT: copies, SPLIT_ROOT: root } },
    );
    const output = `${run.stdout.toString()}\n${run.stderr.toString()}`;
    if (run.exitCode !== 0) {
      console.error(output);
      console.error(`measure-coverage: bun test exited with code ${run.exitCode}`);
      code = run.exitCode || 1;
    } else {
      const rows = parseRows(output);
      for (const kind of KINDS) {
        const source = readFileSync(join(root, "shared/desktop-views", kind, "index.ts"), "utf8");
        const m = mergeKind(rows, kind, functionLines(ts, source));
        const lines = pct(m.linesCovered, m.linesTotal);
        const fns = pct(m.fnsCovered, m.fnsTotal);
        console.log(
          `${kind}/index.ts (${m.rows} instances): lines ${lines.toFixed(2)}% (${m.linesCovered}/${m.linesTotal}), functions ${fns.toFixed(2)}% (${m.fnsCovered}/${m.fnsTotal}, estimate)`,
        );
        if (m.rows === 0 || lines < min || fns < min) {
          console.error(`measure-coverage: ${kind}/index.ts is below ${min}`);
          code = 1;
        }
      }
    }
  } finally {
    removeScratch(copies);
  }
  process.exit(code);
}

if (import.meta.main) await main();
