// @ts-check
// Spelling marks as inline decorations: one squiggle per mark the server pushed
// that still resolves in what the surface draws. The mark machinery — the
// per-block table, the quote resolution, the rebuild — is
// `TextMarkDecorations`; what is here is the squiggle.

import { TextMarkDecorations } from './text-mark-decorations.js'
import { Feature } from '../../../generated/bindings/sieve/sieve/domain/models.js'

/** The class the squiggle carries. */
export const SPELL_MARK_CLASS = 'sieve-spell-mark'

export class SpellDecorations extends TextMarkDecorations {
  /** @param {any} T the TipTap/ProseMirror vendor bag */
  constructor(T) {
    super(T, 'sieveSpellDecoration', Feature.FeatureSpellCheck)
  }

  /**
   * @override — every resolved mark gets the same squiggle.
   * @param {ReadonlyArray<import('./text-mark-decorations.js').MarkHit>} hits
   * @param {any} Decoration
   * @returns {any[]}
   */
  paintHits(hits, Decoration) {
    return hits.flatMap((hit) => hit.ranges.map((range) => Decoration.inline(range.from, range.to, { class: SPELL_MARK_CLASS })))
  }
}
