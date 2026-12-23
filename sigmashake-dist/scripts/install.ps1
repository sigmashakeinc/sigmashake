#Requires -Version 5.1
$SwTotal = [Diagnostics.Stopwatch]::StartNew()
$AuthExcludeMs = 0

$NoSetup = $false
$Yes = $false
$NoProxy = $false
$NoModifyPath = $false
$NoServe = $false
[string]$InstallDir = ""
[string]$Version = "1.3.1"
$DryRun = $false
# Testability override: point the installer at a local fixture CDN in tests.
# Default is GitHub Releases. Default behavior is byte-identical when unset.
# Also read from $env:SSG_INSTALL_BASE_URL so it can be set as an env var.
[string]$BaseUrl = ""

for ($i = 0; $i -lt $args.Count; $i++) {
  $_qArg = [string]$args[$i]
  if ($_qArg -eq '-NoSetup') { $NoSetup = $true }
  elseif ($_qArg -eq '-Yes' -or $_qArg -eq '-y') { $Yes = $true }
  elseif ($_qArg -eq '-DryRun') { $DryRun = $true }
  elseif ($_qArg -eq '-NoProxy') { $NoProxy = $true }
  elseif ($_qArg -eq '-NoModifyPath') { $NoModifyPath = $true }
  elseif ($_qArg -eq '-NoServe') { $NoServe = $true }
  elseif ($_qArg -eq '-InstallDir') { $i++; if ($i -lt $args.Count) { $InstallDir = [string]$args[$i] } }
  elseif ($_qArg -eq '-Version') { $i++; if ($i -lt $args.Count) { $Version = [string]$args[$i] } }
  elseif ($_qArg -eq '-BaseUrl') { $i++; if ($i -lt $args.Count) { $BaseUrl = [string]$args[$i] } }
}

if ($env:SSG_INSTALL_YES -eq '1') {
  $Yes = $true
}

$ErrorActionPreference = 'Stop'
$ReleasesPage = 'https://github.com/sigmashakeinc/sigmashake/releases'

# Resolve base URL: parameter > env var > production default.
# Used by the hermetic install test suite; do not set in production.
if (-not $BaseUrl) { $BaseUrl = $env:SSG_INSTALL_BASE_URL }
if (-not $BaseUrl) { $BaseUrl = '' }
$BaseUrl = $BaseUrl.TrimEnd('/')

# -- Proxy support -------------------------------------------------------------
# WIN-INSTALL-PS1-PROXY-ENV-IGNORED: Windows PowerShell 5.1's Invoke-WebRequest
# does NOT read HTTP_PROXY/HTTPS_PROXY env vars the way curl (install.sh) does
# -- verified live: setting them has zero effect on the outbound request
# without an explicit -Proxy argument, so a corporate-proxy environment that
# already has these set (a common convention IT departments rely on for CLI
# tooling) silently gets a generic "could not connect" instead of actually
# routing through the configured proxy. Wire them through explicitly so both
# installers behave the same. -NoProxy / $env:SSG_INSTALL_NO_PROXY=1 forces a
# direct connection even when one of these is set.
if (-not $NoProxy -and $env:SSG_INSTALL_NO_PROXY -eq '1') { $NoProxy = $true }
[string]$ProxyUrl = ""
if (-not $NoProxy) {
  foreach ($_pv in @($env:HTTPS_PROXY, $env:https_proxy, $env:HTTP_PROXY, $env:http_proxy)) {
    if ($_pv) { $ProxyUrl = $_pv; break }
  }
}

# -- PATH scope override (testability -- see header) --------------------------
$PathScope = $env:SSG_INSTALL_PATH_SCOPE
if ($PathScope -ne 'Process' -and $PathScope -ne 'None') { $PathScope = 'User' }

# -- Execution-policy preflight (informational only) -------------------------
# We are already running, so THIS session was never blocked -- but a blocked
# 'download-then-run' can't reach this line at all, which is why the header
# above documents Unblock-File. If the current scope would reject a saved
# script file, say so now so a copy-pasted re-run doesn't hit a confusing
# "not digitally signed" / "running scripts is disabled" error. This never
# needs admin: CurrentUser-scope policy or Unblock-File both work unelevated.
#
# WIN-EXECPOLICY-WRONG-SCOPE fix: 'Get-ExecutionPolicy -Scope Process' is
# scoped to THIS already-running process, which is essentially always
# 'Undefined' (nothing sets a Process-scope policy for a normal invocation) --
# so the warning below never fired for the very "saved-script blocked" user it
# targets. Verified live on a real Windows host: Process=Undefined while
# CurrentUser=RemoteSigned and effective=RemoteSigned. The plain, no-'-Scope'
# form of Get-ExecutionPolicy returns the EFFECTIVE policy (the actual
# precedence-resolved result across MachinePolicy > UserPolicy > Process >
# CurrentUser > LocalMachine) -- that's what actually determines whether a
# saved script runs, so that's what we must check.
try {
  $EffectivePolicy = Get-ExecutionPolicy
  if ($EffectivePolicy -in @('Restricted', 'AllSigned')) {
    Write-Host ""
    Write-Warn "Execution policy '$EffectivePolicy' would block a saved install.ps1."
    Write-Warn "No admin needed -- either keep using 'iwr | iex', or run:"
    Write-Warn "  Unblock-File .\install.ps1   (or) Set-ExecutionPolicy -Scope CurrentUser RemoteSigned"
  }
} catch { }

# !! SHA256 ALLOWLIST !!
# Hash of ssg.exe inside the archive ssg-win32-x64.zip @ 1.3.1 on GitHub Releases.
$Sha256Map = @{
  'win32-x64' = '048994e89ce9b6e0c34e0b9dba18a844534fe69bdd16c152870723cdeb93ef69'
}
# !! END SHA256 ALLOWLIST !!

