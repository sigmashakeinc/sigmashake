# frontend/ — setup and wizard views

## What lives here

The files in `setup/` and `wizard/` are **generated**. Do not edit them by hand.
Run `bun run bundle:views` from `sigmashake-desktop-linux/` to make them again.
The Go embed (`main.go`) serves them from the Wails asset server.

| File | Source |
|---|---|
| `setup/index.html`, `wizard/index.html` | `shared/desktop-views/<view>/index.html`, with one CSP meta tag |
| `setup/index.css`, `wizard/index.css` | `shared/desktop-views/<view>/index.css`, unchanged |
| `setup/index.js`, `wizard/index.js` | `shared/desktop-views/<view>/index.ts`, bundled with the navigation code |

These are the same pages that the macOS and Windows shells use. There is no
Linux fork of the pages. The files are committed, because `go build` embeds
them and the release script has no bundle step. `test/views/bundle.test.ts`
fails when a committed file differs from a fresh bundle.

The `dashboard-shell` view is not here. The main window loads the dashboard that
`ssg serve` serves at `http://127.0.0.1:<port>`.

## How a page talks to the host

The bundler replaces the import `"desktopview"` with the module that
`sigmashake-framework` generates (`generated/ts/desktopview.generated.ts`). That
module treats a request key with the value undefined as absent.

- **Page to host.** One Wails binding: `window.go.main.App.Invoke(envelope)`. The
  Go dispatcher (`ssfw_bridge.go`, `ssfw_host.go`) checks the ACL, the
  params and the result. A top-frame user script wraps
  `window.webkit.messageHandlers.external.postMessage` and puts a per-process token
  in front of the envelope of each `main.App.Invoke` call (the `C` message, or the
  `c` message of an obfuscated build). `invoker.Invoke` refuses a call without the
  token (`rpc_origin_rejected`, surface `wails-invoke`). The asset middleware
  installs this script before the first document is served, so the setup and the
  wizard pages are always wrapped. A sub-frame cannot read the token.
- **Host to page.** The host sends a v1 event envelope with
  `runtime.EventsEmit("ssfw", envelope)`. The generated client listens with
  `window.runtime.EventsOn("ssfw", ...)` (`ssfw_events.go`).
- **Navigation.** The contract sends the event `navigate` to the setup and the
  wizard windows (grant `pending-navigation:allow-navigate`).
  `scripts/views/navigate.ts` is in both bundles. It loads the target of that
  event. The dashboard gets no such event. The Go host loads the dashboard page
  itself (`loadPage`).

## Toggle catalog

The wizard imports the toggle catalog from
`sigmashake-gov/src/client/core/agent-catalog/` when it is bundled. The Go mirror
(`internal/agenttoggles/catalog_generated.go`) comes from
`scripts/gen-wizard-catalog.ts`.

## Build discipline

Never run `wails build` during a live stream. Power (updated 2026-10-21): the
operator owns the caps. Run builds through the gates. See `../README.md`.
