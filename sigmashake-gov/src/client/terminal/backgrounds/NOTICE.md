# React Bits backdrops in the governed terminal

The SSG governed terminal (sigmashake-gov, `src/client/terminal/`) shows 59
animated backdrops. Each backdrop is an upstream component of React Bits by
David Haz. The sources are in `sigmashake-design/vendor/react-bits/backgrounds`
and match upstream commit `7b69ba117ca7876dc9ca5ff3c09cf514de4b2d62`.
The terminal build loads them through the `@reactbits` alias (see
`vite.config.ts` and `vite.plugin-terminal.config.ts`). Small fixes apply at
build time (see `vite.reactbits-patches.ts` and "Build-time patches" below).
They do not change the vendored files.

- Source: https://github.com/DavidHDev/react-bits
- Copyright (c) David Haz and react-bits contributors.
- License: MIT, with the Commons Clause condition. The upstream text is at
  https://github.com/DavidHDev/react-bits/blob/main/LICENSE.md
- The Commons Clause forbids selling the software itself. The terminal uses
  the components as backdrop UI inside a larger product. The terminal does not
  resell them as a component library.

The standard MIT permission notice follows. The upstream LICENSE.md is the
authoritative text.

> Permission is hereby granted, free of charge, to any person obtaining a copy
> of this software and associated documentation files (the "Software"), to
> deal in the Software without restriction, including without limitation the
> rights to use, copy, modify, merge, publish, distribute, sublicense, and/or
> sell copies of the Software, and to permit persons to whom the Software is
> furnished to do so, subject to the following conditions: The above
> copyright notice and this permission notice shall be included in all copies
> or substantial portions of the Software.
>
> THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
> IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
> FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT.

Read the upstream `LICENSE.md` for the full text, including the Commons
Clause. Whether this use fits the Commons Clause is a legal decision. This
file does not make that decision.

## Assets

- `night-landscape.webp` (GridDistortion demo image) is copied from the
  upstream `public/assets/demo` directory.

## Libraries that the backdrops use

The first table lists the eight direct libraries of the backdrops.

| Package | Version | License |
| --- | --- | --- |
| three | 0.184.0 | MIT |
| @react-three/fiber | 9.7.0 | MIT |
| @react-three/drei | 10.7.8 | MIT |
| @react-three/postprocessing | 3.1.3 | MIT |
| postprocessing | 6.39.5 | Zlib |
| ogl | 1.0.11 | Unlicense |
| vgpu | 0.3.1 | MIT |
| gsap | 3.15.0 | GSAP Standard "no charge" license, https://gsap.com/standard-license |

GSAP is not MIT. Its license has its own terms. Check them before a change
that affects how the product is sold or how GSAP is used.

## Other packages in the terminal plugin bundle

These packages also ship in `app.js`. They come from the direct libraries
above, from React, or from the terminal itself. A build of the plugin bundle
with a module-id listing found them (rendered modules only). The version and
license come from each `package.json`.

| Package | Version | License |
| --- | --- | --- |
| @vgpu/core | 0.3.1 | MIT |
| @vgpu/wgsl | 0.3.1 | MIT |
| camera-controls | 3.1.2 | MIT |
| n8ao | 2.0.1 | ISC |
| maath | 0.10.8 | MIT |
| its-fine | 2.1.1 | MIT |
| react-use-measure | 2.1.7 | MIT |
| suspend-react | 0.1.3 | MIT |
| zustand | 5.0.15 | MIT |
| use-sync-external-store | 1.7.0 | MIT |
| scheduler | 0.27.0 | MIT |
| react | 19.2.4 | MIT |
| react-dom | 19.2.4 | MIT |
| @babel/runtime | 7.29.10 | MIT |
| @xterm/xterm | 5.5.0 | MIT |
| @xterm/addon-fit | 0.10.0 | MIT |
| @xterm/addon-search | 0.15.0 | MIT |
| @xterm/addon-unicode11 | 0.8.0 | MIT |
| @xterm/addon-web-links | 0.11.0 | MIT |
| @xterm/addon-webgl | 0.18.0 | MIT |

The GridScan backdrop imports `face-api.js`. That package is not a dependency
and does not ship. The terminal build replaces it with
`backgrounds/face-api-stub.ts`. The terminal never loads face models and makes
no network request for them.

## Build-time patches

`vite.reactbits-patches.ts` changes the vendored sources as the build reads
them. The vendored files stay equal to upstream. Each patch text must occur
exactly once in its file. If it does not, the build fails. A test reads each
vendored file and checks every patch text.

| File | Change |
| --- | --- |
| `Ballpit/Ballpit.jsx` | The scattering shader reads `vColor.rgb`. three r184 declares `vColor` as a vec4. |
| `LetterGlitch/LetterGlitch.jsx` | `drawLetters()` returns early when the canvas ref is null (a resize after unmount). |
| `Dither/Dither.jsx` | The time and the resolution go to the uniforms of the live material, not to the ref object. |
| `LightPillar/LightPillar.jsx` | The WebGL support probe frees its context at once. |
| `DotGrid/DotGrid.jsx` | Idle drift: a slow wave moves the draw position of each dot with no pointer. The stored dot position does not change, so the pointer effects stay as they were. |
| `GridScan/GridScan.jsx` | The default `modelsPath` is empty. The CDN URL is not in the bundle. |
| `Waves/Waves.css` | A build step removes one declaration that no browser accepts, `calc(var(-0.5rem) - 50%)`. |

GridMotion and GridDistortion need no patch for idle motion. GridMotion moves
its rows with its `speed` prop. GridDistortion moves a phantom brush with its
`idle` prop. The demo props set both props above zero.

## Where the credit shows

The minifier removes source comments. The credit line `REACT_BITS_CREDIT` in
`backgrounds/catalog.ts` is a string, so it stays in the bundle. The terminal
settings panel shows it under the background picker when a React Bits
backdrop is selected.
