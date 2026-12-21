import path from 'node:path';
import {fileURLToPath} from 'node:url';
import type {Plugin} from 'vite';

const govRoot = path.dirname(fileURLToPath(import.meta.url));

export const faceApiStubPath = path.resolve(
  govRoot,
  'src/client/terminal/backgrounds/face-api-stub.ts',
);

export interface TextPatch {
  find: string;
  replace: string;
}

export function applyTextPatches(
  code: string,
  patches: readonly TextPatch[],
  label: string,
): string {
  let result = code;
  for (const patch of patches) {
    const parts = result.split(patch.find);
    if (parts.length !== 2) {
      throw new Error(
        `reactbits patch for ${label} matched ${parts.length - 1} times, expected 1: ${patch.find}`,
      );
    }
    result = parts.join(patch.replace);
  }
  return result;
}

export interface FilePatch {
  suffix: string;
  patches: readonly TextPatch[];
}

export const FILE_PATCHES: readonly FilePatch[] = [
  {
    suffix: '/backgrounds/Ballpit/Ballpit.jsx',
    patches: [
      {
        find: '(scatteringDot + thicknessAmbient) * vColor;',
        replace: '(scatteringDot + thicknessAmbient) * vColor.rgb;',
      },
    ],
  },
  {
    suffix: '/backgrounds/LetterGlitch/LetterGlitch.jsx',
    patches: [
      {
        find: 'if (!context.current || letters.current.length === 0) return;',
        replace:
          'if (!canvasRef.current || !context.current || letters.current.length === 0) return;',
      },
    ],
  },
  {
    suffix: '/backgrounds/Dither/Dither.jsx',
    patches: [
      {
        find: 'const res = waveUniformsRef.current.resolution.value;',
        replace:
          'const res = (mesh.current?.material?.uniforms ?? waveUniformsRef.current).resolution.value;',
      },
      {
        find: 'const u = waveUniformsRef.current;',
        replace:
          'const u = mesh.current?.material?.uniforms ?? waveUniformsRef.current;',
      },
    ],
  },
  {
    suffix: '/backgrounds/LightPillar/LightPillar.jsx',
    patches: [
      {
        find: "const gl = canvas.getContext('webgl') || canvas.getContext('experimental-webgl');",
        replace:
          "const gl = canvas.getContext('webgl') || canvas.getContext('experimental-webgl');\n    gl?.getExtension('WEBGL_lose_context')?.loseContext();",
      },
    ],
  },
  {
    suffix: '/backgrounds/DotGrid/DotGrid.jsx',
    patches: [
      {
        find: 'const { x: px, y: py } = pointerRef.current;',
        replace:
          'const { x: px, y: py } = pointerRef.current;\n      const idleT = performance.now() * 0.0008;',
      },
      {
        find: 'const ox = dot.cx + dot.xOffset;',
        replace:
          'const ox = dot.cx + dot.xOffset + Math.cos(dot.cy * 0.05 + idleT) * 3;',
      },
      {
        find: 'const oy = dot.cy + dot.yOffset;',
        replace:
          'const oy = dot.cy + dot.yOffset + Math.sin(dot.cx * 0.05 + idleT * 1.3) * 3;',
      },
    ],
  },
  {
    suffix: '/backgrounds/GridScan/GridScan.jsx',
    patches: [
      {
        find: "modelsPath = 'https://cdn.jsdelivr.net/gh/justadudewhohacks/face-api.js@0.22.2/weights',",
        replace: "modelsPath = '',",
      },
    ],
  },
];

function cleanId(id: string): string {
  return (id.split('?')[0] ?? id).replaceAll('\\', '/');
}

const patchVendoredSources: Plugin = {
  name: 'reactbits-patch-vendored-sources',
  enforce: 'pre',
  transform(code, id) {
    const file = cleanId(id);
    const entry = FILE_PATCHES.find(candidate =>
      file.endsWith(candidate.suffix),
    );
    if (entry === undefined) return null;
    return applyTextPatches(code, entry.patches, entry.suffix);
  },
};

const dropInvalidWavesTransform: Plugin = {
  name: 'reactbits-drop-invalid-waves-transform',
  enforce: 'pre',
  transform(code, id) {
    if (!cleanId(id).endsWith('/backgrounds/Waves/Waves.css')) return null;
    return code.replace(
      /^\s*transform: translate3d\(calc\(var\(-0\.5rem\)[^;]*;\n/m,
      '',
    );
  },
};

export const reactBitsPatches: Plugin[] = [
  dropInvalidWavesTransform,
  patchVendoredSources,
];
