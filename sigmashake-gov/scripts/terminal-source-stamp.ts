import {createHash} from 'node:crypto';
import {readdirSync, readFileSync, writeFileSync} from 'node:fs';
import {join} from 'node:path';

export const SOURCE_STAMP_FILE = 'source-stamp.txt';

const GENERATED_DIRECTORIES = new Set([
  'dist-plugin',
  'dist',
  'node_modules',
  'coverage',
  '.cache',
  '.tmp',
  'tmp',
  '.turbo',
]);

const FIXED_INPUTS = [
  'vite.plugin-terminal.config.ts',
  'vite.reactbits-patches.ts',
  'scripts/build-terminal-plugin.ts',
  'tsconfig.json',
  'package.json',
  'bun.lock',
  'go/scripts/embed-terminal-plugin.sh',
  '../sigmashake-design/shell.css',
  '../sigmashake-design/console-shell.css',
  '../shared/design-tokens/shell.css',
  '../shared/design-tokens/console-tokens.css',
];

const REACT_BITS_DIR = '../sigmashake-design/vendor/react-bits';

function walkFiles(
  absDir: string,
  relPrefix: string,
  skipDirs: ReadonlySet<string>,
  out: string[],
): void {
  for (const entry of readdirSync(absDir, {withFileTypes: true})) {
    const rel = relPrefix + entry.name;
    if (entry.isDirectory()) {
      if (skipDirs.has(entry.name)) continue;
      walkFiles(join(absDir, entry.name), `${rel}/`, skipDirs, out);
    } else if (entry.isFile()) {
      if (entry.name !== '.DS_Store') out.push(rel);
    }
  }
}

export function computeTerminalSourceStamp(govDir: string): string {
  const inputs: string[] = [];
  walkFiles(join(govDir, 'src', 'client'), 'src/client/', new Set(), inputs);
  walkFiles(
    join(govDir, 'plugin-terminal', 'src'),
    'plugin-terminal/src/',
    GENERATED_DIRECTORIES,
    inputs,
  );
  walkFiles(
    join(govDir, REACT_BITS_DIR),
    `${REACT_BITS_DIR}/`,
    GENERATED_DIRECTORIES,
    inputs,
  );
  inputs.push(...FIXED_INPUTS);
  inputs.sort((a, b) =>
    Buffer.compare(Buffer.from(a, 'utf8'), Buffer.from(b, 'utf8')),
  );

  const hash = createHash('sha256');
  for (const relPath of inputs) {
    hash.update(Buffer.from(relPath, 'utf8'));
    hash.update(Buffer.from([0]));
    hash.update(readFileSync(join(govDir, relPath)));
    hash.update(Buffer.from([0]));
  }
  return hash.digest('hex');
}

function tryComputeStamp(govDir: string): string | undefined {
  try {
    return computeTerminalSourceStamp(govDir);
  } catch (err) {
    console.warn(
      `terminal-source-stamp: cannot compute the source stamp (${String(err)}). ` +
        `${SOURCE_STAMP_FILE} is not written.`,
    );
    return undefined;
  }
}

export function terminalSourceStampPlugin(govDir: string) {
  let stamp: string | undefined;
  return {
    name: 'sigmashake-terminal-source-stamp',
    buildStart(): void {
      stamp = tryComputeStamp(govDir);
    },
    writeBundle(options: {dir?: string}): void {
      if (stamp === undefined) return;
      if (!options.dir) {
        throw new Error(
          'terminal-source-stamp: Vite gave no output dir. Cannot write the build stamp.',
        );
      }
      writeFileSync(join(options.dir, SOURCE_STAMP_FILE), `${stamp}\n`);
    },
  };
}
