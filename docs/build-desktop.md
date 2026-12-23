# Build SigmaShake Desktop

SigmaShake Desktop is a native shell for each operating system. A shell starts the ssg daemon and the ssg dashboard server. It shows the dashboard in a web view. It handles first-run setup, autostart, the tray and updates.

| OS | Directory | Stack |
|---|---|---|
| Linux | `sigmashake-desktop-linux` | Go and Wails v2 (WebKitGTK) |
| macOS | `sigmashake-desktop-mac` | Swift, AppKit, WKWebView and Sparkle |
| Windows | `sigmashake-desktop-windows` | C# on .NET 8, WinForms and WebView2 |

All commands run from the root of this repository. The shells use relative paths to `shared/`, `sigmashake-framework/`, `sigmashake-vitals/` and `sigmashake-openrig/`. Do not move a shell directory.

## What a shell needs

1. The ssg binary. Build ssg first. Follow the ssg build guide of this repository. Each shell looks for ssg in these places, in this order:
   - Linux: `$SSG_BIN`, then `binaries/ssg` next to the executable, then your home directory, then the well-known directories, then `PATH`.
   - macOS: the `--ssg=<path>` option of `scripts/build-app.ts`, then `binaries/ssg`, then `sigmashake-gov/dist/ssg-darwin-<arch>`.
   - Windows: `$SSG_BIN`, then `binaries\ssg-hookw.exe` and `binaries\ssg.exe` next to the executable, then the `bin` directory in the SigmaShake home directory, then `PATH`.
2. Two helper daemons, `sigmashake-vitals` and `openrigd`. Both are Go programs with no third-party dependency. A release build compiles them from `sigmashake-vitals/go` and `sigmashake-openrig`. A local build runs without them.
3. The setup and wizard views. The Linux shell commits the bundled views. The macOS and Windows builds bundle them with Bun. The bundler reads two files of `sigmashake-gov`: `src/client/core/categories.ts` and `src/client/core/agent-catalog/toggle-catalog.ts`. Keep `sigmashake-gov` in the tree.

## Linux

### Prerequisites

| Tool | Version |
|---|---|
| Go | 1.26 (the `go.mod` toolchain line is `go1.26.12`) |
| Wails CLI | v2.13.0 |
| C compiler and `pkg-config` | any current version |
| GTK 3 and WebKitGTK 4.1 development packages | `libgtk-3-dev`, `libwebkit2gtk-4.1-dev` |
| Bun | 1.x, only to bundle the views again |

The Wails build needs the Go toolchain 1.26.12. Wails v2.13.0 fails in its binding step on Go 1.27. Set `GOTOOLCHAIN=go1.26.12` for every Go command when your Go is newer.

Install the packages on Debian or Ubuntu:

```sh
sudo apt install build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev
```

Install the Wails CLI:

```sh
GOTOOLCHAIN=go1.26.12 go install github.com/wailsapp/wails/v2/cmd/wails@v2.13.0
```

### Build

```sh
cd sigmashake-desktop-linux
GOTOOLCHAIN=go1.26.12 wails build -platform linux/amd64 -clean -nosyncgomod -trimpath \
  -tags webkit2_41 -ldflags "-s -w"
```

The binary is `build/bin/SigmaShakeDesktop`.
This build has the version `dev`. A `dev` build does not update itself to a published release.

Do not use `scripts/build-publish-linux.sh` for a local build. It is the release script of the maintainers.

Build the helper daemons (optional):

```sh
( cd sigmashake-vitals/go && CGO_ENABLED=0 go build -tags ssgbundled -trimpath -o ../../sigmashake-desktop-linux/build/bin/binaries/sigmashake-vitals ./cmd/sigmashake-vitals )
( cd sigmashake-openrig && CGO_ENABLED=0 go build -tags ssgbundled -trimpath -o ../sigmashake-desktop-linux/build/bin/binaries/openrigd ./cmd/openrigd )
```

### Run

```sh
SSG_BIN=/path/to/ssg ./build/bin/SigmaShakeDesktop
```

### Check

This snapshot holds no Go test files for the Linux shell. The build and the vet check are the checks:

```sh
GOTOOLCHAIN=go1.26.12 go vet -tags webkit2_41 ./...
```

### Bundle the views again

```sh
bun scripts/bundle-views.ts
```

## macOS

### Prerequisites

| Tool | Version |
|---|---|
| macOS | 14 or newer (`platforms: [.macOS(.v14)]`) |
| Swift | 5.10 or newer (Xcode 15.3 or newer) |
| Sparkle | 2.9.2 (SwiftPM fetches it) |
| Bun | 1.x |
| Go | 1.26, only to build the helper daemons |
| `jq`, `lipo`, `codesign` | from macOS and the Xcode command-line tools |