# -- Color helpers -------------------------------------------------------------
function Write-Info  { param($Msg) Write-Host "  $(([char]0x2713)) $Msg" -ForegroundColor Green }
function Write-Warn  { param($Msg) Write-Host "  ! $Msg" -ForegroundColor Yellow }
function Write-Err   { param($Msg) Write-Host "  $(([char]0x2717)) $Msg" -ForegroundColor Red }

function Get-SsgHome {
  if ($env:SIGMASHAKE_HOME) { return $env:SIGMASHAKE_HOME }
  return Join-Path $env:USERPROFILE ".sigmashake"
}

# -- Exit handling -------------------------------------------------------------
# A file run (`.\install.ps1`) ends with `exit N`, so the caller sees the exit
# code. An `irm | iex` run has no script file. There `exit` closes the user's
# PowerShell window. So under iex the script sets $LASTEXITCODE and ends with
# `return`. Every stop in this script is `Stop-Installer N` and then `return`.
# This is the only place that uses the `exit` keyword.
$IsFileRun = [bool]$PSCommandPath
function Stop-Installer {
  param([int]$Code)
  if ($IsFileRun) { exit $Code }
  $global:LASTEXITCODE = $Code
}

# `ssg init` writes .sigmashake\ into the current directory. Test the directory
# the same way init uses it: create a file, then remove it.
function Test-CwdWritable {
  try {
    # A directory under %SystemRoot% is writable in an elevated session, but
    # init would write C:\Windows\System32\.sigmashake there. Defer instead.
    $Cwd = $PWD.ProviderPath.TrimEnd('\')
    $WinRoot = "$env:SystemRoot".TrimEnd('\')
    if ($WinRoot -and ($Cwd -ieq $WinRoot -or $Cwd.StartsWith($WinRoot + '\', [StringComparison]::OrdinalIgnoreCase))) { return $false }
    # DeleteOnClose removes the probe file even when the process dies.
    $ProbePath = Join-Path $Cwd (".ssg-write-test-" + [Guid]::NewGuid().ToString("N"))
    $Probe = New-Object IO.FileStream($ProbePath, [IO.FileMode]::CreateNew, [IO.FileAccess]::Write, [IO.FileShare]::None, 1, [IO.FileOptions]::DeleteOnClose)
    $Probe.Close()
    return $true
  } catch {
    return $false
  }
}

# True when something already answers at the dashboard URL (a rerun or an
# upgrade). Any HTTP status counts. The probe targets loopback, so it skips the
# proxy. WebRequest works on Windows PowerShell 5.1 and on PowerShell 7.
$DashUrl = $env:SSG_DASHBOARD_URL
if (-not $DashUrl) { $DashUrl = 'http://127.0.0.1:5599' }
function Test-DashboardRunning {
  try {
    $Req = [System.Net.WebRequest]::Create($DashUrl)
    $Req.Proxy = $null
    $Req.Timeout = 1000
    $Resp = $Req.GetResponse()
    $Resp.Close()
    return $true
  } catch [System.Net.WebException] {
    # PowerShell wraps the web error in a MethodInvocationException.
    $Web = $_.Exception
    if ($Web.InnerException -is [System.Net.WebException]) { $Web = $Web.InnerException }
    if ($Web.Response) { $Web.Response.Close(); return $true }
    return $false
  } catch {
    return $false
  }
}

# Ask a yes/no question. -Yes answers yes. A run without a console answers no.
function Confirm-Installer {
  param([string]$Question)
  if ($Yes) { return $true }
  if (-not [Environment]::UserInteractive -or [Console]::IsInputRedirected) { return $false }
  $AskWatch = [Diagnostics.Stopwatch]::StartNew()
  try { $Answer = Read-Host "$Question [Y/n]" } catch { $Answer = 'n' }
  $script:AuthExcludeMs += $AskWatch.ElapsedMilliseconds
  return ($Answer -eq '' -or $Answer -match '^[yY]')
}

function Start-DashboardOffer {
  if (-not $NoServe -and (Test-DashboardRunning)) {
    Write-Info "Dashboard already running: $DashUrl"
    return
  }
  if ($NoServe -or -not (Confirm-Installer "Start the dashboard now?")) {
    Write-Info "Dashboard: run  ssg serve  and open $DashUrl"
    return
  }
  $ServeHome = Get-SsgHome
  $ServeLog = Join-Path $ServeHome "serve-install.log"
  $ServeErrLog = Join-Path $ServeHome "serve-install-err.log"
  try {
    New-Item -ItemType Directory -Force -Path $ServeHome | Out-Null
    $ServeProc = Start-Process -WindowStyle Hidden -FilePath $SsgExe -ArgumentList 'serve' `
      -RedirectStandardOutput $ServeLog -RedirectStandardError $ServeErrLog -PassThru
    Start-Sleep -Seconds 1
    if (-not $ServeProc.HasExited) {
      Write-Info "Dashboard started: $DashUrl"
      return
    }
    $ServeText = ''
    foreach ($LogFile in @($ServeLog, $ServeErrLog)) {
      if (Test-Path $LogFile) { $ServeText += [string](Get-Content -Raw -ErrorAction SilentlyContinue $LogFile) }
    }
  } catch { }
  Write-Warn "Dashboard did not start (log: $ServeLog)."
  Write-Warn "  Run:  ssg serve  and open $DashUrl"
}

[string]$FleetCode = ''
if ($env:SSG_FLEET_CODE) {
  $FleetCode = ([string]$env:SSG_FLEET_CODE).ToLowerInvariant()
  Remove-Item Env:SSG_FLEET_CODE -ErrorAction SilentlyContinue
  if ($FleetCode -cnotmatch '^[0-9a-f]{32}\z') {
    Write-Err "Error: SSG_FLEET_CODE is not a valid fleet code (expected 32 hex characters). Get a new code from your fleet administrator"
    Stop-Installer 4
    return
  }
  $Yes = $true
}

# -- Platform ------------------------------------------------------------------
# Architecture detection. Read it from the environment first: PROCESSOR_ARCHITE*
# vars are populated in every PowerShell language mode and survive 'iwr | iex',
# whereas [RuntimeInformation]::OSArchitecture can come back empty under
# ConstrainedLanguage or certain piped-iex hosts and false-reject a valid x64 box.
$Arch = $env:PROCESSOR_ARCHITEW6432
if (-not $Arch) { $Arch = $env:PROCESSOR_ARCHITECTURE }
if (-not $Arch) {
  try { $Arch = [string][System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture } catch { $Arch = '' }
}
if ($Arch -and $Arch -ne 'AMD64' -and $Arch -ne 'X64') {
  Write-Err "Unsupported architecture: $Arch (only x64 is supported on Windows)"
  Write-Err "ARM64 Windows has no native ssg build yet. Track support / file a"
  Write-Err "request: $ReleasesPage"
  Stop-Installer 1
  return
}
$Platform = "win32-x64"
$ExpectedSha = $Sha256Map[$Platform]

# -- Install directory ---------------------------------------------------------
if (-not $InstallDir) {
  $InstallDir = Join-Path $env:LOCALAPPDATA "Programs\ssg"
}

# ssg installs per-user by design (no admin, ever). A caller-supplied
# -InstallDir outside the user's own profile (e.g. Program Files) is the ONE
# case that would genuinely need write access most users don't have -- fail
# fast with the actual reason instead of an unhandled Copy-Item exception
# later. Cheap prefix check against the user's own writable roots; a full ACL
# probe is not warranted for this.
# NOTE: GetFullPath() alone already resolves a relative $InstallDir against
# the current directory -- do NOT wrap it in Join-Path (Get-Location) first.
# $InstallDir is an ABSOLUTE path by default (%LOCALAPPDATA%\Programs\ssg),
# and PowerShell's Join-Path naively concatenates two absolute paths (e.g.
# "C:\cwd" + "C:\LOCALAPPDATA\...") into an invalid "C:\cwd\C:\..." string,
# which GetFullPath then throws NotSupportedException on -- reproduced live
# 2026-08-18: this previously broke EVERY default (non -InstallDir) run.
$InstallDirFull = [System.IO.Path]::GetFullPath($InstallDir)
$UserRoots = @($env:LOCALAPPDATA, $env:USERPROFILE, $env:APPDATA, $env:TEMP) |
  Where-Object { $_ } |
  ForEach-Object { [System.IO.Path]::GetFullPath($_).TrimEnd('\') }
$InUserRoot = $false
foreach ($Root in $UserRoots) {
  if ($InstallDirFull -ieq $Root -or $InstallDirFull.StartsWith("$Root\", [StringComparison]::OrdinalIgnoreCase)) {
    $InUserRoot = $true
    break
  }
}
if (-not $InUserRoot) {
  Write-Err "-InstallDir '$InstallDir' is outside your user profile."
  Write-Err "ssg installs per-user by design and does NOT need admin rights."
  Write-Err "Use the default (%LOCALAPPDATA%\Programs\ssg) instead of a machine-wide"
  Write-Err "location like Program Files -- a shared/machine-wide install is the only"
  Write-Err "case that would need admin, and this installer intentionally doesn't do that."
  Write-Err "Rerun without -InstallDir to use the default automatically:"
  Write-Err "  .\install.ps1 -Yes"
  Stop-Installer 1
  return
}

if (-not (Test-Path $InstallDir)) {
  if (-not $DryRun) { New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null }
}

# -- Header --------------------------------------------------------------------
Write-Host ""
Write-Host "  SigmaShake Installer" -ForegroundColor White -NoNewline
Write-Host "  ssg $Version | $Platform -> $InstallDir"
Write-Host ""


# -- Download ------------------------------------------------------------------
$CdnUrl = if ($BaseUrl) { "$BaseUrl/cli/$Version/ssg-$Platform.zip" } else { "https://github.com/sigmashakeinc/sigmashake/releases/download/ssg-v$Version/ssg-$Platform.zip" }
$TmpDir = [System.IO.Path]::GetTempPath() + [System.IO.Path]::GetRandomFileName()
$Archive = Join-Path $TmpDir "ssg.zip"

if (-not $DryRun) { New-Item -ItemType Directory -Force -Path $TmpDir | Out-Null }

# Y32: bound the download. install.sh uses curl --max-time 120, so use 120 s
# here. A black-holed connection then fails with a timeout message and exit 1
# and does not hang the installer.
$DownloadTimeoutSec = 120
$DownloadMs = 0
$ExtractMs = 0
$VerifyMs = 0

try {
  Write-Info "Downloading from GitHub Releases..."
  $SwPhase = [Diagnostics.Stopwatch]::StartNew()
  if ($DryRun) {
    Write-Warn "[dry-run] would fetch: $CdnUrl"
    if ($ProxyUrl) { Write-Warn "[dry-run] would use proxy: $ProxyUrl" }
  } else {
    $ProgressPreference = 'SilentlyContinue'
    if ($ProxyUrl) {
      Write-Info "Using proxy: $ProxyUrl"
      Invoke-WebRequest -Uri $CdnUrl -OutFile $Archive -UseBasicParsing -TimeoutSec $DownloadTimeoutSec -Proxy $ProxyUrl
    } else {
      Invoke-WebRequest -Uri $CdnUrl -OutFile $Archive -UseBasicParsing -TimeoutSec $DownloadTimeoutSec
    }
    $ProgressPreference = 'Continue'
    $DownloadMs = $SwPhase.ElapsedMilliseconds
  }

  # -- Extract -----------------------------------------------------------------
  Write-Info "Extracting binaries..."
  $SwPhase = [Diagnostics.Stopwatch]::StartNew()
  if (-not $DryRun) {
    $ExtractDir = Join-Path $TmpDir "extracted"
    New-Item -ItemType Directory -Force -Path $ExtractDir | Out-Null
    Expand-Archive -Path $Archive -DestinationPath $ExtractDir -Force
    $SsgBin = Join-Path $ExtractDir "ssg.exe"
    if (-not (Test-Path $SsgBin)) {
      Write-Err "Binary not found (expected ssg.exe at the archive root)"
      Write-Err "If this is unexpected, antivirus/Defender may have quarantined it"
      Write-Err "during extraction. Check quarantine history:"
      Write-Err "  Get-MpThreatDetection"
      Write-Err "Then re-download the signed binary and re-run this installer:"
      Write-Err "  $CdnUrl"
      Write-Err "Do not add a blanket Defender exclusion -- verify the detection first."
      Stop-Installer 1
      return
    }
    $ExtractMs = $SwPhase.ElapsedMilliseconds
  }

  # -- SHA256 integrity check ---------------------------------------------------
  Write-Info "Verifying integrity..."
  $SwPhase = [Diagnostics.Stopwatch]::StartNew()
  if (-not $DryRun) {
    $Actual = (Get-FileHash -Algorithm SHA256 -Path $SsgBin).Hash.ToLower()
    if ($Actual -ne $ExpectedSha) {
      Write-Err "SHA256 mismatch -- refusing to install"
      Write-Err "  expected: $ExpectedSha"
      Write-Err "  got:      $Actual"
      Write-Err "Report issues at: $ReleasesPage"
      Stop-Installer 1
      return
    }
    $VerifyMs = $SwPhase.ElapsedMilliseconds
    Write-Info "Integrity verified."
  }

  # -- Install ------------------------------------------------------------------
  if ($DryRun) {
    Write-Warn "[dry-run] would install to: $InstallDir"
    Write-Warn "[dry-run] files: ssg.exe  ssg-hookw.exe  (+ any archive-root sidecars)"
    Write-Warn "[dry-run] would also install: public\ (dashboard React SPA assets)"
    Write-Host ""
    Write-Info "Dry-run complete -- no files written."
    Stop-Installer 0
    return
  }

  # Copy every top-level file in the archive so ssg auto-discovers co-binaries as siblings.
  $Installed = 0
  Get-ChildItem -Path $ExtractDir -File | ForEach-Object {
    $Dest = Join-Path $InstallDir $_.Name
    Copy-Item -Path $_.FullName -Destination $Dest -Force
    $Installed++
  }
  if ($Installed -eq 0) {
    Write-Err "No files found in the archive -- download may be corrupt"
    Write-Err "Re-run this installer to retry the download:  .\install.ps1 -Yes"
    Write-Err "If it keeps happening, report at: $ReleasesPage"
    Stop-Installer 1
    return
  }
  Write-Info "Installed $Installed files to $InstallDir"

  # -- Install dashboard SPA (legacy archives only) -----------------------------
  # The shipped Go ssg.exe embeds its React dashboard at compile time
  # (sigmashake-gov/go/internal/server/assets.go's `//go:embed spa/index.html
  # spa/assets`) and ignores any on-disk public\ dir -- ssg serve renders the
  # SPA from the binary itself, no filesystem read involved. This block only
  # matters for legacy/Bun-path archives that still ship a public\ folder
  # alongside ssg.exe; current Go-runtime archives omit it and Test-Path
  # below skips silently, which is expected, not an error. Mirrors install.sh.
  $PublicSrc = Join-Path $ExtractDir "public"
  if (Test-Path $PublicSrc) {
    $PublicDst = Join-Path $InstallDir "public"
    if (Test-Path $PublicDst) { Remove-Item -Recurse -Force $PublicDst }
    Copy-Item -Path $PublicSrc -Destination $PublicDst -Recurse -Force
    Write-Info "Installed dashboard assets to $PublicDst"
  }

  # -- Add to PATH --------------------------------------------------------------
  # A standalone CLI is an explicit ownership choice, so it must win over the
  # console twin bundled by SigmaShake Desktop and over WindowsApps/MSIX aliases.
  # Normalize exact tokens (never substring-match) and prepend this directory.
  $InstallDirNormalized = $InstallDir.Trim().Trim('"').TrimEnd('\')

  # Manual step: prepend to the current User PATH. setx would overwrite the
  # User PATH with the merged PATH and cut it at 1024 characters.
  $PathHintDir = $InstallDir.Replace("'", "''")
  $PathHint = "[Environment]::SetEnvironmentVariable('Path', '$PathHintDir;' + [Environment]::GetEnvironmentVariable('Path','User'), 'User')"

  $PathChanged = $false
  if ($NoModifyPath) {
    Write-Warn "Skipping the PATH update (-NoModifyPath)."
    Write-Warn "Add it yourself so new terminals can find ssg:"
    Write-Warn "  $PathHint"
  } elseif ($PathScope -eq 'None') {
    Write-Warn "Skipping persistent PATH update (SSG_INSTALL_PATH_SCOPE=None)."
    Write-Warn "Add it manually so new terminals can find ssg:"
    Write-Warn "  $PathHint"
  } else {
    try {
      $UserPath = [Environment]::GetEnvironmentVariable('Path', $PathScope)
      $ScopeLabel = if ($PathScope -eq 'User') { 'User' } else { 'current-process' }
      $PathEntriesAll = @($UserPath -split ';' | ForEach-Object { $_.Trim() } | Where-Object { $_ })
      $PathMatches = @($PathEntriesAll | Where-Object { $_.Trim('"').TrimEnd('\') -ieq $InstallDirNormalized })
      if ($PathMatches.Count -eq 1 -and $PathEntriesAll[0].Trim('"').TrimEnd('\') -ieq $InstallDirNormalized) {
        Write-Info "$InstallDir is already first on your $ScopeLabel PATH. No change made."
      } else {
        $UserPathEntries = @($PathEntriesAll | Where-Object { $_.Trim('"').TrimEnd('\') -ine $InstallDirNormalized })
        $NewPath = (@($InstallDir) + $UserPathEntries) -join ';'
        [Environment]::SetEnvironmentVariable('Path', $NewPath, $PathScope)
        $PathChanged = $true
        # Testability marker: only ever printed when SSG_INSTALL_PATH_SCOPE is
        # explicitly overridden away from the default 'User' (i.e. only under
        # the hermetic test suite / an intentional advanced invocation) -- never
        # printed for a normal production install.
        if ($PathScope -ne 'User') { Write-Host "TEST_NEWPATH:$NewPath" }
        Write-Info "Prioritized $InstallDir on your $ScopeLabel PATH"
        # Undo step: drop only this directory from the same PATH scope.
        $UndoDir = $InstallDirNormalized.Replace("'", "''")
        $UndoCmd = "[Environment]::SetEnvironmentVariable('Path', ((([Environment]::GetEnvironmentVariable('Path', '$PathScope') -split ';') | Where-Object { `$_.Trim('""').TrimEnd('\') -ine '$UndoDir' }) -join ';'), '$PathScope')"
        Write-Info "  To undo:  $UndoCmd"
        Write-Info "  Or use -NoModifyPath on the next run to skip this change."
      }
    } catch {
      # WIN-INSTALL-PS1-PATH-WRITE-NONFATAL: the binary is already installed
      # at this point (file copy above succeeded) -- a registry PATH-write
      # failure (e.g. HKCU\Environment locked down by Group Policy on a
      # managed device) must degrade to a clear manual next step, not get
      # mislabeled as an install failure by the outer catch block below.
      Write-Host ""
      Write-Warn "Could not update your persistent User PATH: $($_.Exception.Message)"
      Write-Warn "ssg IS installed at $InstallDir -- add it to PATH manually:"
      Write-Warn "  $PathHint"
    }
  }

  if (-not $NoModifyPath) {
    $ProcessPathEntries = @(
      $env:Path -split ';' |
        ForEach-Object { $_.Trim() } |
        Where-Object { $_ -and $_.Trim('"').TrimEnd('\') -ine $InstallDirNormalized }
    )
    $env:Path = (@($InstallDir) + $ProcessPathEntries) -join ';'
  }
  if ($PathChanged) {
    Write-Warn "Open a new terminal for PATH changes to take effect in other applications."
  }

  # -- PATH shadowing detection -------------------------------------------------
  # An older ssg earlier in PATH (Machine PATH, npm/pnpm/Bun shim, winget, MSI)
  # keeps winning after a "successful" install -- detect it and say so loudly.
  $InstalledExe = Join-Path $InstallDir 'ssg.exe'
  $ShadowCmd = Get-Command ssg -ErrorAction SilentlyContinue
  if ($ShadowCmd -and $ShadowCmd.Source) {
    $SamePath = $false
    try {
      $SamePath = ([System.IO.Path]::GetFullPath($ShadowCmd.Source) -ieq [System.IO.Path]::GetFullPath($InstalledExe))
    } catch { $SamePath = $false }
    if (-not $SamePath) {
      Write-Host ""
      Write-Warn "PATH SHADOWING DETECTED: running 'ssg' still resolves to:"
      Write-Warn "  $($ShadowCmd.Source)"
      Write-Warn "  installed binary: $InstalledExe"
      if ($ShadowCmd.Source -match 'pnpm') {
        Write-Warn "  Remove the old pnpm install:  pnpm remove -g @sigmashake/ssg"
      } elseif ($ShadowCmd.Source -match 'npm|node_modules') {
        Write-Warn "  Remove the old npm install:   npm uninstall -g @sigmashake/ssg"
      } elseif ($ShadowCmd.Source -match '\.bun') {
        Write-Warn "  Remove the old Bun install:   bun remove -g @sigmashake/ssg"
      } else {
        Write-Warn "  Remove or upgrade the old install at the path above."
      }
      Write-Warn "  Then open a NEW terminal and verify:  ssg --version   (expect $Version)"
    }
  }

  Write-Host ""
  Write-Info "ssg $Version installed to $InstallDir."
  Write-Host ""


  # -- First-time setup + daemon + account link + status (all timed) ----------
  $SsgExe = Join-Path $InstallDir "ssg.exe"
  $FleetMs = 'skipped'
  $FleetEnrolled = $false
  $FleetExitEnrolledWithWarning = 6
  $InitMs = 'skipped'
  $DaemonMs = 'skipped'
  $AuthMs = 'skipped'
  $StatusMs = 'skipped'
  $Result = 'ok'
  $RunSetup = (-not $NoSetup) -and ($Yes -or [Environment]::UserInteractive)

  if ($RunSetup) {
    Write-Host "  Running first-time setup..." -ForegroundColor White
    Write-Host ""

    # -- Fleet enrollment -------------------------------------------------
    if ($FleetCode) {
      $SwPhase = [Diagnostics.Stopwatch]::StartNew()
      $FleetRc = 0
      $PrevEapFleet = $ErrorActionPreference
      try {
        $ErrorActionPreference = 'Continue'
        $env:SSG_FLEET_CODE = $FleetCode
        & $SsgExe fleet enroll
        $FleetRc = $LASTEXITCODE
      } catch {
        $FleetRc = 1
      } finally {
        Remove-Item Env:SSG_FLEET_CODE -ErrorAction SilentlyContinue
        $ErrorActionPreference = $PrevEapFleet
      }
      $FleetMs = $SwPhase.ElapsedMilliseconds
      $FleetCode = ''
      if ($FleetRc -eq 0) {
        $FleetEnrolled = $true
      } elseif ($FleetRc -eq $FleetExitEnrolledWithWarning) {
        $FleetEnrolled = $true
        Write-Warn "This machine is enrolled in Fleet."
      } else {
        Write-Err "Error: fleet enrollment failed (exit $FleetRc). The code may be expired, used, or revoked. Get a new code from your fleet administrator and run it again."
        Stop-Installer 5
        return
      }
    }

    # `ssg init` is a per-project step. The binary is already installed. A cwd
    # that is not writable (for example C:\Windows\System32) is not an install
    # failure. The installer defers init and prints the next step. A real init
    # failure in a writable cwd still exits with the init exit code.
    $SwPhase = [Diagnostics.Stopwatch]::StartNew()
    $InitRc = 0
    $InitDeferred = $false
    if (Test-CwdWritable) {
      try {
        if ($Yes) {
          & $SsgExe init -y --accept-terms
        } else {
          & $SsgExe setup
        }
        $InitRc = $LASTEXITCODE
      } catch {
        $InitRc = 1
      }
      $InitMs = $SwPhase.ElapsedMilliseconds
    } else {
      $InitDeferred = $true
    }
    if ($InitRc -ne 0) {
      if ($Yes) {
        Write-Err "First-time setup failed (exit $InitRc). Rerun: ssg init -y --accept-terms"
        Write-Err "  Run it inside your project:  cd <your project>; ssg init -y --accept-terms"
        Stop-Installer $InitRc
        return
      } else {
        # The interactive wizard failing/cancelling is not fatal -- ssg is
        # already installed -- but it IS a non-fatal failure of this step.
        Write-Warn "First-time setup did not complete cleanly (exit $InitRc). Rerun: ssg init"
        Write-Warn "  Run it inside your project:  cd <your project>; ssg init"
        $Result = 'partial'
      }
    }

    # -- Daemon -------------------------------------------------------------
    $SwPhase = [Diagnostics.Stopwatch]::StartNew()
    # $ErrorActionPreference = 'Stop' (script-wide, above) makes Windows
    # PowerShell 5.1 treat ANY stderr text written by a native command
    # invoked via `&` as a terminating NativeCommandError -- independent of
    # `*> $null` redirecting the stream, and independent of exit code -- so a
    # perfectly-expected "daemon not reachable" message on `ssg daemon
    # --status` (exit 1, with a one-line stderr explanation) was jumping
    # straight to the outer catch instead of falling through to the
    # spawn-and-poll branch below. Locally relax to 'Continue' for exactly
    # these native calls so $LASTEXITCODE -- not stderr content -- decides
    # daemon liveness, restoring the script-wide preference afterward either
    # way.
    $PrevEap = $ErrorActionPreference
    try {
      $ErrorActionPreference = 'Continue'
      & $SsgExe daemon --status *> $null
      $DaemonUp = ($LASTEXITCODE -eq 0)
      if ($FleetEnrolled -and $DaemonUp) {
        # A daemon that started before enrollment has old credentials. Restart
        # it so it reads the new agent credentials. Use `ssg daemon --stop` to
        # stop it.
        & $SsgExe daemon --stop *> $null
        $WaitedStop = 0
        while ($DaemonUp -and $WaitedStop -lt 10000) {
          Start-Sleep -Milliseconds 250
          $WaitedStop += 250
          & $SsgExe daemon --status *> $null
          $DaemonUp = ($LASTEXITCODE -eq 0)
        }
        if ($DaemonUp) {
          # The daemon reads agent.jwt again at every fleet heartbeat (every 5
          # minutes). See sigmashake-gov/go/internal/daemon/fleet_heartbeat.go.
          # So the old daemon still picks up the new enrollment.
          Write-Warn "The old governance daemon did not stop within 10s. It reads agent.jwt at every heartbeat, so the new enrollment still takes effect."
          Write-Warn "  To restart it by hand:  ssg daemon --stop; ssg daemon"
        } else {
          Write-Info "Restarting governance daemon after fleet enrollment."
        }
      }
      if ($DaemonUp) {
        Write-Info "Governance daemon already running."
      } else {
        # Redirect the detached daemon's stdio to log files under the ssg
        # home rather than inheriting the installer's own streams -- on the
        # `irm | iex` path those streams trace back to the network response;
        # an inherited handle there can keep that read/eval pipeline from
        # completing even after this script has exited.
        $SsgHomeForDaemon = Get-SsgHome
        New-Item -ItemType Directory -Force -Path $SsgHomeForDaemon | Out-Null
        $DaemonOutLog = Join-Path $SsgHomeForDaemon "daemon-install.log"
        $DaemonErrLog = Join-Path $SsgHomeForDaemon "daemon-install-err.log"
        Start-Process -WindowStyle Hidden -FilePath $SsgExe -ArgumentList 'daemon' `
          -RedirectStandardOutput $DaemonOutLog -RedirectStandardError $DaemonErrLog | Out-Null
        $Waited = 0
        while ($Waited -lt 10000) {
          Start-Sleep -Milliseconds 250
          $Waited += 250
          & $SsgExe daemon --status *> $null
          if ($LASTEXITCODE -eq 0) { $DaemonUp = $true; break }
        }
        if ($DaemonUp) {
          Write-Info "Governance daemon started."
        } else {
          Write-Warn "Governance daemon did not come up within 10s. Start it manually: ssg daemon"
          $Result = 'partial'
        }
      }
    } catch {
      Write-Warn "Governance daemon check failed: $($_.Exception.Message). Start it manually: ssg daemon"
      $Result = 'partial'
    } finally {
      $ErrorActionPreference = $PrevEap
    }
    $DaemonMs = $SwPhase.ElapsedMilliseconds

    # -- Status -------------------------------------------------------------
    if ($InitDeferred) {
      Write-Warn "ssg init was skipped: $($PWD.ProviderPath) is not writable or is a system folder."
      Write-Warn "  Next step, in your project:  cd <your project>; ssg init -y --accept-terms"
    } else {
      $SwPhase = [Diagnostics.Stopwatch]::StartNew()
      try {
        & $SsgExe status
        if ($LASTEXITCODE -ne 0) {
          Write-Warn "ssg status reported a problem (exit $LASTEXITCODE). Check: ssg status"
          $Result = 'partial'
        }
      } catch {
        Write-Warn "ssg status reported a problem: $($_.Exception.Message). Check: ssg status"
        $Result = 'partial'
      }
      $StatusMs = $SwPhase.ElapsedMilliseconds
    }
    if ($FleetEnrolled) {
      Write-Host "  Fleet: this machine is enrolled."
    }
    if (-not $InitDeferred) {
      Start-DashboardOffer
    }
  } else {
    if ($FleetCode) {
      Write-Warn "SSG_FLEET_CODE was set, but setup did not run (-NoSetup). This machine is not enrolled."
      Write-Warn "  To enroll later, rerun the installer without -NoSetup,"
      Write-Warn "  or run:  `$env:SSG_FLEET_CODE='<your code>'; ssg fleet enroll"
    }
    Write-Host "  Next steps: " -NoNewline -ForegroundColor White
    Write-Host "ssg init  ->  ssg status"
    Write-Host ""
  }

  # -- Timing line + JSON -------------------------------------------------------
  # $Result = 'partial' means a STEP FAILED (daemon didn't come up, auth
  # failed, or status failed) above -- never for a step skipped by design
  # (-NoSetup, -NoAuth, or no token/no interactive session for auth).
  # over-budget is purely a total_ms vs target_ms signal and does not itself
  # imply any step failed.
  $TargetMs = 60000
  $TotalMs = $SwTotal.ElapsedMilliseconds - $AuthExcludeMs
  if ($TotalMs -gt $TargetMs) {
    $Result = 'over-budget'
  }

  Write-Host "ssg-install-timing: installer=ps1 os=windows arch=x64 version=$Version fetch_ms=skipped download_ms=$DownloadMs verify_ms=$VerifyMs extract_ms=$ExtractMs fleet_ms=$FleetMs init_ms=$InitMs daemon_ms=$DaemonMs auth_ms=$AuthMs status_ms=$StatusMs total_ms=$TotalMs target_ms=$TargetMs result=$Result"

  try {
    $TimingHome = Get-SsgHome
    New-Item -ItemType Directory -Force -Path $TimingHome | Out-Null
    $TimingPath = Join-Path $TimingHome "install-timing.json"
    $TimingObj = [ordered]@{
      installer   = "ps1"
      os          = "windows"
      arch        = "x64"
      version     = $Version
      fetch_ms    = "skipped"
      download_ms = $DownloadMs
      verify_ms   = $VerifyMs
      extract_ms  = $ExtractMs
      fleet_ms    = $FleetMs
      init_ms     = $InitMs
      daemon_ms   = $DaemonMs
      auth_ms     = $AuthMs
      status_ms   = $StatusMs
      total_ms    = $TotalMs
      target_ms   = $TargetMs
      result      = $Result
      recorded_at = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
    }
    # PS 5.1 Set-Content -Encoding UTF8 adds a BOM. A BOM breaks JSON parsers.
    # Write UTF-8 without a BOM.
    [IO.File]::WriteAllText($TimingPath, ($TimingObj | ConvertTo-Json), (New-Object Text.UTF8Encoding($false)))
  } catch { }

  # $Result = 'partial' is the only non-fatal-but-non-zero outcome: a real
  # step failed above (its own Write-Warn/next-step hint was already printed
  # at the point of failure). over-budget and steps skipped by design both
  # exit 0.
  if ($Result -eq 'partial') {
    Stop-Installer 3
    return
  }
  Stop-Installer 0
  return

} catch {
  # Translate the common Windows failure classes into an actionable next
  # step, then re-throw so the failure is never silently swallowed. None of
  # these ever require admin -- ssg installs per-user by design.
  $Ex = $_.Exception
  $ExMsg = "$($Ex.Message)"
  Write-Host ""
  # WIN-INSTALL-PS1-NETWORK-ERROR-GENERIC fix: Invoke-WebRequest failures were
  # falling through to the generic "Install failed: <raw .NET message>" branch
  # below, unlike install.sh's more specific download-failure guidance. Every
  # branch here was verified live against this host's real network stack:
  #   - DNS lookup failure   -> WebException, Status=NameResolutionFailure,
  #     message "The remote name could not be resolved: '<host>'"
  #   - host unreachable     -> WebException, Status=ConnectFailure,
  #     message "Unable to connect to the remote server"
  #   - HTTP 404 (artifact missing) -> WebException, Status=ProtocolError,
  #     Response.StatusCode.value__ = 404
  #   - TLS/SSL handshake failure -> WebException, Status=TrustFailure or
  #     SecureChannelFailure (typically a corporate TLS-intercepting proxy)
  $WebEx = $null
  if ($Ex -is [System.Net.WebException]) { $WebEx = $Ex }
  elseif ($Ex.InnerException -is [System.Net.WebException]) { $WebEx = $Ex.InnerException }
  $HttpStatus = $null
  if ($WebEx -and $WebEx.Response -and $WebEx.Response.StatusCode) {
    $HttpStatus = [int]$WebEx.Response.StatusCode
  }
  if ($ProxyUrl -and (($WebEx -and ($WebEx.Status -eq [System.Net.WebExceptionStatus]::ConnectFailure -or
             $WebEx.Status -eq [System.Net.WebExceptionStatus]::NameResolutionFailure -or
             $WebEx.Status -eq [System.Net.WebExceptionStatus]::Timeout -or
             $WebEx.Status -eq [System.Net.WebExceptionStatus]::ProxyNameResolutionFailure -or
             $WebEx.Status -eq [System.Net.WebExceptionStatus]::SendFailure)) -or
            $ExMsg -match 'Unable to connect to the remote server|No connection could be made|timed out|could not be resolved|underlying connection was closed')) {
    Write-Err "Could not connect via the configured proxy: $ProxyUrl"
    Write-Err "Bypass it and connect directly:"
    Write-Err "  `$env:SSG_INSTALL_NO_PROXY = '1'"
    Write-Err "  .\install.ps1 -Yes -NoProxy"
    Write-Err "Or fix/unset the proxy:  Remove-Item Env:\HTTPS_PROXY -ErrorAction SilentlyContinue"
  } elseif (($WebEx -and $WebEx.Status -eq [System.Net.WebExceptionStatus]::NameResolutionFailure) -or
      $ExMsg -match 'remote name could not be resolved') {
    Write-Err "Could not resolve the download host (DNS lookup failed)."
    Write-Err "Check your network connection / DNS settings, or try a different"
    Write-Err "network (e.g. mobile hotspot) and re-run this installer."
    Write-Err "URL: $CdnUrl"
  } elseif ($HttpStatus -eq 404) {
    Write-Err "Artifact not found (HTTP 404): $CdnUrl"
    Write-Err "ssg $Version may not be published for $Platform yet."
    Write-Err "Check the releases page: $ReleasesPage"
    Write-Err "Then re-run with that version:  .\install.ps1 -Yes -Version <published-version>"
    Write-Err "Or omit -Version to use this installer's own built-in default release."
    Write-Err "Retry shortly, or see $ReleasesPage."
  } elseif (($WebEx -and ($WebEx.Status -eq [System.Net.WebExceptionStatus]::TrustFailure -or
             $WebEx.Status -eq [System.Net.WebExceptionStatus]::SecureChannelFailure)) -or
            $ExMsg -match 'trust relationship|SSL/TLS|secure channel|certificate') {
    Write-Err "TLS/SSL handshake failed connecting to the download host."
    Write-Err "This usually means a corporate proxy or antivirus is intercepting HTTPS"
    Write-Err "with an untrusted certificate. Try a different network, or ask your IT"
    Write-Err "team to trust the proxy's CA certificate, then re-run this installer."
    Write-Err "Report issues at: $ReleasesPage"
  } elseif (($WebEx -and $WebEx.Status -eq [System.Net.WebExceptionStatus]::ConnectFailure) -or
            $ExMsg -match 'Unable to connect to the remote server|No connection could be made|timed out') {
    Write-Err "Could not reach the download host (connection failed or timed out)."
    Write-Err "Check your internet connection, or a firewall/proxy that may be"
    Write-Err "blocking outbound HTTPS, then re-run this installer."
    Write-Err "URL: $CdnUrl"
  } elseif ($Ex -is [System.UnauthorizedAccessException] -or $ExMsg -match 'Access to the path .* is denied') {
    Write-Err "Access denied writing to $InstallDir"
    Write-Err "This does NOT mean you need admin. Most likely:"
    Write-Err "  1. ssg.exe (or SigmaShake Desktop) is running and has the file locked"
    Write-Err "     -> close it, then re-run this installer."
    Write-Err "  2. A PRIOR install run under an elevated/admin PowerShell left a"
    Write-Err "     restrictive ACL on $InstallDir"
    Write-Err "     -> delete that folder (un-elevated) and re-run this installer."
    Write-Err "  3. Or just install somewhere else you can already write to:"
    Write-Err "     .\install.ps1 -Yes -InstallDir <alt-dir>"
  } elseif ($Ex -is [System.IO.IOException] -or $ExMsg -match 'being used by another process|cannot access the file') {
    Write-Err "A file in $InstallDir is locked or in use."
    Write-Err "This is usually antivirus/EDR scanning the just-extracted binary, or"
    Write-Err "ssg.exe still running. Close ssg / SigmaShake Desktop, wait a moment"
    Write-Err "for any AV scan to finish, then re-run:  .\install.ps1 -Yes"
  } else {
    Write-Err "Install failed: $ExMsg"
    Write-Err "This installer never requires admin/elevated rights -- elevating"
    Write-Err "is not the fix for this error."
    Write-Err "Report issues at: $ReleasesPage"
  }
  throw
} finally {
  if (Test-Path $TmpDir) { Remove-Item -Recurse -Force $TmpDir -ErrorAction SilentlyContinue }
}
