// @ts-check
// THE modal for writing a held file's one-line summary. One <dialog>, one class,
// every caller. Nothing in it speaks ProseMirror, block attrs or the wire: it
// collects one string and hands it back.
//
// The dialog owns the rule a summary must keep (`accepts`): one line of at most
// LIMITS.summaryChars characters, which is Go's referenceSummaryChars. An empty
// summary is accepted and means "none": the caller clears the summary with it.

/**
 * @typedef {object} SummaryEditSpec
 * @property {string} [summary]
 *   — the summary to prefill
 * @property {(summary: string) => void} onSave
 *   — called with the trimmed summary, which `accepts` has passed; '' clears it.
 */

export class SummaryEditDialog {
  /** The limits a summary keeps; summaryChars is Go's referenceSummaryChars. */
  static LIMITS = Object.freeze({ summaryChars: 200 })

  /** @type {SummaryEditDialog|null} */
  static #singleton = null

  /** The process-wide dialog (lazily constructed). @returns {SummaryEditDialog} */
  static shared() { return (SummaryEditDialog.#singleton ??= new SummaryEditDialog()) }

  /** @type {HTMLDialogElement|null} */ #dialog = null
  /** @type {HTMLTextAreaElement|null} */ #input = null
  /** @type {HTMLElement|null} */ #count = null
  /** @type {HTMLButtonElement|null} */ #saveBtn = null
  /** @type {((summary: string) => void)|null} */ #onSave = null

  /**
   * Reports whether text, trimmed, is a summary a held file may carry: no line
   * break and at most LIMITS.summaryChars characters (code points, as Go counts
   * runes). Empty is accepted.
   * @param {string} text
   * @returns {boolean}
   */
  accepts(text) {
    const s = String(text ?? '').trim()
    return !/[\r\n]/.test(s) && [...s].length <= SummaryEditDialog.LIMITS.summaryChars
  }

  /**
   * Prefills and shows the dialog. A second open replaces the first's binding.
   * @param {SummaryEditSpec} spec
   */
  open(spec) {
    if (!spec || typeof spec.onSave !== 'function') return
    const dlg = this.#ensure()
    if (!dlg || !this.#input) return
    this.#onSave = spec.onSave
    this.#input.value = spec.summary || ''
    this.#refresh()
    if (!dlg.open) dlg.showModal()
    const input = this.#input
    requestAnimationFrame(() => input.select())
  }

  /** Closes the dialog and drops the caller's save binding. */
  close() {
    this.#onSave = null
    if (this.#dialog && this.#dialog.open) this.#dialog.close()
  }

  /**
   * Lazily builds the <dialog> on first open — no DOM in the constructor.
   * @returns {HTMLDialogElement|null}
   */
  #ensure() {
    if (this.#dialog) return this.#dialog
    if (typeof document === 'undefined') return null

    const dlg = /** @type {HTMLDialogElement} */ (document.createElement('dialog'))
    dlg.className = 'ask-popup summary-edit-popup'

    const header = document.createElement('div')
    header.className = 'ask-popup__header'
    const heading = document.createElement('span')
    heading.className = 'ask-popup__label'
    heading.textContent = 'Set Summary'
    const closeBtn = document.createElement('button')
    closeBtn.className = 'ask-popup__close'
    closeBtn.textContent = '✕'
    closeBtn.title = 'Close (Esc)'
    closeBtn.addEventListener('click', () => this.close())
    header.append(heading, closeBtn)

    // A textarea, not an input: an input strips the line breaks of a paste, and
    // the dialog must see them to refuse them.
    const input = document.createElement('textarea')
    input.rows = 2
    input.className = 'block-edit-popup__input summary-edit-popup__input'
    input.placeholder = 'One line saying what this file is'
    input.addEventListener('input', () => this.#refresh())

    const footer = document.createElement('div')
    footer.className = 'ask-popup__footer'
    const count = document.createElement('span')
    count.className = 'summary-edit-popup__count'
    const saveBtn = document.createElement('button')
    saveBtn.className = 'ask-popup__send'
    saveBtn.textContent = 'Save'
    saveBtn.addEventListener('click', () => this.#save())
    footer.append(count, saveBtn)

    dlg.addEventListener('keydown', (e) => {
      if (e.key === 'Escape') { e.preventDefault(); this.close() }
      if (e.key === 'Enter') { e.preventDefault(); this.#save() }
    })

    dlg.append(header, input, footer)
    document.body.appendChild(dlg)

    this.#dialog = dlg
    this.#input = input
    this.#count = count
    this.#saveBtn = saveBtn
    return dlg
  }

  /** Shows the count and disables Save while the text is not a summary. */
  #refresh() {
    if (!this.#input || !this.#count || !this.#saveBtn) return
    const text = this.#input.value
    const ok = this.accepts(text)
    const max = SummaryEditDialog.LIMITS.summaryChars
    this.#saveBtn.disabled = !ok
    this.#count.classList.toggle('summary-edit-popup__count--over', !ok)
    this.#count.textContent = ok
      ? ''
      : /[\r\n]/.test(text.trim()) ? 'One line only' : `${[...text.trim()].length} / ${max}`
  }

  #save() {
    if (!this.#input) return
    const text = this.#input.value
    if (!this.accepts(text)) return                     // not a summary: stay open
    const onSave = this.#onSave
    this.close()
    if (onSave) onSave(text.trim())
  }
}
