import {createHash} from 'node:crypto';
import {existsSync, mkdirSync, readdirSync, readFileSync, renameSync, rmSync, statSync, writeFileSync} from 'node:fs';
import {dirname, join, resolve} from 'node:path';
import type {Dirent} from 'node:fs';

export const SPA_STAMP_RELATIVE = 'go/internal/server/spa/embed-source.stamp';
export const SPA_BUILD_FINGERPRINT_RELATIVE = 'public/spa-source.fingerprint';
export const SPA_EMBED_DIR_RELATIVE = 'go/internal/server/spa';
export const CHANGELOG_COPY_RELATIVE = 'go/internal/changelog/CHANGELOG.md';

const FINGERPRINT_VERSION = 'v1';
const STAMP_RE = /^ssg-spa-source-stamp:v1:([0-9a-f]{64}):([0-9a-f]{64})\s*$/;
const BUILD_FP_RE = /^ssg-spa-build-fingerprint:v2:([0-9a-f]{64}):([0-9a-f]{64})\s*$/;

export const CONFIG_FILES = [
  'vite.config.ts',
  'vite.reactbits-patches.ts',
  'tsconfig.json',
  'package.json',
  'bun.lock',
  'go/scripts/embed-spa.sh',
  'scripts/spa-source-stamp.ts',
] as const;
export const EXTERNAL_FILES = [
  '../shared/design-tokens/tokens.css',
  '../shared/design-tokens/console-tokens.css',
  '../shared/design-tokens/shell.css',
  '../sigmashake-design/shell.css',
  '../sigmashake-design/console-shell.css',
  '../sigmashake-design/tsconfig.json',
  '../shared/sigmabots/looks.ts',
  '../shared/sigmabots/tsconfig.json',
  '../sigmashake-framework/generated/ts/ssfw.generated.ts',
  '../sigmashake-framework/generated/ts/ssfw.live.generated.ts',
] as const;
const SOURCE_DIRS = ['src/client'] as const;
const VENDOR_DIRS = ['../sigmashake-design/vendor/react-bits', '../sigmashake-design/vendor/hugeicons'] as const;

const SKIP_DIRS = new Set(['node_modules', '.git']);

interface InputFile {
  rel: string;
  abs: string;
  present: boolean;
}

function walkByName(a: {name: string}, b: {name: string}): number {
  return a.name < b.name ? -1 : a.name > b.name ? 1 : 0;
}

function walkIsDirSymlink(abs: string): boolean {
  try {
    return statSync(abs).isDirectory();
  } catch {
    return false;
  }
}

function walkEntry(e: Dirent, abs: string, rel: string, out: {rel: string; abs: string}[]): void {
  if (SKIP_DIRS.has(e.name) && (e.isDirectory() || e.isSymbolicLink())) return;
  if (e.isFile() && e.name === '.DS_Store') return;
  if (e.isSymbolicLink()) {
    if (walkIsDirSymlink(abs)) throw new Error(`spa-source-stamp: directory symlink under an input root: ${rel}`);
    out.push({rel, abs});
  } else if (e.isDirectory()) {
    walk(abs, rel, out);
  } else if (e.isFile()) {
    out.push({rel, abs});
  }
}

function walk(absDir: string, relDir: string, out: {rel: string; abs: string}[]): void {
  if (!existsSync(absDir)) return;
  const entries = readdirSync(absDir, {withFileTypes: true}).sort(walkByName);
  for (const e of entries) {
    walkEntry(e, join(absDir, e.name), `${relDir}/${e.name}`, out);
  }
}

function normalizeRel(rel: string): string {
  return rel.replace(/^(\.\/)+/, '');
}

export function listSpaSourceInputs(govRoot: string): InputFile[] {
  const found = new Map<string, InputFile>();
  const add = (rel: string, abs: string, present: boolean): void => {
    found.set(rel, {rel, abs, present});
  };
  for (const dir of SOURCE_DIRS) {
    const files: {rel: string; abs: string}[] = [];
    walk(join(govRoot, dir), dir, files);
    for (const f of files) add(f.rel, f.abs, true);
  }
  for (const dir of VENDOR_DIRS) {
    const files: {rel: string; abs: string}[] = [];
    walk(resolve(govRoot, dir), dir, files);
    for (const f of files) add(f.rel, f.abs, true);
  }
  for (const rel of [...CONFIG_FILES, ...EXTERNAL_FILES]) {
    const abs = resolve(govRoot, rel);
    add(normalizeRel(rel), abs, existsSync(abs));
  }
  return [...found.values()].sort((a, b) => (a.rel < b.rel ? -1 : a.rel > b.rel ? 1 : 0));
}

