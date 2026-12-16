// @ts-check
// ContainerModelFeed: the host's per-uuid registry of live ContainerModels. A
// model lives from the `open` of whoever shows its container (a mount, or a
// notebook's connection) to its `close`: a model that outlived what shows it
// would answer reads about a container nothing is showing any more.
//
// It is how a change reaches a model: the ordered editor (shell/ordered-editor.js)
// applies what a page call answered to the model of the container it named, and
// the workspace hands
// each event of a block or of marks to the model of the container it names. A
// change for a container with no model here is dropped.

import { ContractViolation } from '../contract/sieve-block.js'
import { ContainerModel } from './container-model.js'

export class ContainerModelFeed {
  /** @type {Map<string, ContainerModel>} */ #open = new Map()

  /**
   * Starts following a container and returns its model. Idempotent per uuid: a
   * second open answers the model already following, because two models for one
   * container is two answers to the same read.
   * @param {string} uuid
   * @param {string} [kind] the container's kind as a DATA word, the noun the server states ('note', 'chat', a block's kind, …)
   * @returns {ContainerModel}
   */
  open(uuid, kind) {
    if (!uuid) throw new ContractViolation('ContainerModelFeed.open: uuid is required')
    const already = this.#open.get(uuid)
    if (already) return already
    const model = new ContainerModel(uuid, kind)
    this.#open.set(uuid, model)
    return model
  }

  /** The model following this container, or null.
   *  @param {string} uuid @returns {ContainerModel|null} */
  get(uuid) {
    return (uuid && this.#open.get(uuid)) || null
  }

  /** Stops following a container and discards its model. Idempotent.
   *  @param {string} uuid */
  close(uuid) {
    if (uuid) this.#open.delete(uuid)
  }
}
