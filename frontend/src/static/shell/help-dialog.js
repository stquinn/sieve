// @ts-check
// help-dialog.js — HelpDialog: the Quick Reference and the Open Source Licenses,
// drawn into the one help dialog from what the bound desktop says of the app.

import { ModKey } from '../renderers/mod-key.js'

/** @typedef {import('../generated/bindings/sieve/sieve/domain/models.js').About} About */
/** @typedef {import('../generated/bindings/sieve/sieve/domain/models.js').Credit} Credit */

/**
 * One shortcut: its chords, any of which does it, each a list of keys pressed
 * together; and what it does.
 * @typedef {{chords: ReadonlyArray<ReadonlyArray<string>>, does: string}} Shortcut
 */

/** One line of the Markdown reference: what is typed, and what it makes.
 *  @typedef {{syntax: string, makes: string}} MarkdownLine */

/** What the dialog asks of the desktop. @typedef {{About: () => Promise<About>}} AboutSource */

/**
 * The help dialog of `doc` (`#help-dialog`, painted into `#help-dialog-content`):
 * `showShortcuts` draws the Quick Reference, one section per tier of the keyboard
 * shortcut taxonomy (docs/editor-interaction-contract.md), then Formatting and
 * the Markdown reference; `showLicenses` draws every credit the app bundles,
 * each a `<details>` with its copyright, note and licence text. Each reads the
 * app's version and credits from the desktop (`About`) as it opens, escapes
 * every value it prints, and shows the dialog modal. `Mod` is drawn as the
 * platform's modifier and `Alt` as Option on a Mac. A page without the dialog
 * shows nothing.
 */
