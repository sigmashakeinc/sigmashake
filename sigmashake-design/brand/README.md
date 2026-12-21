# Brand assets

## sigma-mark.svg

Vector Sigma mark. Colors come from `@sigmashake/design-tokens`. Do not edit it for raster work.

## sigma-logo-{32,64,128}.png

Raster copies of the red Sigma logo in a ring. Use them where an SVG does not work (chat apps, favicons, store listings).

- Source drop: `sigma-logo-source.png` (1254x1254 RGBA, about 1 MB). It is kept in the slackcord run scratch folder, not in this repository.
- Crop: square, centered on the ring, 34 px of transparent padding at 1200 px scale. Stray glow outside the ring is removed.
- Output: 8-bit palette PNG with alpha, no metadata, optimized with ImageMagick and optipng.

| File | Pixels | Bytes | Size cap |
| --- | --- | --- | --- |
| `sigma-logo-32.png` | 32x32 | 1358 | 4 KB |
| `sigma-logo-64.png` | 64x64 | 2759 | 8 KB |
| `sigma-logo-128.png` | 128x128 | 7033 | 24 KB |

`test/brand-logo.test.ts` checks that each file is a PNG, has the right size in pixels (IHDR), and stays under its cap.