export function computeSpaSourceFingerprint(govRoot: string): string {
  const inputs = listSpaSourceInputs(govRoot);
  const h = createHash('sha256');
  h.update(`ssg-spa-source-fingerprint:${FINGERPRINT_VERSION}\0`);
  for (const f of inputs) {
    h.update(`${f.rel}\0`);
    if (f.present) {
      h.update('f\0');
      h.update(readFileSync(f.abs));
    } else {
      h.update('missing');
    }
    h.update('\0');
  }
  return h.digest('hex');
}

export function computeSpaBundleDigest(baseDir: string): string {
  const files: {rel: string; abs: string}[] = [];
  if (existsSync(join(baseDir, 'index.html'))) files.push({rel: 'index.html', abs: join(baseDir, 'index.html')});
  walk(join(baseDir, 'assets'), 'assets', files);
  const h = createHash('sha256');
  h.update('ssg-spa-embed-digest:v1\0');
  for (const f of files.filter(x => x.rel !== 'assets/placeholder.txt').sort((a, b) => (a.rel < b.rel ? -1 : a.rel > b.rel ? 1 : 0))) {
    h.update(`${f.rel}\0`);
    h.update(readFileSync(f.abs));
    h.update('\0');
  }
  return h.digest('hex');
}

export function computeSpaEmbedDigest(govRoot: string): string {
  return computeSpaBundleDigest(join(govRoot, SPA_EMBED_DIR_RELATIVE));
}

function atomicWrite(path: string, body: string): void {
  mkdirSync(dirname(path), {recursive: true});
  const tmp = `${path}.tmp`;
  writeFileSync(tmp, body);
  renameSync(tmp, path);
}

export function writeSpaBuildFingerprint(outDir: string, fingerprint: string): void {
  const bundle = computeSpaBundleDigest(outDir);
  atomicWrite(join(outDir, 'spa-source.fingerprint'), `ssg-spa-build-fingerprint:v2:${fingerprint}:${bundle}\n`);
}

export function readSpaBuildFingerprint(govRoot: string): {fingerprint: string; bundle: string} | null {
  const path = join(govRoot, SPA_BUILD_FINGERPRINT_RELATIVE);
  if (!existsSync(path)) return null;
  const m = BUILD_FP_RE.exec(readFileSync(path, 'utf8').split('\n')[0] ?? '');
  const fingerprint = m?.[1];
  const bundle = m?.[2];
  return fingerprint !== undefined && bundle !== undefined ? {fingerprint, bundle} : null;
}

export function readSpaSourceStamp(govRoot: string): {fingerprint: string; embed: string} | null {
  const path = join(govRoot, SPA_STAMP_RELATIVE);
  if (!existsSync(path)) return null;
  const m = STAMP_RE.exec(readFileSync(path, 'utf8').split('\n')[0] ?? '');
  const fingerprint = m?.[1];
  const embed = m?.[2];
  return fingerprint !== undefined && embed !== undefined ? {fingerprint, embed} : null;
}

export function isSpaSourceStampFresh(govRoot: string): boolean {
  try {
    const stamp = readSpaSourceStamp(govRoot);
    if (stamp === null) return false;
    return stamp.fingerprint === computeSpaSourceFingerprint(govRoot) && stamp.embed === computeSpaEmbedDigest(govRoot);
  } catch {
    return false;
  }
}

export interface WriteStampResult {
  written: boolean;
  reason?: string;
}

