#!/usr/bin/env bun

import { mkdir, rm } from "node:fs/promises";
import { join, resolve } from "node:path";
import { writeViewCss } from "../../shared/desktop-views/scripts/build-view-css";

const SCRIPT_DIR = import.meta.dir;
const DESKTOP_WIN = resolve(SCRIPT_DIR, "..");
const MONO = resolve(DESKTOP_WIN, "..");
const VIEWS_SRC = join(MONO, "shared", "desktop-views");
const VIEWS_OUT = join(DESKTOP_WIN, "src", "SigmaShake.Desktop", "views");

export const FRAMEWORK_SHIM = join(
  MONO,
  "sigmashake-framework",
  "generated",
  "ts",
  "desktopview.generated.ts",
);

export const desktopViewAlias: import("bun").BunPlugin = {
  name: "desktop-view-alias",
  setup(build) {
    build.onResolve({ filter: /^desktopview$/ }, () => ({ path: FRAMEWORK_SHIM }));
  },
};

export const VIEW_CSP =
  "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; object-src 'none'";

const CSP_META_RE = /\s*<meta\s+http-equiv="Content-Security-Policy"[^>]*>/gi;
const CHARSET_META_RE = /<meta\s+charset=[^>]*>/i;
const HEAD_OPEN_RE = /<head(\s[^>]*)?>/i;
const INLINE_CODE_RE = /<script(\s[^>]*)?>\s*[^<\s]|<style[\s>]|\sstyle\s*=|\son[a-z]+\s*=/is;

export function findInlineCode(html: string): string | null {
  const m = INLINE_CODE_RE.exec(html);
  return m ? m[0] : null;
}

export function injectCspMeta(html: string): string {
  const tag = `\n    <meta http-equiv="Content-Security-Policy" content="${VIEW_CSP}" />`;
  const clean = html.replace(CSP_META_RE, "");
  const charset = CHARSET_META_RE.exec(clean);
  if (charset) {
    const at = charset.index + charset[0].length;
    return clean.slice(0, at) + tag + clean.slice(at);
  }
  const head = HEAD_OPEN_RE.exec(clean);
  if (!head) {
    throw new Error("cannot add the CSP meta tag: the page has no head element");
  }
  const at = head.index + head[0].length;
  return clean.slice(0, at) + tag + clean.slice(at);
}

const ENTRYPOINTS: Array<{ view: string; entry: string }> = [
  { view: "setup", entry: join(VIEWS_SRC, "setup", "index.ts") },
  { view: "wizard", entry: join(VIEWS_SRC, "wizard", "index.ts") },
];

async function bundleView(view: string, entry: string): Promise<void> {
  const outdir = join(VIEWS_OUT, view);
  await rm(outdir, { recursive: true, force: true });
  await mkdir(outdir, { recursive: true });

  const result = await Bun.build({
    entrypoints: [entry],
    outdir,
    target: "browser",
    format: "esm",
    minify: false,
    naming: "index.[ext]",
    plugins: [desktopViewAlias],
  });

  if (!result.success) {
    for (const log of result.logs) console.error(log);
    throw new Error(`Bun.build failed for view "${view}"`);
  }

  const srcDir = join(VIEWS_SRC, view);
  const html = await Bun.file(join(srcDir, "index.html")).text();
  const inline = findInlineCode(html);
  if (inline !== null) {
    throw new Error(`view "${view}" has inline code that the CSP blocks: ${inline.trim()}`);
  }
  await Bun.write(join(outdir, "index.html"), injectCspMeta(html));
  writeViewCss(view, join(outdir, "index.css"));

  console.log(`bundled ${view} -> ${join(outdir, "index.js")} (+ index.html, index.css)`);
}

async function main(): Promise<void> {
  if (!(await Bun.file(FRAMEWORK_SHIM).exists())) {
    throw new Error(`generated desktopview module missing: ${FRAMEWORK_SHIM}`);
  }
  for (const { view, entry } of ENTRYPOINTS) {
    if (!(await Bun.file(entry).exists())) {
      throw new Error(`view entry missing: ${entry} (is shared/desktop-views present?)`);
    }
    await bundleView(view, entry);
  }
  console.log("views bundled into src/SigmaShake.Desktop/views/");
}

if (import.meta.main) {
  main().catch((e) => {
    console.error(e);
    process.exit(1);
  });
}