### Build for local use (debug)

The bundled-ssg signature check in a release build accepts only an ssg signed by the SigmaShake release team. A release build that you make yourself refuses your own ssg. Use the debug build for local work. The debug build skips the check when `SSG_DESKTOP_DEV=1`.

```sh
cd sigmashake-desktop-mac
swift build -j 4
bun scripts/bundle-views.ts
bun scripts/build-app.ts --debug --ssg=/path/to/ssg
```

The app is `build/SigmaShake Desktop.app`. The script signs it ad hoc. An ad-hoc signature runs on the Mac that built it.

### Run the debug build

Start the executable from a shell. Do not use `open`: `open` does not pass shell variables to the app.

```sh
SSG_DESKTOP_DEV=1 "build/SigmaShake Desktop.app/Contents/MacOS/SigmaShakeDesktop"
```

### Build for release

A release build needs an ssg that is signed by the team that `Sources/SigmaShakeDesktop/SsgSignatureCheck.swift` names. To ship your own release build, change that team to your own, and sign ssg with it.

```sh
swift build -c release -j 4
bun scripts/bundle-views.ts
bun scripts/build-app.ts --swift-exe="$PWD/.build/release/SigmaShakeDesktop" --ssg=/path/to/ssg
```

For a universal binary, run the steps of `scripts/mac-build-steps.sh` in this order:

```sh
bash scripts/mac-build-steps.sh slice-arm64
bash scripts/mac-build-steps.sh slice-x86-lipo
bash scripts/mac-build-steps.sh assemble
bash scripts/mac-build-steps.sh selfcheck
```

The `assemble` step takes ssg from `binaries/ssg` or from `sigmashake-gov/dist/ssg-darwin-<arch>`. The helper daemons are built when `go` is on the `PATH`.

### Sign and distribute

Sign with your own Developer ID identity, or run the app unsigned.

- To sign, use `codesign` with the entitlements in `Support/SigmaShakeDesktop.swift.entitlements`. Then notarize with `xcrun notarytool`.
- This repository does not ship a notarization script.
- The `dmg` step of `scripts/mac-build-steps.sh` reads the name and the team from `MAC_APP_DIST_NAME` and `MAC_TEAM_ID`. Set both to your own values before you run it.
- `Support/Info.plist` holds the update feed (`SUFeedURL`) and the Sparkle public key (`SUPublicEDKey`) of the SigmaShake release channel. Replace both when you publish your own build.

### Known limits

- The macOS build cannot run on Linux or Windows.

## Windows

### Prerequisites

| Tool | Version |
|---|---|
| Windows | 10 version 1809 (build 17763) or newer, x64 |
| .NET SDK | 8 (target framework `net8.0-windows10.0.19041.0`) |
| WebView2 Evergreen Runtime | current (the app uses NuGet package `Microsoft.Web.WebView2` 1.0.2792.45) |
| Bun | 1.x |
| Git Bash, `jq`, `sha256sum` | only for `build/release.sh` |
| NSIS (`makensis`) | only to build the installer |

### Build

```powershell
cd sigmashake-desktop-windows
bun scripts/bundle-views.ts
dotnet build SigmaShakeDesktop.sln -c Debug -p:SSG_NO_OBFUSCATE=1
```

A Release build runs Obfuscar. It restores the local dotnet tool `obfuscar.globaltool` from `.config/dotnet-tools.json`. Set `SSG_NO_OBFUSCATE=1` to skip it.

### Run

```powershell
$env:SSG_BIN = "C:\path\to\ssg.exe"
dotnet run --project src/SigmaShake.Desktop -c Debug
```

### Check

```powershell
dotnet test test/SigmaShake.Desktop.Tests -c Debug
```

### Package and sign

`build/release.sh` publishes a framework-dependent and a self-contained build. It needs a staged ssg in `src/SigmaShake.Desktop/binaries`. `build/build-installer.sh` builds an NSIS installer.

Sign with your own certificate, or run the files unsigned.

- `build/sign-files.ts` signs with the Azure Artifact Signing service. It reads the account from `ARTIFACT_SIGNING_ACCOUNT`, `ARTIFACT_SIGNING_PROFILE` and `ARTIFACT_SIGNING_ENDPOINT`. Set `SSG_SIGN_SKIP=1` to skip signing.
- `build/build-installer.sh` and the NSIS script require a signature. Do not use them without a signing setup.
- `src/SigmaShake.Desktop/Update/UpdateSigningKey.cs` holds the public key of the SigmaShake update channel. Replace it when you publish your own build.

### Known limits

- The Windows build runs on Windows only. The Windows desktop workload of the .NET SDK is not available on Linux.
