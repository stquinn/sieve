// @ts-check
// ReferenceRenderer's stylesheet.
//
// THIS BLOCK IS A CHIP, NOT A CARD. Almost nothing is declared here: the chip's
// appearance belongs to ReferenceChip and its shared `--chip-*` tokens, and this
// sheet owns only what a chip cannot know about itself:
//
//   1. THE SHRINK-WRAP. A chip is `inline-flex; flex: 0 0 auto`, so it needs a
//      block-level wrapper only as wide as its content — where smart-card's
//      preview surface earns the full column.
//
//   2. THE LIFTED CLAMP. `--chip-max-width` is `none` at `:root` and the
//      ai-block footer ROW narrows it to 15rem. This row sets NOTHING, so the
//      block's chip carries the full title, bounded only by the text column. The
//      clamp is the row's to set and never the chip's to assume.
//
//   3. A QUOTE FILLS THE LINE. A reference drawn as a quote is a passage, not a
//      label, so it takes the text column's width and the `--quote-*` tokens
//      every quoted passage reads.
//
//   4. A PICTURE IS ITS IMAGE. A reference drawn as a picture is the image
//      alone, at a thumbnail's height and its own aspect ratio.
//
//   5. THE DISCLOSURE. The chevron is a flex child OF the chip, so hover tints
//      the two as one object.
//
// NO TRANSFORMS. The chevron flips by swapping its GLYPH, not by rotating:
// WebKitGTK repaints a whole contentEditable subtree when a transform animates
// inside it, and this block sits in the document flow.

export const referenceStyles = /* css */ `
  /* SHRINK-WRAPPED, so the framework's focus ring hugs the chip. That ring is
     applied to .sieve-block — this same element — and a block-level box is full
     width whatever it contains, so a content-sized chip drew a selection outline
     spanning the whole column. Every other kind is a full-width surface and wants
     that; a reference is a label and does not. */
  .reference-block {
    width: max-content;
    max-width: 100%;
  }

  /* Shrink-wraps the chip (see 1 above). max-width keeps a long filename inside
     the text column, where the chip's own label ellipsises. */
  .reference-block__line {
    display: flex;
    align-items: center;
    width: max-content;
    max-width: 100%;
  }

  /* A resolve/ingest job still in flight — the same quiet dimming smart-card
     uses while its face is unknown. */
  .reference-block--pending .sieve-reference-chip {
    opacity: 0.7;
  }

  /* The chevron is a child OF the chip: no background, no border, no colour of
     its own, so the chip's tint and hover state cover it as one surface. */
  .reference-block__chevron {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    /* Never squeezed by a long label: the label is the part that ellipsises. */
    flex: 0 0 auto;
    margin-left: 1px;
    padding: 0;
    border: 0;
    background: none;
    color: inherit;
    font: inherit;
    line-height: 1;
    opacity: 0.65;
    cursor: pointer;
  }

  .reference-block__chevron:hover {
    opacity: 1;
  }

  /* The summary the chevron reveals: one quiet line (or a few) under the chip. */
  .reference-block__summary {
    display: none;
    margin: 5px 0 0 2px;
    padding: 4px 0 4px 9px;
    border-left: 2px solid color-mix(in srgb, var(--chip-accent) 40%, transparent);
    color: var(--theme-fg2);
    font-family: var(--theme-uiFont);
    font-size: calc(var(--doc-size) * 0.72);
    line-height: 1.45;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }

  .reference-block__summary--shown {
    display: block;
  }

  .reference-block--quote,
  .reference-block--quote .reference-block__line {
    width: auto;
    display: block;
  }

  /* The quoted text: a blockquote's band, its rule doubled, which is what says
     it is a reference and opens. Plain text, its line breaks kept. The selector
     outweighs a host's own rule for a blockquote typed in its editor (the Ask
     panel's has three classes), so a quote looks the same wherever it is drawn. */
  .reference-block.reference-block--quote .reference-block__line blockquote.reference-block__quote {
    margin: 0;
    padding: 4px 10px;
    border-left: 7px double var(--quote-accent);
    cursor: pointer;
    border-radius: 0 6px 6px 0;
    background: color-mix(in srgb, var(--quote-accent) var(--quote-tint-strength), transparent);
    color: var(--theme-text);
    font-style: normal;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }

  .reference-block.reference-block--picture .reference-block__line img.reference-block__picture {
    display: block;
    max-height: 120px;
    max-width: 100%;
    width: auto;
    object-fit: contain;
    border-radius: 6px;
    border: 1px solid var(--theme-border);
    cursor: pointer;
  }
`
