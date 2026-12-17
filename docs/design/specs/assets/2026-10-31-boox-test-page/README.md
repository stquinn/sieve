# Boox Note Air 2 test page, 2026-10-31 (spike A of #205, epic #204)

A real page as SieveInk exports it, beside the bitmap the tablet itself drew.

| File | What |
|---|---|
| `boox-page-strokes.json` | 74 strokes, 17,044 points: pen handwriting and pencil writing plus a shaded square. Per point: x, y (page units, width = 1), pressure (0..1 of 4095), tMillis, tiltX, tiltY (degrees), size. |
| `boox-tablet-render.png` | 1404×1693, what the Onyx engines (fountain for pen, charcoal V2 for pencil) drew for that page. The look-and-feel reference. |
| `boox-page-strokes.svg` | What the renderer emits for the page (`docs/ink-contract.md` §8); `frontend/test/ink-renderer.test.js` pins it. |
