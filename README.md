# SigmaShake

SigmaShake is open source under the Apache License 2.0. It is free. There is no license key, no account, and no subscription.

This repository holds the source for two products:

- **ssg** runs runtime guardrails for AI coding agents. It applies rules, hooks, and a local dashboard to the actions an agent takes on your machine.
- **SigmaShake Desktop** is a native shell for Linux, macOS, and Windows. It runs ssg and shows its dashboard in a desktop window.

## Layout

| Directory | Contents |
|---|---|
| `sigmashake-gov/` | ssg, the guardrail runtime (Go module under `go/`) |
| `sigmashake-desktop-linux/` | SigmaShake Desktop for Linux |
| `sigmashake-desktop-mac/` | SigmaShake Desktop for macOS |
| `sigmashake-desktop-windows/` | SigmaShake Desktop for Windows |
| `shared/` | Code that the products share |
| `docs/` | Index of the documentation (see [docs/README.md](docs/README.md)) |

The paths keep the layout of the source tree. A build uses these paths as they are.

## Install

Download a release from the GitHub Releases page of this repository:

<https://github.com/sigmashakeinc/sigmashake/releases>

If a release lists a checksum for a file, verify the checksum before you run the file.

## Build

- [Build ssg](docs/build-ssg.md)
- [Build SigmaShake Desktop](docs/build-desktop.md)

## Contribute

See [CONTRIBUTING.md](CONTRIBUTING.md). To report a security issue, see [SECURITY.md](SECURITY.md).

## Support

For help, write to support@sigmashake.com. To report a security issue, write to security@sigmashake.com.

## License

Copyright 2024-2026 SigmaShake. SigmaShake is the original author of ssg and SigmaShake Desktop.

Licensed under the Apache License, Version 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE). If you distribute this software or a derivative work, keep the copyright and attribution notices, as section 4 of the license requires.
