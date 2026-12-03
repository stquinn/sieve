// @ts-check
// Where a reader is in a Digital Note, as an ink surface feeds it to its lens's
// selection model: nothing selected, the whole note as the target, labelled
// with the page shown as PageNames places it, and the address of that page, so
// a command reads the page shown rather than the whole note.

/** @typedef {import('../../renderers/page-names.js').PageNames} PageNames */
/** @typedef {import('../../renderers/page-names.js').NamedPage} NamedPage */
/** @typedef {import('../document-editor/selection-model.js').RawSelectionDescriptor} RawSelectionDescriptor */

export class InkPlace {
  /**
   * @param {string} mode the lens mode the surface presents
   * @param {PageNames} names what the pages are called
   * @param {ReadonlyArray<NamedPage>} pages the note's pages
   * @param {number} pageIndex the index of the page shown among them; -1 while none is shown
   * @param {string} [container] the note's uuid; without it no address is given
   * @returns {Readonly<RawSelectionDescriptor>}
   */
  static describe(mode, names, pages, pageIndex, container = '') {
    const at = pageIndex >= 0 ? names.place(pages, pageIndex) : 'No page'
    const label = mode === 'transcript' ? `${at}, transcript` : at
    const address = pageIndex >= 0 && container ? `sieve://${container}/${String(/** @type {{id?: unknown}} */ (pages[pageIndex]).id)}` : null
    return Object.freeze({
      selectionType: 'none',
      address,
      target: Object.freeze({ kind: 'document', ref: 'doc', range: null, label }),
    })
  }
}
