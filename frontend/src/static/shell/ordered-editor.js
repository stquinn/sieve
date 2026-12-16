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
// order the calls were made. There is no going on without the answer: were the
// question to fail, every call fails with it.
//
// A CALL'S ANSWER KEEPS THE MODEL. Once a call has answered, the model of the
// container its first argument names (the feed's) takes what the answer's Go
// type says it did: an answer carrying `changes` (editor.Changed, and the
// answers that embed it) has them applied, in order; an answer carrying
// `blocks` (editor.Content) reloads the model whole; any other answer, and a
// container with no model, applies nothing. It is applied before the caller's
// continuation runs, and, for an ordered verb, before the next call on that
// container is sent. The caller receives the answer untouched; a failed call
// applies nothing and rejects.

import { CallChain } from './call-chain.js'

/** @typedef {typeof import('../generated/bindings/sieve/sieve/bound/editor.js')} EditorBindings */

/**
 * Where a call's answer is applied: the model of each open container.
 * @typedef {object} ContainerModels
 * @property {(uuid: string) => import('../container/container-model.js').ContainerModel|null} get
 *   the model of container `uuid`, or null when none is open
 */

export class OrderedEditor {
  /** @type {EditorBindings} */ #bound
  /** @type {ContainerModels} */ #models
  /** @type {CallChain} */ #chain = new CallChain()
  /** @type {ReadonlySet<string>|null} the ordered verbs, once Go has answered */ #ordered = null
  /** @type {Promise<void>} settles once #ordered is known */ #known
  /** @type {number} calls made before #ordered was known and not yet sent on */ #waiting = 0
  /** @type {Map<string, Function>} verb name → the function `editor` answers for it */ #verbs = new Map()
  /** @type {Map<string, Function>} verb name → the function the editor `across` hands answers for it */ #unqueued = new Map()
  /** @type {EditorBindings} */ #editor
  /** @type {EditorBindings} */ #turn

  /**
   * @param {EditorBindings} bound the generated binding of the bound Editor
   * @param {ContainerModels} models the models a call's answer is applied to
   */
  constructor(bound, models) {
    this.#bound = bound
    this.#models = models
    this.#known = Promise.resolve()
      .then(() => bound.Ordered())
      .then((names) => { this.#ordered = new Set(names) })
    this.#editor = this.#over((name) => this.#verb(this.#verbs, name, (args) => this.#call(name, args)))
    this.#turn = this.#over((name) => this.#verb(this.#unqueued, name, (args) => this.#applied(name, args)))
  }

  /** @returns {EditorBindings} the bound editor, its ordered verbs queued per container */
  get editor() { return this.#editor }

  /**
   * Queues one `call` on the chain of every container in `uuids`, as an ordered
   * verb's call is queued on its one: it runs once every call made before it on
   * any of them has settled, and every call made after it on any of them waits
   * for it. `call` is handed the bound editor with no verb queued, so the verbs
   * it makes are not queued again, each answer applied as `editor`'s are: it is
   * how several verbs reach Go as one turn, and how a call about several
   * containers waits for each.
   * @template T
   * @param {ReadonlyArray<string>} uuids
   * @param {(editor: EditorBindings) => PromiseLike<T>} call
   * @returns {Promise<T>}
   */
  across(uuids, call) {
    return this.#whenKnown(() => this.#chain.enqueueAcross(uuids, () => call(this.#turn)))
  }

  /**
   * Runs `go` once Go has said which verbs are ordered, after every call that
   * was made before it: a call made while earlier ones still wait, waits behind
   * them.
   * @template T
   * @param {() => Promise<T>} go @returns {Promise<T>}
   */
  #whenKnown(go) {
    if (this.#ordered && this.#waiting === 0) return go()
    this.#waiting++
    return this.#known.then(() => { this.#waiting--; return go() })
  }

  /** The bound editor with each verb `name` answered by `verb(name)`.
   *  @param {(name: string) => Function} verb @returns {EditorBindings} */
  #over(verb) {
    return /** @type {EditorBindings} */ (new Proxy(this.#bound, {
      get: (target, name) => {
        const member = Reflect.get(target, name)
        return typeof member === 'function' && typeof name === 'string' ? verb(name) : member
      },
    }))
  }

  /** The function `made` holds for verb `name`, made once.
   *  @param {Map<string, Function>} made @param {string} name
   *  @param {(args: any[]) => Promise<any>} call @returns {Function} */
  #verb(made, name, call) {
    let verb = made.get(name)
    if (!verb) {
      verb = (/** @type {any[]} */ ...args) => call(args)
      made.set(name, verb)
    }
    return verb
  }

  /** @param {string} name @param {any[]} args @returns {Promise<any>} */
  #call(name, args) {
    const call = () => this.#applied(name, args)
    return this.#whenKnown(() => (/** @type {ReadonlySet<string>} */ (this.#ordered)).has(name) ? this.#chain.enqueue(args[0], call) : call())
  }

  /** Makes the call of verb `name` now, and answers its answer once it is
   *  applied to the model of the container `args[0]` names.
   *  @param {string} name @param {any[]} args @returns {Promise<any>} */
  #applied(name, args) {
    const verb = /** @type {Record<string, Function>} */ (/** @type {unknown} */ (this.#bound))[name]
    return Promise.resolve(verb(...args)).then((answer) => {
      this.#apply(args[0], answer)
      return answer
    })
  }

  /** @param {unknown} uuid @param {any} answer */
  #apply(uuid, answer) {
    if (typeof uuid !== 'string' || !answer || typeof answer !== 'object') return
    const model = this.#models.get(uuid)
    if (!model) return
    if ('changes' in answer) {
      for (const change of answer.changes || []) model.applyChange(change)
    } else if ('blocks' in answer) {
      model.applyContent(answer)
    }
  }
}
