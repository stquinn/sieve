# Boox Note Air 2 pencil shading, 2026-12-17 (#385)

The fixture the pencil's width and tone rules are fitted to: handwriting in pen, then three patches of pencil
shading from the lightest touch to full pressure, on the ruled template.

| File | What |
|---|---|
| `boox-page-strokes.json` | 70 strokes, 10,793 points; 23 are pencil, class 2, mean pressure 0.09 to 0.97. Built from the note's stroke log as Sieve holds it (removed strokes dropped), in the export shape. The device id is replaced. |
| `boox-tablet-render.png` | 1404×1615, the page as the tablet showed it at one screen pixel per grid unit: a screenshot taken over ADB, cropped to the page. The look-and-feel reference. |
| `boox-page-strokes.svg` | What the renderer emits for the page; `frontend/test/ink-renderer.test.js` pins it. |

## What the tablet does (measured on the screenshot against the strokes)

Each pixel under a pencil stroke was assigned the highest chunk pressure drawn over it, and the black pixels
counted by pressure:

| pressure | 0.10–0.20 | 0.20–0.30 | 0.30–0.40 | 0.40–0.50 | 0.50–0.60 | 0.60–0.70 | 0.70–0.80 | 0.80–0.90 | 0.90–1.00 |
|---|---|---|---|---|---|---|---|---|---|
| black | 18% | 26% | 36% | 46% | 52% | 63% | 77% | 81% | 98% |

- **Coverage is the pressure.** The share of a stroke the grains cover equals its pressure.
- **Grains are single black pixels** on white, with no grey levels and little clumping (a black pixel's
  right-hand neighbour is black only a few points more often than the coverage alone predicts).
- **Width does not follow pressure.** A light stroke is as wide as a heavy one, so light passes side by side fill an
  area instead of leaving streaks.
- **Passes laid over each other do not add up.** Coverage where passes overlap follows the heaviest pass.

## The rules this gives (`docs/ink-contract.md` §8)

Constant pencil width; one-unit grains from one field shared by every band, a darker band holding every grain of a
lighter; coverage `1 − (1 − p)^(1/1.3)`, grains of `#4d4d4d`. The exponent and the grain colour are the departures
from the tablet: at exponent 1 with black grains the renderer matches the screenshot pixel for pixel in coverage, but
a monitor's black on white is a harder contrast than the tablet's, so the same grains read darker and coarser there.
Both values were chosen by eye beside the tablet.
