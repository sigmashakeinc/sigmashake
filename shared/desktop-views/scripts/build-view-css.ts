// The shared CSS step of the Desktop views (setup splash and first-run wizard).
//
// Each native shell copies one CSS file for each view. This step writes that file:
//   tokens.css (canonical tokens, without its comments) + views.css (component subset) + <view>/index.css (the own rules of the view).
// The source CSS of a view holds no token block. The step puts the tokens in at bundle time.
// The result needs no @import, no remote font and no inline style, so the CSP of the shells does not change.
//
// Each shell calls writeViewCss from its scripts/bundle-views.ts:
//   writeViewCss(view, join(outdir, "index.css"));
// CLI: bun shared/desktop-views/scripts/build-view-css.ts <setup|wizard> <out-file>
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";

export const VIEWS = ["setup", "wizard"] as const;
export type ViewName = (typeof VIEWS)[number];

/** The repo root. This file is at shared/desktop-views/scripts/. */
export const MONO = resolve(import.meta.dir, "../../..");

/** The three parts of a view CSS. A part is a file path or the text of that file. */
export interface ViewCssParts {
  tokens: string;
  views: string;
  view: string;
}
export type ViewCssPaths = ViewCssParts;

/** The three source files of a view. */
export function viewCssPaths(view: string, root: string = MONO): ViewCssPaths {
  return {
    tokens: join(root, "shared", "design-tokens", "tokens.css"),
    views: join(root, "shared", "design-tokens", "views.css"),
    view: join(root, "shared", "desktop-views", view, "index.css"),
  };
}

/** Fail when a CSS text needs a second file or a network fetch. The CSP of the shells blocks both. */
export function assertSelfContained(css: string, label: string): void {
  if (/@import\b/.test(css)) {
    throw new Error(`${label}: @import is not allowed. The shell copies one CSS file.`);
  }
  if (/@font-face\b/.test(css)) {
    throw new Error(`${label}: @font-face is not allowed. No font file ships with the views.`);
  }
  if (/url\(\s*['"]?(?:https?:)?\/\//i.test(css)) {
    throw new Error(`${label}: a remote url() is not allowed. The CSP blocks it.`);
  }
}

/** Join the parts in order: tokens, views subset, own CSS. Pure, so the output is the same on every host. */
export function composeViewCss(_view: string, parts: ViewCssParts): string {
  return [parts.tokens.trimEnd(), parts.views.trimEnd(), parts.view.trimEnd()].join("\n\n") + "\n";
}

/**
 * Remove the CSS comments of a text. The header comment of tokens.css says "@import it".
 * That is prose, not a rule. It must not reach the final file, where a scan for @import reads it as a rule.
 */
export function stripCssComments(css: string): string {
  return css.replace(/\/\*[\s\S]*?\*\//g, "").replace(/^\s+/, "");
}

/** Remove the comments of a CSS text and the blank runs and trailing spaces that they leave. */
export function tidyCss(css: string): string {
  return stripCssComments(css).replace(/[ \t]+$/gm, "").replace(/\n{3,}/g, "\n\n");
}

function readSource(path: string): string {
  try {
    return readFileSync(path, "utf8");
  } catch (e) {
    throw new Error(`cannot read ${path}: ${e instanceof Error ? e.message : String(e)}`);
  }
}

/** Build the final CSS text of a view. */
export function buildViewCss(view: string, root: string = MONO): string {
  if (!(VIEWS as readonly string[]).includes(view)) throw new Error(`unknown view "${view}". Use one of: ${VIEWS.join(", ")}.`);
  const paths = viewCssPaths(view, root);
  const parts: ViewCssParts = {
    tokens: stripCssComments(readSource(paths.tokens)),
    views: tidyCss(readSource(paths.views)),
    view: tidyCss(readSource(paths.view)),
  };
  assertSelfContained(parts.tokens, "tokens.css");
  assertSelfContained(parts.views, "views.css");
  assertSelfContained(parts.view, `${view}/index.css`);
  return composeViewCss(view, parts);
}

/** Build the final CSS of a view and write it to outFile. */
export function writeViewCss(view: string, outFile: string, root: string = MONO): void {
  const css = buildViewCss(view, root);
  mkdirSync(dirname(outFile), { recursive: true });
  writeFileSync(outFile, css);
}

/** CLI entry. Returns the exit code. */
export function main(argv: string[], root: string = MONO): number {
  const [view, out] = argv;
  if (!view || !out) {
    console.error(`usage: bun build-view-css.ts <${VIEWS.join("|")}> <out-file>`);
    return 2;
  }
  try {
    writeViewCss(view, out, root);
  } catch (e) {
    console.error(e instanceof Error ? e.message : String(e));
    return 1;
  }
  console.log(`wrote ${out}`);
  return 0;
}

if (import.meta.main) process.exit(main(process.argv.slice(2)));
