// @ts-check
// The one-line summary dialog: it owns the rule a held file's summary keeps
// (Go's referenceSummaryChars, one line), and refuses to save anything else.
import { describe, it, expect, afterEach, vi } from 'vitest'
import { SummaryEditDialog } from '../src/static/lens/document-editor/summary-edit-dialog.js'

describe('SummaryEditDialog — accepts', () => {
  const dialog = new SummaryEditDialog()
  const max = SummaryEditDialog.LIMITS.summaryChars

  it('keeps Go\'s limit, frozen', () => {
    expect(max).toBe(200)
    expect(Object.isFrozen(SummaryEditDialog.LIMITS)).toBe(true)
  })

  it.each([
    ['an empty value, which clears the summary', '', true],
    ['one line at the limit', 'x'.repeat(200), true],
    ['one line at the limit in characters, not bytes', 'é'.repeat(200), true],
    ['surrounding whitespace, which is trimmed', '  Q3 board pack \n', true],
    ['one character over the limit', 'x'.repeat(201), false],
    ['a second line', 'Q3 board pack\nfinal', false],
  ])('%s → %s', (_name, text, want) => {
    expect(dialog.accepts(text)).toBe(want)
  })
})

describe('SummaryEditDialog — the dialog', () => {
  afterEach(() => { SummaryEditDialog.shared().close() })

  const input = () => /** @type {HTMLTextAreaElement} */ (document.querySelector('.summary-edit-popup textarea'))
  const save = () => /** @type {HTMLButtonElement} */ (document.querySelector('.summary-edit-popup .ask-popup__send'))

  it('prefills, disables Save while the text is refused, and saves the trimmed line', () => {
    const onSave = vi.fn()
    SummaryEditDialog.shared().open({ summary: 'old', onSave })
    expect(input().value).toBe('old')

    input().value = 'x'.repeat(201)
    input().dispatchEvent(new Event('input'))
    expect(save().disabled).toBe(true)
    expect(document.querySelector('.summary-edit-popup__count')?.textContent).toBe('201 / 200')
    save().click()
    expect(onSave).not.toHaveBeenCalled()

    input().value = ' Q3 board pack, final '
    input().dispatchEvent(new Event('input'))
    expect(save().disabled).toBe(false)
    save().click()
    expect(onSave.mock.calls).toEqual([['Q3 board pack, final']])
  })
})
