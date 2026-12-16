// @ts-check
// OrderedEditor: the bound editor as the page calls it. Go declares which of
// its verbs are ORDERED (EditorService.Ordered, read off the Go interface
// OrderedVerbs): a call of one is queued on the CallChain of the container its
// first argument names, so Go serves one container's calls one at a time in the
// order the page made them. Every other verb goes at once, so a Stop is never
// held behind a save. `editor` is that bound editor, whole: a caller speaks the
// Go method's own name, and no verb is named here.
//
// Go is asked which verbs are ordered once, when this is built; a call made
// before the answer waits for it, and then goes as the answer says, in the
// order the calls were made.

import { CallChain } from './call-chain.js'

/** @typedef {typeof import('../generated/bindings/sieve/sieve/bound/editor.js')} EditorBindings */

export class OrderedEditor {
  /** @type {EditorBindings} */ #bound
  /** @type {CallChain} */ #chain = new CallChain()
  /** @type {ReadonlySet<string>|null} the ordered verbs, once Go has answered */ #ordered = null
  /** @type {Promise<void>} settles once #ordered is known */ #known
  /** @type {Map<string, Function>} verb name → the function `editor` answers for it */ #verbs = new Map()
  /** @type {EditorBindings} */ #editor

  /** @param {EditorBindings} bound the generated binding of the bound Editor */
  constructor(bound) {
    this.#bound = bound
    this.#known = Promise.resolve()
      .then(() => bound.Ordered())
      .then((names) => { this.#ordered = new Set(names || []) }, (err) => {
        console.warn('[ordered-editor] Go did not say which verbs are ordered; every call goes at once', err)
        this.#ordered = new Set()
      })
    this.#editor = /** @type {EditorBindings} */ (new Proxy(bound, {
      get: (target, name) => {
        const member = Reflect.get(target, name)
        return typeof member === 'function' && typeof name === 'string' ? this.#verb(name) : member
      },
    }))
  }

  /** @returns {EditorBindings} the bound editor, its ordered verbs queued per container */
  get editor() { return this.#editor }

  /**
   * Queues one `call` on the chain of every container in `uuids`, as an ordered
   * verb's call is queued on its one: it runs once every call made before it on
   * any of them has settled, and every call made after it on any of them waits
   * for it. `call` is handed the bound editor itself, so the verbs it makes are
   * not queued again: it is how several verbs reach Go as one turn, and how a
   * call about several containers waits for each.
   * @template T
   * @param {ReadonlyArray<string>} uuids
   * @param {(editor: EditorBindings) => PromiseLike<T>} call
   * @returns {Promise<T>}
   */
  across(uuids, call) {
    if (!this.#ordered) return this.#known.then(() => this.across(uuids, call))
    return this.#chain.enqueueAcross(uuids, () => call(this.#bound))
  }

  /** The function `editor` answers for verb `name`, made once.
   *  @param {string} name @returns {Function} */
  #verb(name) {
    let verb = this.#verbs.get(name)
    if (!verb) {
      verb = (/** @type {any[]} */ ...args) => this.#call(name, args)
      this.#verbs.set(name, verb)
    }
    return verb
  }

  /** @param {string} name @param {any[]} args @returns {Promise<any>} */
  #call(name, args) {
    if (!this.#ordered) return this.#known.then(() => this.#call(name, args))
    const call = () => /** @type {Record<string, Function>} */ (/** @type {unknown} */ (this.#bound))[name](...args)
    return this.#ordered.has(name) ? this.#chain.enqueue(args[0], call) : call()
  }
}
