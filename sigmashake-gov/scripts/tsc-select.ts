#!/usr/bin/env bun
import {existsSync} from 'node:fs';
import {join, resolve} from 'node:path';

export type Pick = {kind: 'tsgo' | 'tsc' | 'bunx-tsc'; cmd: string[]};

export interface PickOptions {
  cwd: string;
  govDir: string;
  force?: string | undefined;
  platform?: string;
  exists?: (path: string) => boolean;
}

export function pickCompiler(args: string[], opts: PickOptions): Pick {
  const exists = opts.exists ?? existsSync;
  const ext = (opts.platform ?? process.platform) === 'win32' ? '.cmd' : '';
  const bin = (dir: string, name: string): string => join(dir, 'node_modules', '.bin', name + ext);
  const dirs = [opts.cwd, opts.govDir];

  if (opts.force !== 'tsc') {
    for (const dir of dirs) {
      const p = bin(dir, 'tsgo');
      if (exists(p)) return {kind: 'tsgo', cmd: [p, ...args]};
    }
  }
  for (const dir of dirs) {
    const p = bin(dir, 'tsc');
    if (exists(p)) return {kind: 'tsc', cmd: [p, ...args]};
  }
  return {kind: 'bunx-tsc', cmd: ['bunx', 'tsc', ...args]};
}

if (import.meta.main) {
  const govDir = resolve(import.meta.dir, '..');
  const pick = pickCompiler(process.argv.slice(2), {
    cwd: process.cwd(),
    govDir,
    force: process.env.TSC_SELECT,
  });
  const proc = Bun.spawnSync(pick.cmd, {stdio: ['inherit', 'inherit', 'inherit']});
  process.exit(proc.exitCode ?? 1);
}
