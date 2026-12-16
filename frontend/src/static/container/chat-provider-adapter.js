// @ts-check
// The host's ChatContainerProvider over (model, DocumentService, ChatServices): a
// chat's exchanges read as the model holds them, and the chat named now or by
// hand by the bound workspace. Semantics are contract/chat-container-provider.js's.
// Like every adapter it writes nothing to the model: a question is asked on the
// host's editor (AppendExchange), its exchange reaching the lens as the change
// Go returned, and its answer as its block changing.

import { ProviderAdapter } from './provider-adapter.js'
import { ContractViolation } from '../contract/sieve-block.js'

/** @typedef {import('../contract/container-provider.js').BlockData} BlockData */

/**
 * The bound services a chat is asked and named through, as the host's service
 * context offers them.
 * @typedef {object} ChatServices
 * @property {Pick<typeof import('../generated/bindings/sieve/sieve/bound/workspace.js'), 'Rename' | 'NameNow'>} workspace
 */

export class ChatProviderAdapter extends ProviderAdapter {
  /** @type {ChatServices} */ #services

  /**
   * @param {import('./container-model.js').ContainerModel} model
   * @param {unknown} _documentService unread: a chat's text is not handed back
   * @param {ChatServices} services
   */
  constructor(model, _documentService, services) {
    super(model)
    if (!services || typeof services.workspace?.NameNow !== 'function') {
      throw new ContractViolation('ChatProviderAdapter: construct over the bound workspace')
    }
    this.#services = services
  }

  /** @returns {ReadonlyArray<Readonly<BlockData>>} */
  getExchanges() {
    const exchanges = /** @type {Array<Readonly<BlockData>>} */ ([])
    for (const id of this.getOrder()) {
      const exchange = this.getBlock(id)
      if (exchange) exchanges.push(exchange)
    }
    return Object.freeze(exchanges)
  }

  /** @returns {Promise<void>} */
  nameNow() { return this.#services.workspace.NameNow(this.getUuid()) }

  /** @param {string} name @returns {Promise<void>} */
  rename(name) { return this.#services.workspace.Rename(this.getUuid(), String(name == null ? '' : name)).then(() => {}) }
}
