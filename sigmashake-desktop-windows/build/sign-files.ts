#!/usr/bin/env bun

import { spawnSync } from "node:child_process";
import { existsSync, mkdtempSync, readdirSync, writeFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { basename, dirname, join } from "node:path";

interface SigningConfig {
  account: string;
  profile: string;
  endpoint: string;
  signtoolPath: string;
  dlibPath: string;
  dotnetRoot: string;
  dryRun: boolean;
}

function signingToolsDir(): string | null {
  const dir = process.env.SSG_SIGNING_TOOLS_DIR;
  return dir && dir.length > 0 ? dir : null;
}

function findSigntool(): string | null {
  const override = process.env.SIGNTOOL;
  if (override) return existsSync(override) ? override : null;
  const toolsDir = signingToolsDir();
  const userScope = toolsDir ? join(toolsDir, "Microsoft.Windows.SDK.BuildTools", "bin") : null;
  if (userScope && existsSync(userScope)) {
    const versions = readdirSync(userScope)
      .filter((d) => /^\d+\.\d+\.\d+\.\d+$/.test(d))
      .sort()
      .reverse();
    for (const v of versions) {
      const candidate = join(userScope, v, "x64", "signtool.exe");
      if (existsSync(candidate)) return candidate;
    }
  }
  const sdkRoot = "C:\\Program Files (x86)\\Windows Kits\\10\\bin";
  if (existsSync(sdkRoot)) {
    const versions = readdirSync(sdkRoot)
      .filter((d) => /^\d+\.\d+\.\d+\.\d+$/.test(d))
      .sort()
      .reverse();
    for (const v of versions) {
      const candidate = join(sdkRoot, v, "x64", "signtool.exe");
      if (existsSync(candidate)) return candidate;
    }
  }
  return null;
}

function findDlib(): string | null {
  const override = process.env.ARTIFACT_SIGNING_DLIB;
  if (override) return existsSync(override) ? override : null;
  const toolsDir = signingToolsDir();
  const candidates = [
    ...(toolsDir
      ? [join(toolsDir, "Microsoft.ArtifactSigning.Client", "bin", "x64", "Azure.CodeSigning.Dlib.dll")]
      : []),
    "C:\\Program Files\\Microsoft\\ArtifactSigningClient\\bin\\x64\\Azure.CodeSigning.Dlib.dll",
    "C:\\Program Files (x86)\\Microsoft\\ArtifactSigningClient\\bin\\x64\\Azure.CodeSigning.Dlib.dll",
    "C:\\Program Files\\Microsoft\\TrustedSigningClient\\bin\\x64\\Azure.CodeSigning.Dlib.dll",
  ];
  for (const c of candidates) if (existsSync(c)) return c;
  return null;
}

function findDotnetRoot(): string | null {
  const envRoot = process.env.DOTNET_ROOT;
  if (envRoot && existsSync(join(envRoot, "shared", "Microsoft.NETCore.App"))) {
    return envRoot;
  }
  const toolsDir = signingToolsDir();
  const candidates = [
    ...(toolsDir ? [join(toolsDir, "dotnet")] : []),
    join(process.env.USERPROFILE ?? process.env.HOME ?? "", ".dotnet"),
    "C:\\Program Files\\dotnet",
  ];
  for (const c of candidates) {
    if (existsSync(join(c, "shared", "Microsoft.NETCore.App"))) return c;
  }
  return null;
}

function loadConfig(): SigningConfig | { skip: string } {
  if (process.env.SSG_SIGN_SKIP === "1") return { skip: "SSG_SIGN_SKIP=1 set" };
  if (process.platform !== "win32") {
    return { skip: `signing only runs on win32 (platform=${process.platform})` };
  }
  const required = [
    "ARTIFACT_SIGNING_ACCOUNT",
    "ARTIFACT_SIGNING_PROFILE",
    "ARTIFACT_SIGNING_ENDPOINT",
    "AZURE_TENANT_ID",
    "AZURE_CLIENT_ID",
    "AZURE_CLIENT_SECRET",
  ];
  const missing = required.filter((k) => !process.env[k]);
  if (missing.length > 0) return { skip: `missing required env: ${missing.join(", ")}` };
  const signtoolPath = findSigntool();
  if (!signtoolPath) return { skip: "signtool.exe not found (set SIGNTOOL or install the Artifact Signing Client tools)" };
  const dlibPath = findDlib();
  if (!dlibPath) return { skip: "Azure.CodeSigning.Dlib.dll not found (set ARTIFACT_SIGNING_DLIB)" };
  const dotnetRoot = findDotnetRoot();
  if (!dotnetRoot) return { skip: ".NET 8 runtime not found (set DOTNET_ROOT)" };
  return {
    account: process.env.ARTIFACT_SIGNING_ACCOUNT!,
    profile: process.env.ARTIFACT_SIGNING_PROFILE!,
    endpoint: process.env.ARTIFACT_SIGNING_ENDPOINT!,
    signtoolPath,
    dlibPath,
    dotnetRoot,
    dryRun: process.env.SSG_SIGN_DRY_RUN === "1",
  };
}

function writeMetadata(cfg: SigningConfig): string {
  const dir = mkdtempSync(join(tmpdir(), "ssg-sign-files-meta-"));
  const path = join(dir, "metadata.json");
  writeFileSync(
    path,
    JSON.stringify(
      {
        Endpoint: cfg.endpoint,
        CodeSigningAccountName: cfg.account,
        CertificateProfileName: cfg.profile,
        CorrelationId: `sigmashake-desktop-windows-${process.env.GITHUB_SHA ?? "local"}`,
      },
      null,
      2,
    ),
    "utf8",
  );
  return path;
}

const SIGN_TIMEOUT_MS = 3 * 60 * 1000;

const DPAPI_PROBE =
  "Add-Type -AssemblyName System.Security; " +
  "[void][System.Security.Cryptography.ProtectedData]::Protect([byte[]](1,2,3),$null,'CurrentUser')";

const DPAPI_HINT =
  "sign-files: DPAPI CurrentUser Protect is denied in this logon session, so signtool cannot create its " +
  'per-user key container and reports "Access is denied". The signing credentials and the Azure service are not the cause. ' +
  "A network or S4U logon (SSH public key) cannot unlock the DPAPI master key unless the same Windows user " +
  "also has an interactive or RDP session since the last boot (signing worked while such a session existed). " +
  "Check qwinsta on the peer. If it lists no session for the user, log that user on interactively " +
  "(open the WinBoat desktop or an RDP session), keep it connected, then run the publish again.";

function isAccessDenied(output: string): boolean {
  return /access is denied/i.test(output);
}

function dpapiUnavailable(): boolean {
  const r = spawnSync(
    "powershell.exe",
    ["-NoProfile", "-NonInteractive", "-Command", DPAPI_PROBE],
    { encoding: "utf8", windowsHide: true, timeout: 30_000 },
  );
  return r.status !== 0;
}

function signOne(target: string, cfg: SigningConfig, metadataPath: string): boolean {
  const args = [
    "sign",
    "/v",
    "/fd", "SHA256",
    "/tr", "http://timestamp.acs.microsoft.com",
    "/td", "SHA256",
    "/dlib", cfg.dlibPath,
    "/dmdf", metadataPath,
    target,
  ];
  if (cfg.dryRun) {
    console.log(`[dry-run] ${cfg.signtoolPath} ${args.join(" ")}`);
    return true;
  }
  const r = spawnSync(cfg.signtoolPath, args, {
    encoding: "utf8",
    windowsHide: true,
    timeout: SIGN_TIMEOUT_MS,
    killSignal: "SIGTERM",
    env: { ...process.env, DOTNET_ROOT: cfg.dotnetRoot, DOTNET_ROOT_X64: cfg.dotnetRoot },
  });
  const timedOut = r.signal === "SIGTERM" || (r.error as NodeJS.ErrnoException | null)?.code === "ETIMEDOUT";
  if (r.status === 0) {
    console.log(`✓ signed: ${basename(target)}`);
    return true;
  }
  if (timedOut) {
    console.error(`✗ signtool timed out after ${SIGN_TIMEOUT_MS / 1000}s — Azure signing service unreachable? target=${target}`);
  } else {
    console.error(`✗ signtool exit=${r.status} target=${target}`);
  }
  if (r.stdout) console.error(`stdout:\n${r.stdout}`);
  if (r.stderr) console.error(`stderr:\n${r.stderr}`);
  if (!timedOut && isAccessDenied(`${r.stdout ?? ""}\n${r.stderr ?? ""}`) && dpapiUnavailable()) {
    console.error(DPAPI_HINT);
  }
  return false;
}

function verifyOne(target: string, cfg: SigningConfig): boolean {
  if (cfg.dryRun) return true;
  const r = spawnSync(cfg.signtoolPath, ["verify", "/pa", "/v", target], {
    encoding: "utf8",
    windowsHide: true,
  });
  if (r.status === 0) {
    console.log(`  verified: ${basename(target)}`);
    return true;
  }
  console.error(`✗ signtool verify failed exit=${r.status} target=${target}`);
  if (r.stdout) console.error(`stdout:\n${r.stdout}`);
  if (r.stderr) console.error(`stderr:\n${r.stderr}`);
  return false;
}

function main(): void {
  const targets = process.argv.slice(2);
  if (targets.length === 0) {
    console.error("usage: bun build/sign-files.ts <file1> [file2 ...]");
    process.exit(2);
  }
  const missing = targets.filter((t) => !existsSync(t));
  if (missing.length > 0) {
    console.error(`✗ file(s) not found: ${missing.join(", ")}`);
    process.exit(1);
  }

  const config = loadConfig();
  if ("skip" in config) {
    const require = process.env.SSG_SIGN_REQUIRE === "1";
    const msg = `sign-files: skipping signing (${config.skip})`;
    if (require) {
      console.error(`${msg} — but SSG_SIGN_REQUIRE=1, refusing to ship unsigned.`);
      process.exit(1);
    }
    console.log(msg);
    return;
  }

  const metadataPath = writeMetadata(config);
  try {
    console.log(
      `sign-files: signing ${targets.length} file(s) (account=${config.account} profile=${config.profile})`,
    );
    for (const target of targets) {
      if (!signOne(target, config, metadataPath)) {
        console.error("sign-files: aborting on signing failure");
        process.exit(1);
      }
      if (!verifyOne(target, config)) {
        console.error("sign-files: signing succeeded but verify failed — refusing to ship");
        process.exit(1);
      }
    }
    console.log(`sign-files: ✓ ${targets.length} file(s) signed`);
  } finally {
    try {
      rmSync(dirname(metadataPath), { recursive: true, force: true });
    } catch {
    }
  }
}

main();
