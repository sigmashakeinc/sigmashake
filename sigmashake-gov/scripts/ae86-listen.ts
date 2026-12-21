import {basename} from 'node:path';

import {
  analyzeSamples,
  SAMPLE_RATE,
  type CueName,
  type RampTimingFile,
} from './ae86-listen-lib';

const ANALYZER = 'sigmashake-gov/scripts/ae86-listen.ts';
const PNG_W = 1600;
const PNG_H = 640;
const CUE_COLORS: Record<CueName, string> = {
  riseS: 'yellow',
  detachS: 'red',
  roarStartS: 'orange',
  touchdownS: 'cyan',
};

async function decode(path: string): Promise<Float32Array> {
  const proc = Bun.spawn(
    [
      'ffmpeg',
      '-nostdin',
      '-v',
      'error',
      '-i',
      path,
      '-vn',
      '-ac',
      '1',
      '-ar',
      String(SAMPLE_RATE),
      '-f',
      'f32le',
      '-',
    ],
    {stdout: 'pipe', stderr: 'pipe'},
  );
  const [bytes, err, code] = await Promise.all([
    new Response(proc.stdout).arrayBuffer(),
    new Response(proc.stderr).text(),
    proc.exited,
  ]);
  if (code !== 0) {
    throw new Error(`ffmpeg decode failed (exit ${code}): ${err.trim()}`);
  }
  return new Float32Array(
    bytes.slice(0, bytes.byteLength - (bytes.byteLength % 4)),
  );
}

async function probeDuration(path: string): Promise<number | null> {
  const proc = Bun.spawn(
    [
      'ffprobe',
      '-v',
      'error',
      '-show_entries',
      'format=duration',
      '-of',
      'default=nw=1:nk=1',
      path,
    ],
    {stdout: 'pipe', stderr: 'ignore'},
  );
  const [out] = await Promise.all([
    new Response(proc.stdout).text(),
    proc.exited,
  ]);
  const v = Number.parseFloat(out);
  return Number.isFinite(v) && v > 0 ? v : null;
}

async function writePng(
  path: string,
  audio: string,
  timing: RampTimingFile,
): Promise<void> {
  const boxes = (Object.keys(CUE_COLORS) as CueName[]).map(k => {
    const x = Math.min(
      PNG_W - 2,
      Math.round((timing.cues[k] / timing.durationS) * PNG_W),
    );
    return `drawbox=x=${x}:y=0:w=2:h=${PNG_H}:color=${CUE_COLORS[k]}@0.9:t=fill`;
  });
  const graph = `[0:a]showspectrumpic=s=${PNG_W}x${PNG_H}:legend=0:scale=log:fscale=log,${boxes.join(',')}`;
  const proc = Bun.spawn(
    [
      'ffmpeg',
      '-nostdin',
      '-v',
      'error',
      '-y',
      '-i',
      audio,
      '-lavfi',
      graph,
      '-frames:v',
      '1',
      path,
    ],
    {
      stdout: 'ignore',
      stderr: 'pipe',
    },
  );
  const [err, code] = await Promise.all([
    new Response(proc.stderr).text(),
    proc.exited,
  ]);
  if (code !== 0) {
    throw new Error(`ffmpeg png failed (exit ${code}): ${err.trim()}`);
  }
}

function cueTable(t: RampTimingFile): string {
  const rows = (Object.keys(t.cues) as CueName[]).map(
    k =>
      `${k.padEnd(11)} ${t.cues[k].toFixed(3).padStart(7)} s  ${t.cueSource[k]}`,
  );
  const phases = Object.entries(t.phases).map(
    ([k, p]) =>
      `${k.padEnd(8)} ${p.startS.toFixed(3).padStart(7)} - ${p.endS.toFixed(3).padStart(7)} s`,
  );
  return [`duration ${t.durationS.toFixed(3)} s`, ...rows, '', ...phases].join(
    '\n',
  );
}

interface Args {
  audio: string;
  jsonOut: string;
  pngOut: string;
}

const USAGE = 'usage: bun ae86-listen.ts <audio> [--json <out>] [--png <out>]';

function flagField(word: string): 'jsonOut' | 'pngOut' | null {
  if (word === '--json') {
    return 'jsonOut';
  }
  return word === '--png' ? 'pngOut' : null;
}

function isComplete(args: Args, argv: string[]): boolean {
  const jsonOk = !argv.includes('--json') || args.jsonOut !== '';
  const pngOk = !argv.includes('--png') || args.pngOut !== '';
  return args.audio !== '' && jsonOk && pngOk;
}

function parseArgs(argv: string[]): Args | {error: string} {
  const args: Args = {audio: '', jsonOut: '', pngOut: ''};
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i] ?? '';
    const field = flagField(a);
    if (field !== null) {
      args[field] = argv[++i] ?? '';
    } else if (!args.audio && !a.startsWith('--')) {
      args.audio = a;
    } else {
      return {error: `ae86-listen: unknown argument: ${a}`};
    }
  }
  return isComplete(args, argv) ? args : {error: USAGE};
}

async function run({audio, jsonOut, pngOut}: Args): Promise<number> {
  const samples = await decode(audio);
  if (samples.length === 0) {
    console.error('ae86-listen: no audio decoded');
    return 1;
  }
  const durationS =
    (await probeDuration(audio)) ?? samples.length / SAMPLE_RATE;
  const {timing} = analyzeSamples(
    samples,
    SAMPLE_RATE,
    basename(audio),
    ANALYZER,
    durationS,
  );
  if (jsonOut) {
    await Bun.write(jsonOut, `${JSON.stringify(timing, null, 2)}\n`);
  }
  if (pngOut) {
    await writePng(pngOut, audio, timing);
  }
  console.log(cueTable(timing));
  return 0;
}

async function main(argv: string[]): Promise<number> {
  const args = parseArgs(argv);
  if ('error' in args) {
    console.error(args.error);
    return 2;
  }
  return run(args);
}

process.exit(await main(process.argv.slice(2)));
