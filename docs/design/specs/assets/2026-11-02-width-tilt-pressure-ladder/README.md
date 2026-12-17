# Boox Note Air 2 width / tilt / pressure ladder, 2026-11-02 (#204 phase 1 fixture)

The calibration page for stroke width: the same marks at every width class and tool, five pencil strokes from upright to flat, five from light to hard. Measured on the tablet's own PNG (dark-pixel run perpendicular to each stroke, median over ~25 samples), not judged by eye.

| File | What |
|---|---|
| `boox-page-strokes.json` | 46 strokes, 7,063 points: "PEN" + a line at classes 1/2/3; "PENCIL" + a line at classes 1/2/3; the tilt ladder (pencil class 2, tiltX 20–32°, tiltY 3–49°); the pressure ladder (pencil class 2, mean pressure 0.23 / 0.50 / 0.83 / 0.97 / 0.97). |
| `boox-tablet-render.png` | 1404×1693, what the Onyx engines drew. |
| `boox-page-strokes.svg` | What the renderer emits for the page (`docs/ink-contract.md` §8); `frontend/test/ink-renderer.test.js` pins it. |

## What the tablet does (measured, page width 1404 px, nominal class widths 1.7 / 3.4 / 6.3 px)

| | class 1 | class 2 | class 3 | rule |
|---|---|---|---|---|
| pen width at p≈0.95 | 5.5 px | 6.5 px | 9.0 px | **≈ 4.2 + 0.76 × nominal** — affine, not proportional |
| pencil width at p≈0.98 | 6.0 px | 8.0 px | 11.0 px | **≈ 4.2 + 1.09 × nominal** |

**Tilt has no effect on width:** the tilt ladder renders 7–8 px throughout.

How a pencil's pressure shows — its tone, at an unchanged width — is measured on `../2026-12-17-pencil-shading/`.
