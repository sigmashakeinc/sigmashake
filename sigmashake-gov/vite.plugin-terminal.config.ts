import path from 'node:path';
import {fileURLToPath} from 'node:url';
import tailwindcss from '@tailwindcss/vite';
import react from '@vitejs/plugin-react';
import {defineConfig} from 'vite';
import {terminalSourceStampPlugin} from './scripts/terminal-source-stamp.ts';
import {faceApiStubPath, reactBitsPatches} from './vite.reactbits-patches.ts';

const govRoot = path.dirname(fileURLToPath(import.meta.url));
const designRoot = path.resolve(govRoot, '../sigmashake-design');
const reactBitsRoot = path.resolve(designRoot, 'vendor/react-bits');

export default defineConfig({
  root: 'plugin-terminal/src',
  base: './',
  plugins: [
    ...reactBitsPatches,
    react(),
    tailwindcss(),
    terminalSourceStampPlugin(govRoot),
  ],
  resolve: {
    alias: {
      '@ssdesign': designRoot,
      '@reactbits': reactBitsRoot,
      'face-api.js': faceApiStubPath,
    },
    dedupe: [
      'react',
      'react-dom',
      'three',
      'ogl',
      'postprocessing',
      'gsap',
      '@react-three/fiber',
      '@react-three/drei',
      '@react-three/postprocessing',
      'vgpu',
    ],
  },
  server: {fs: {allow: [govRoot, designRoot, reactBitsRoot]}},
  build: {
    outDir: '../dist-plugin',
    emptyOutDir: true,
    assetsInlineLimit: 256 * 1024,
    rollupOptions: {
      output: {
        codeSplitting: false,
        entryFileNames: 'app.js',
        assetFileNames: info => {
          if (info.name?.endsWith('.css')) return 'app.css';
          return '[name][extname]';
        },
      },
    },
  },
});
