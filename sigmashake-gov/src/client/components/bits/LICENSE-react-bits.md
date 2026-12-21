# react-bits — attribution & license

Every component in this directory (`src/client/components/bits/`) is either
vendored verbatim or ported from [react-bits](https://reactbits.dev)
(https://github.com/DavidHDev/react-bits) by **David Haz**.

Vendored files keep a license header (`/** */` block) with their source registry URL,
fetch date and license line — see `manifest.json` for a machine-readable sha256
of exactly what was fetched.
Ported files (the `motion`-dependent text/number family: `DecryptedText`,
`ShinyText`, `GradientText`, `CountUp`, `BlurText`, `AnimatedList`) are
re-implementations against the upstream API shape, using this app's own
`src/client/lib/anima` tween library or plain CSS instead of the `motion`
package, per this project's zero-new-runtime-dependency constraint.

## License

react-bits is dual-licensed:

- **MIT** for the component source code itself.
- **Commons Clause** restriction layered on top: you may not *sell* the
  software — i.e. you may not offer it as a paid product whose value is
  substantially the software itself (a competing component library or
  template marketplace). Using it as UI inside a larger product (as this
  repo does — sigmashake-gov is a governance daemon + dashboard, not a
  component-library resale) is permitted.

Full upstream license text: https://github.com/DavidHDev/react-bits/blob/main/LICENSE.md

Copyright (c) David Haz and react-bits contributors.