export function writeSpaSourceStamp(govRoot: string): WriteStampResult {
  const stampPath = join(govRoot, SPA_STAMP_RELATIVE);
  const drop = (reason: string): WriteStampResult => {
    rmSync(stampPath, {force: true});
    return {written: false, reason};
  };
  const built = readSpaBuildFingerprint(govRoot);
  if (built === null) return drop(`${SPA_BUILD_FINGERPRINT_RELATIVE} missing: the build did not write a fingerprint; run build:client again`);
  let embed: string;
  try {
    embed = computeSpaEmbedDigest(govRoot);
  } catch (error) {
    return drop(error instanceof Error ? error.message : String(error));
  }
  if (built.bundle !== embed) return drop('the bundle recorded at build time differs from the bytes staged in spa/ (not the same build)');
  atomicWrite(stampPath, `ssg-spa-source-stamp:${FINGERPRINT_VERSION}:${built.fingerprint}:${embed}\n`);
  return {written: true};
}

export interface SpaCheckResult {
  status: 'fresh' | 'stale' | 'error';
  reason: string;
}

export function checkSpaEmbed(govRoot: string): SpaCheckResult {
  try {
    const stamp = readSpaSourceStamp(govRoot);
    if (stamp === null) return {status: 'stale', reason: `${SPA_STAMP_RELATIVE} is missing or not in the stamp format`};
    if (stamp.fingerprint !== computeSpaSourceFingerprint(govRoot)) {
      return {status: 'stale', reason: 'the stamp fingerprint differs from the SPA inputs now (rebuild and embed again)'};
    }
    if (stamp.embed !== computeSpaEmbedDigest(govRoot)) {
      return {status: 'stale', reason: `the files in ${SPA_EMBED_DIR_RELATIVE} differ from the bytes the stamp records`};
    }
    const canonical = join(govRoot, 'CHANGELOG.md');
    const copy = join(govRoot, CHANGELOG_COPY_RELATIVE);
    if (!existsSync(canonical)) return {status: 'error', reason: 'CHANGELOG.md is missing'};
    if (!existsSync(copy) || !readFileSync(canonical).equals(readFileSync(copy))) {
      return {status: 'stale', reason: `${CHANGELOG_COPY_RELATIVE} differs from CHANGELOG.md`};
    }
    return {status: 'fresh', reason: ''};
  } catch (error) {
    return {status: 'error', reason: error instanceof Error ? error.message : String(error)};
  }
}

export function currentSpaStampLine(govRoot: string): string {
  return `ssg-spa-source-stamp:${FINGERPRINT_VERSION}:${computeSpaSourceFingerprint(govRoot)}:${computeSpaEmbedDigest(govRoot)}`;
}

export function spaSourceStampPlugin(govRoot: string) {
  let fingerprint: string | null = null;
  return {
    name: 'ssg-spa-source-stamp',
    apply: 'build' as const,
    buildStart(): void {
      try {
        fingerprint = computeSpaSourceFingerprint(govRoot);
      } catch (error) {
        fingerprint = null;
        console.warn(`[spa-source-stamp] no fingerprint: ${error instanceof Error ? error.message : String(error)}`);
      }
    },
    writeBundle(options: {dir?: string}): void {
      try {
        const outDir = options.dir ?? join(govRoot, 'public');
        rmSync(join(outDir, 'spa-source.fingerprint'), {force: true});
        if (fingerprint !== null) writeSpaBuildFingerprint(outDir, fingerprint);
      } catch (error) {
        console.warn(`[spa-source-stamp] no fingerprint file: ${error instanceof Error ? error.message : String(error)}`);
      }
    },
  };
}

if (import.meta.main) {
  const govRoot = resolve(dirname(import.meta.path), '..');
  const [cmd] = process.argv.slice(2);
  if (cmd === 'write') {
    const r = writeSpaSourceStamp(govRoot);
    console.log(r.written ? `[spa-source-stamp] wrote ${SPA_STAMP_RELATIVE}` : `[spa-source-stamp] no stamp: ${r.reason}`);
  } else if (cmd === 'print') {
    console.log(currentSpaStampLine(govRoot));
  } else if (cmd === 'check') {
    const r = checkSpaEmbed(govRoot);
    if (r.status === 'error') {
      console.error(`error: ${r.reason}`);
      process.exit(2);
    }
    console.log(r.status === 'fresh' ? 'fresh' : `stale: ${r.reason}`);
    process.exit(r.status === 'fresh' ? 0 : 1);
  } else {
    console.error('usage: bun scripts/spa-source-stamp.ts write | print | check (check exits 0 fresh, 1 stale, 2 error)');
    process.exit(2);
  }
}
