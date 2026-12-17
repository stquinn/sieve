# Boox Note Air 2 live page, 2026-11-02 (spike C of #205, epic #204)

The first page drawn **while streaming live** over BLE L2CAP to a browser. Exported with SieveInk's Export button right after.

| File | What |
|---|---|
| `boox-page-strokes.json` | 89 strokes, 22,850 points: pen handwriting and sketch, pencil shading at a wide tilt range (tiltX 0–63°, mean 37°). All width class 2. |
| `boox-tablet-render.png` | 1404×1693, what the Onyx engines drew. The look-and-feel reference. |
| `boox-page-strokes.svg` | What the renderer emits for the page (`docs/ink-contract.md` §8); `frontend/test/ink-renderer.test.js` pins it. |
| `harvest-live-session.mjs` | How the same page was ALSO reconstructed from the live stream: it reads the Go live server's replay over its WebSocket and writes this JSON format. Against the export, the live-harvested page matched 76/76 strokes in tool and point count with a maximum coordinate difference of 1.5e-5 of the page width (the 16-bit wire quantisation): **the live stream is the export.** |
