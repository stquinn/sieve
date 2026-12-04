// @ts-check
// A notebook's facts as its container's .meta holds them: each a string, a
// number in decimal and a nested value as its JSON (contract §5). What the
// notebook's lens reads of the note it shows is read here, and nowhere else.

import { PageHeading } from '../../renderers/page-heading.js'

/** @typedef {import('../../renderers/page-heading.js').InkProperties} InkProperties */

/**
 * The note's header as the sheet takes it (InkSheet.setNote), without its pages.
 * @typedef {{created: string, pageAspect: number|undefined, template: any, properties: InkProperties}} NoteHeader
 */

export class NotebookFacts {
  /** @type {Readonly<Record<string, string>>} */ #meta

  /** @param {Readonly<Record<string, string>>|null} meta the notebook's .meta; null reads as none */
  constructor(meta) {
    this.#meta = meta || {}
  }

  /** @returns {NoteHeader} the note's header: created, page aspect, template and properties */
  header() {
    return { created: this.#text('note_created'), pageAspect: this.pageAspect, template: this.template, properties: this.properties }
  }

  /** @returns {number|undefined} its pages' width over height; undefined when it says none */
  get pageAspect() {
    const held = this.#meta.note_page_aspect
    return held === undefined || held === '' ? undefined : Number(held)
  }

  /** @returns {any} the template its pages are drawn with, {id, params}; null for none */
  get template() { return this.#json('note_template', null) }

  /** @returns {InkProperties} the note's properties, each key with its values; empty for none */
  get properties() { return this.#json('note_properties', {}) || {} }

  /** @returns {boolean} whether the note is a diary (PageHeading.isDiary) */
  get isDiary() { return PageHeading.isDiary(this.properties) }

  /** @returns {string} the name of the device the note was written on; '' when unknown */
  get device() { return this.#text('note_device') }

  /** @returns {boolean} whether the note came from a tablet: it names the tablet's note */
  get fromTablet() { return this.#text('note_source_id') !== '' }

  /** @param {string} key @returns {string} the value under key; '' when there is none */
  #text(key) { return String(this.#meta[key] || '') }

  /** @param {string} key @param {any} none what is read when key holds no JSON @returns {any} */
  #json(key, none) {
    const held = this.#meta[key]
    if (!held) return none
    try {
      return JSON.parse(held)
    } catch {
      return none
    }
  }
}
