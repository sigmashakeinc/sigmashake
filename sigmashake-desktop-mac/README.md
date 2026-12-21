# SigmaShake Desktop (macOS — native Swift)

Native AppKit rewrite of SigmaShake Desktop for macOS. A menu-bar app that
supervises the `ssg` governance daemon and hosts the dashboard in a `WKWebView`.
Windows ships as C# WinForms, Linux as Wails. Electrobun is retired.

SigmaShake Desktop is open source under Apache-2.0 and free. It needs no license,
subscription or sign-in. Source: https://github.com/sigmashakeinc/sigmashake.
Releases: GitHub Releases (tags `desktop-mac-v<VER>`). Updates: the Sparkle appcast at
https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-mac-appcast.xml. The app shows a
one-time notice about this change (`OssNotice.swift`, id `oss-2026-12`).

The dashboard, setup splash, and first-run wizard are the **same web UI**
reused verbatim in `WKWebView`. Swift owns only the
native shell: process supervision, windows, menu bar, notifications, deep
links, launch-at-login, and (Developer ID builds) Sparkle auto-update.

## Quick start

```sh
# 1. Build the ssg binary and put it on PATH (see docs/build-ssg.md)
cd ../sigmashake-gov/go && go build -o ssg ./cmd/ssg && cd -

# 2. Bundle the setup/wizard web views
bun run scripts/bundle-views.ts

# 3. Dev launch (resolves web views + ssg from the source tree / PATH)
SSD_RESOURCES="$PWD/Resources" SSG_BIN="$(which ssg)" swift run

# 4. Release: build + assemble the signed .app
swift build -c release -j 4
bun run scripts/build-app.ts
```

A release build needs the Apple Team ID of the `ssg` signer. Set `MAC_TEAM_ID`
before `scripts/build-app.ts`. It has no
default. The signing and notarization step is operator-only and absent from the public
source; it also needs `MAC_APP_DIST_NAME`. Without it, `mac-build-steps.sh codesign`
ad-hoc signs the app and prints that the build is unsigned. A debug build
(`scripts/build-app.ts --debug`) runs without a team ID and accepts an `ssg`
binary with any valid signature, ad-hoc included.

Do not run concurrent `swift build` commands on one machine.

## Layout

```
sigmashake-desktop-mac/
├── Package.swift
├── Sources/SigmaShakeDesktop/   # one Swift file per subsystem
├── Resources/views/             # bundled setup + wizard web UI (git-ignored)
├── Support/                     # Info.plist + entitlements
└── scripts/                     # bundle-views.ts, build-app.ts
```

## App icon

`Resources/AppIcon.icns` comes from a 512 px logo PNG.
Make an iconset with `sips -z`, then run `iconutil -c icns`.
The 1024 px slot is an upscale of the 512 px source.
