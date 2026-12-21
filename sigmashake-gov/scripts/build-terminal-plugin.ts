import {execSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {existsSync, readdirSync, readFileSync, writeFileSync} from 'node:fs';
import {join} from 'node:path';
import {SOURCE_STAMP_FILE} from './terminal-source-stamp';

const root = join(import.meta.dir, '..');
const distDir = join(root, 'plugin-terminal', 'dist-plugin');

console.log('building terminal plugin bundle...');
execSync('vite build --config vite.plugin-terminal.config.ts', {
  cwd: root,
  stdio: 'inherit',
});

const indexPath = join(distDir, 'index.html');
if (!existsSync(indexPath)) {
  console.error(
    'ERROR: plugin-terminal/dist-plugin/index.html not found after build',
  );
  process.exit(1);
}

let html = readFileSync(indexPath, 'utf8');

html = html.replace(/(<script\s[^>]*src=")\/([^"]*")/g, '$1$2');
html = html.replace(/(<link\s[^>]*href=")\/([^"]*")/g, '$1$2');

writeFileSync(indexPath, html, 'utf8');
console.log('post-processed plugin-terminal/dist-plugin/index.html');

const EMBEDDED_FILES = new Set(['index.html', 'app.js', 'app.css']);
const stray = readdirSync(distDir).filter(
  f => !EMBEDDED_FILES.has(f) && f !== SOURCE_STAMP_FILE,
);
if (stray.length > 0) {
  console.error(
    `ERROR: dist-plugin has files that the Go embed does not carry: ${stray.join(', ')}`,
  );
  process.exit(1);
}

if (!existsSync(join(distDir, SOURCE_STAMP_FILE))) {
  console.error(
    `ERROR: dist-plugin/${SOURCE_STAMP_FILE} was not written. The embed script will refuse this dist.`,
  );
  process.exit(1);
}

const appJsPath = join(distDir, 'app.js');
if (!existsSync(appJsPath)) {
  console.error('ERROR: plugin-terminal/dist-plugin/app.js not found');
  process.exit(1);
}

const sha256 = createHash('sha256')
  .update(readFileSync(appJsPath))
  .digest('hex');

console.log('\nplugin-terminal/dist-plugin/ contents:');
for (const f of readdirSync(distDir)) {
  console.log(`  ${f}`);
}
console.log(`\napp.js sha256: ${sha256}`);
