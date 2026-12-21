import {existsSync, readFileSync} from 'node:fs';
import {dirname, join} from 'node:path';
import {fileURLToPath} from 'node:url';

export interface PackageRef {
  id: string;
  version: string;
}

const SHELL_SPDXID = 'SPDXRef-Package-sigmashake-desktop-windows';

export function packageReferences(csproj: string): PackageRef[] {
  const refs: PackageRef[] = [];
  for (const m of csproj.matchAll(/<PackageReference\b[^>]*>/g)) {
    const id = /Include="([^"]+)"/.exec(m[0])?.[1];
    const version = /Version="([^"]*)"/.exec(m[0])?.[1] ?? '';
    if (id) refs.push({id, version});
  }
  return refs;
}

export function csprojVersion(csproj: string): string {
  return /<Version>([^<]+)<\/Version>/.exec(csproj)?.[1]?.trim() ?? '';
}

export function resolvedPackages(assetsJson: string): PackageRef[] {
  const libraries = (JSON.parse(assetsJson).libraries ?? {}) as Record<string, {type?: string}>;
  const out: PackageRef[] = [];
  for (const [key, lib] of Object.entries(libraries)) {
    if (lib.type !== 'package') continue;
    const cut = key.lastIndexOf('/');
    out.push({id: key.slice(0, cut), version: key.slice(cut + 1)});
  }
  return out;
}

export interface SbomInput {
  packageJsonVersion: string;
  csprojText: string;
  sbomJson: string;
  assetsJson?: string;
}

type SbomPackage = {SPDXID?: string; name?: string; versionInfo?: string};

function versionProblems(input: SbomInput): string[] {
  const problems: string[] = [];
  const csprojV = csprojVersion(input.csprojText);
  if (!input.packageJsonVersion) problems.push('package.json has no version');
  if (csprojV !== input.packageJsonVersion) {
    problems.push(`csproj <Version> ${csprojV || '(none)'} differs from package.json ${input.packageJsonVersion}`);
  }
  return problems;
}

function shellProblems(packages: SbomPackage[], version: string): string[] {
  const shell = packages.find((p) => p.SPDXID === SHELL_SPDXID);
  if (!shell) return ['SBOM has no shell package'];
  if (shell.versionInfo !== version) return [`SBOM shell version ${shell.versionInfo} differs from package.json ${version}`];
  return [];
}

function missingPackageProblems(packages: SbomPackage[], refs: PackageRef[], label: string): string[] {
  const inSbom = (ref: PackageRef): boolean => packages.some((p) => p.name === ref.id && p.versionInfo === ref.version);
  return refs.filter((ref) => !inSbom(ref)).map((ref) => `SBOM lacks the ${label} package ${ref.id} ${ref.version}`);
}

export function checkSbom(input: SbomInput): string[] {
  const sbom = JSON.parse(input.sbomJson) as {packages?: SbomPackage[]};
  const packages = sbom.packages ?? [];
  return [
    ...versionProblems(input),
    ...shellProblems(packages, input.packageJsonVersion),
    ...missingPackageProblems(packages, packageReferences(input.csprojText), 'csproj'),
    ...(input.assetsJson === undefined ? [] : missingPackageProblems(packages, resolvedPackages(input.assetsJson), 'resolved')),
  ];
}

export interface VulnerableVerdict {
  state: 'clean' | 'findings' | 'unknown';
  blocking: string[];
  warnings: string[];
}

function classifyAdvisory(line: string, blocking: string[], warnings: string[]): void {
  const severity = /\b(Critical|High|Moderate|Low)\b/.exec(line)?.[1];
  const name = line.replace(/^\s*>\s*/, '').split(/\s+/)[0];
  if (severity === 'Critical' || severity === 'High') blocking.push(`${name} (${severity})`);
  else warnings.push(`${name} (${severity ?? 'unknown severity'})`);
}

const isCleanOutput = (output: string): boolean =>
  /has no vulnerable packages/i.test(output) && !/has the following vulnerable packages/i.test(output);

export function parseVulnerable(output: string): VulnerableVerdict {
  const blocking: string[] = [];
  const warnings: string[] = [];
  for (const line of output.split(/\r?\n/)) {
    if (/^\s*>\s/.test(line)) classifyAdvisory(line, blocking, warnings);
  }
  if (blocking.length > 0 || warnings.length > 0) return {state: 'findings', blocking, warnings};
  return {state: isCleanOutput(output) ? 'clean' : 'unknown', blocking, warnings};
}

function main(argv: string[]): number {
  const root = join(dirname(fileURLToPath(import.meta.url)), '..');
  const vulnerableAt = argv.indexOf('--vulnerable');
  if (vulnerableAt >= 0) {
    const file = argv[vulnerableAt + 1];
    if (!file || !existsSync(file)) {
      console.error('sbom-check: --vulnerable needs the file of the dotnet list output');
      return 2;
    }
    const verdict = parseVulnerable(readFileSync(file, 'utf8'));
    for (const w of verdict.warnings) console.error(`sbom-check: advisory below High (SLA: docs/cve-response-sla.md): ${w}`);
    if (verdict.state === 'unknown') {
      console.error('sbom-check: the output of dotnet list is not a result (offline or a failed restore). Failing closed.');
      return 1;
    }
    if (verdict.blocking.length > 0) {
      console.error(`sbom-check: High or Critical advisory, publish stopped: ${verdict.blocking.join(', ')}`);
      return 1;
    }
    console.log('sbom-check: no High or Critical advisory');
    return 0;
  }

  const csprojPath = join(root, 'src', 'SigmaShake.Desktop', 'SigmaShake.Desktop.csproj');
  const assetsPath = join(root, 'src', 'SigmaShake.Desktop', 'obj', 'project.assets.json');
  const problems = checkSbom({
    packageJsonVersion: (JSON.parse(readFileSync(join(root, 'package.json'), 'utf8')) as {version: string}).version,
    csprojText: readFileSync(csprojPath, 'utf8'),
    sbomJson: readFileSync(join(root, 'sbom.spdx.json'), 'utf8'),
    assetsJson: existsSync(assetsPath) ? readFileSync(assetsPath, 'utf8') : undefined,
  });
  for (const p of problems) console.error(`sbom-check: ${p}`);
  if (problems.length > 0) return 1;
  console.log('sbom-check: versions in lockstep, SBOM lists every package');
  return 0;
}

if (import.meta.main) process.exit(main(process.argv.slice(2)));