export class HelpDialog {
  /** @type {ReadonlyArray<{title: string, shortcuts: ReadonlyArray<Shortcut>}>} */
  static #SHORTCUTS = HelpDialog.#freeze([
    { title: 'Do & Navigate — Mod', shortcuts: [
      [[['Mod', 'N']], 'New tab'],
      [[['Mod', 'W']], 'Close tab'],
      [[['Mod', 'S']], 'Save note'],
      [[['Mod', 'P']], 'Quick switcher'],
      [[['Mod', 'F']], 'Find and replace'],
      [[['F3'], ['Mod', 'G']], 'Find next'],
      [[['Shift', 'F3'], ['Mod', 'Shift', 'G']], 'Find previous'],
      [[['Mod', 'Shift', 'F']], 'Find in notes'],
      [[['Mod', 'Shift', 'O']], 'Open library'],
      [[['Mod', ',']], 'Settings'],
      [[['Mod', '='], ['-'], ['0']], 'Editor font bigger / smaller / reset'],
      [[['Mod', '/']], 'Cheat sheet'],
      [[['Mod', 'Click']], 'Open URL'],
    ] },
    { title: 'Generate — Mod+Shift', shortcuts: [
      [[['Mod', 'Shift', 'E']], 'Smart Filing'],
      [[['Mod', 'Shift', 'Enter']], 'Keep & Smart File'],
      [[['Mod', 'Shift', 'M']], 'Smart Metadata'],
      [[['Mod', 'Shift', 'X']], 'Explain block'],
      [[['Mod', 'Shift', 'A']], 'Ask AI block'],
      [[['Mod', 'Shift', 'W']], 'Insert WebClip'],
      [[['Mod', 'Shift', 'L']], 'Insert URL Card'],
      [[['Mod', 'Shift', 'D']], 'Insert Diagram'],
    ] },
    { title: 'Appearance & View — Mod+Alt', shortcuts: [
      [[['Mod', 'Alt', 'S']], 'Toggle sidebar'],
      [[['Mod', 'Alt', 'I']], 'Meta drawer'],
      [[['Mod', 'Alt', 'P']], 'Presentation Mode (documents with slide markers)'],
      [[['Mod', 'Alt', 'M']], 'Markdown view'],
      [[['Mod', 'Alt', 'J']], 'Toggle AI visibility'],
      [[['Mod', 'Alt', 'B']], 'Show toolbar'],
      [[['Mod', 'Alt', 'E']], 'Expand block'],
    ] },
    { title: 'Formatting', shortcuts: [
      [[['Mod', 'B']], 'Bold'],
      [[['Mod', 'I']], 'Italic'],
      [[['Mod', 'E']], 'Inline code'],
      [[['Mod', 'K']], 'Link'],
      [[['Mod', 'Z']], 'Undo'],
      [[['Mod', 'Shift', 'Z']], 'Redo'],
      [[['Mod', 'Alt', '1-6']], 'Headings'],
      [[['Mod', 'Shift', '8']], 'Bullet list'],
      [[['Mod', 'Shift', '7']], 'Number list'],
      [[['Mod', 'Shift', '9']], 'Task list'],
      [[['Mod', 'Shift', 'B']], 'Block quote'],
      [[['Shift', 'Enter']], 'Hard break'],
    ] },
  ])

  /** @type {ReadonlyArray<MarkdownLine>} */
  static #MARKDOWN = Object.freeze([
    ['# H1', 'Heading 1'], ['**bold**', 'Bold'], ['*italics*', 'Italic'], ['~~strike~~', 'Strikethrough'],
    ['`code`', 'Inline code'], ['[title](url)', 'Hyperlink'], ['> quote', 'Blockquote'], ['- item', 'Bullet'],
    ['1. item', 'Numbered'], ['- [ ] task', 'Task box'], ['---', 'Divider'],
  ].map(([syntax, makes]) => Object.freeze({ syntax, makes })))

  /** @type {Document|null} */ #doc
  /** @type {AboutSource} */ #desktop

  /**
   * @param {Document|null} doc the page the dialog is in; none shows nothing
   * @param {AboutSource} desktop the bound desktop, which says what the app is
   */
  constructor(doc, desktop) {
    this.#doc = doc
    this.#desktop = desktop
  }

  /** Draws the Quick Reference and shows it. @returns {Promise<void>} settles once shown; never rejects */
  showShortcuts() { return this.#show((about) => HelpDialog.#shortcuts(about)) }

  /** Draws the licences of every bundled component and shows them. @returns {Promise<void>} settles once shown; never rejects */
  showLicenses() { return this.#show((about) => HelpDialog.#licenses(about)) }

  /** @param {(about: About) => string} draw @returns {Promise<void>} */
  #show(draw) {
    return Promise.resolve()
      .then(() => this.#desktop.About())
      .then((about) => {
        const dialog = /** @type {HTMLDialogElement|null} */ (this.#doc?.getElementById('help-dialog'))
        const content = this.#doc?.getElementById('help-dialog-content')
        if (!dialog || !content) return
        content.innerHTML = draw(about)
        content.querySelector('.help-modal__close')?.addEventListener('click', () => dialog.close())
        if (!dialog.open) dialog.showModal()
      })
      .catch((err) => console.warn('[help] the dialog was not shown', err))
  }

  /** @param {About} about @returns {string} */
  static #shortcuts(about) {
    const sections = HelpDialog.#SHORTCUTS.map((section) => HelpDialog.#section(section.title,
      section.shortcuts.map((s) => HelpDialog.#row('help-modal__keys', HelpDialog.#chords(s.chords), s.does))))
    const markdown = HelpDialog.#section('Markdown Reference', HelpDialog.#MARKDOWN.map((line) =>
      HelpDialog.#row('help-modal__syntax', '<code>' + HelpDialog.#escape(line.syntax) + '</code>', line.makes)))
    return '<div class="help-modal">' + HelpDialog.#header('Sieve — Quick Reference') +
      '<div class="help-modal__body">' + sections.join('') + markdown + '</div>' +
      '<div class="help-modal__footer"><div class="help-modal__about">' +
      '<span>' + HelpDialog.#about(about) + '</span>' +
      '<span>Open source licenses: Help &rarr; Open Source Licenses</span>' +
      '</div></div></div>'
  }

  /** @param {About} about @returns {string} */
  static #licenses(about) {
    const credits = about.credits || []
    return '<div class="help-modal licenses-modal">' + HelpDialog.#header('Open Source Licenses') +
      '<div class="licenses-modal__body">' +
      '<div class="licenses-modal__about">' + HelpDialog.#about(about) + '</div>' +
      '<p class="licenses-modal__intro">Sieve bundles the following open-source components (' + credits.length +
      '). Expand an entry for its copyright notice and license text.</p>' +
      '<div class="licenses-modal__list">' + credits.map((c) => HelpDialog.#credit(c)).join('') + '</div>' +
      '</div></div>'
  }

  /** @param {Credit} c @returns {string} */
  static #credit(c) {
    const esc = HelpDialog.#escape
    return '<details class="licenses-modal__credit"><summary class="licenses-modal__credit-summary">' +
      '<span class="licenses-modal__credit-name">' + esc(c.name) + '</span>' +
      (c.version ? '<span class="licenses-modal__credit-version">' + esc(c.version) + '</span>' : '') +
      '<span class="licenses-modal__credit-license">' + esc(c.license) + '</span></summary>' +
      (c.copyright ? '<div class="licenses-modal__credit-copyright">' + esc(c.copyright) + '</div>' : '') +
      (c.note ? '<div class="licenses-modal__credit-note">' + esc(c.note) + '</div>' : '') +
      (c.text ? '<pre class="licenses-modal__credit-text">' + esc(c.text) + '</pre>' : '') +
      '</details>'
  }

  /** @param {string} title @returns {string} */
  static #header(title) {
    return '<div class="help-modal__header"><span class="help-modal__title">' + HelpDialog.#escape(title) + '</span>' +
      '<button class="help-modal__close" title="Close (Esc)">✕</button></div>'
  }

  /** @param {About} about @returns {string} */
  static #about(about) {
    return 'Sieve ' + HelpDialog.#escape(about.version) +
      ' &middot; Apache-2.0 &middot; &copy; 2026 Stephen Quinn &middot; <span class="help-modal__repo">github.com/stquinn/sieve</span>'
  }

  /** @param {string} title @param {string[]} rows @returns {string} */
  static #section(title, rows) {
    return '<section class="help-modal__section"><h3 class="help-modal__section-title">' + HelpDialog.#escape(title) + '</h3>' +
      '<table class="help-modal__table"><tbody>' + rows.join('') + '</tbody></table></section>'
  }

  /** @param {string} cell the first cell's class @param {string} html the first cell, drawn @param {string} desc @returns {string} */
  static #row(cell, html, desc) {
    return '<tr><td class="' + cell + '">' + html + '</td><td class="help-modal__desc">' + HelpDialog.#escape(desc) + '</td></tr>'
  }

  /** @param {ReadonlyArray<ReadonlyArray<string>>} chords @returns {string} */
  static #chords(chords) {
    return chords.map((keys) => keys.map((key) => '<kbd class="help-modal__kbd">' + HelpDialog.#escape(HelpDialog.#key(key)) + '</kbd>')
      .join('<span class="help-modal__plus">+</span>')).join('<span class="help-modal__plus">/</span>')
  }

  /** @param {string} key @returns {string} the key as this platform names it */
  static #key(key) {
    if (key === 'Mod') return ModKey.word
    if (key === 'Alt') return ModKey.altWord
    return key
  }

  /**
   * @param {ReadonlyArray<{title: string, shortcuts: ReadonlyArray<[string[][], string]>}>} sections
   * @returns {ReadonlyArray<{title: string, shortcuts: ReadonlyArray<Shortcut>}>}
   */
  static #freeze(sections) {
    return Object.freeze(sections.map((section) => Object.freeze({
      title: section.title,
      shortcuts: Object.freeze(section.shortcuts.map(([chords, does]) =>
        Object.freeze({ chords: Object.freeze(chords.map((keys) => Object.freeze(keys))), does }))),
    })))
  }

  /** @param {string} s @returns {string} */
  static #escape(s) {
    return String(s ?? '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')
  }
}
