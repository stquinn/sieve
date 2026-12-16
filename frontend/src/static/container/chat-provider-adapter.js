// @ts-check
// The host's ChatContainerProvider over (model, DocumentService, ChatServices): a
// chat's exchanges read as the model holds them, a question asked, and an
// unanswered exchange or a block of an answer retried, the exchange being answered
// stopped, and the chat named now or
// by hand by the bound workspace. Semantics are contract/chat-container-provider.js's.
// Like every adapter it writes nothing to the model: an exchange reaches the lens
// as the change Go returned, folded by the host, and its answer as its block
// changing.

import { ProviderAdapter } from './provider-adapter.js'
import { ContractViolation } from '../contract/sieve-block.js'

/** @typedef {import('../contract/container-provider.js').BlockData} BlockData */
/** @typedef {import('../contract/chat-container-provider.js').ChatQuestionBlock} ChatQuestionBlock */

/**
 * The bound services a chat is asked and named through, as the host's service
 * context offers them.
 * @typedef {object} ChatServices
 * @property {Pick<typeof import('../generated/bindings/sieve/sieve/bound/editor.js'), 'AppendExchange'>} editor
 * @property {Pick<typeof import('../generated/bindings/sieve/sieve/bound/workspace.js'), 'Rename' | 'NameNow'>} workspace
 */

export class ChatProviderAdapter extends ProviderAdapter {
  /** @type {import('./document-service.js').DocumentService} */ #documents
  /** @type {ChatServices} */ #services

  /**
   * @param {import('./container-model.js').ContainerModel} model
   * @param {import('./document-service.js').DocumentService} documentService
   * @param {ChatServices} services
   */
  constructor(model, documentService, services) {
    super(model)
    if (!documentService || typeof documentService.apply !== 'function') {
      throw new ContractViolation('ChatProviderAdapter: construct over the DocumentService')
    }
    if (!services || typeof services.editor?.AppendExchange !== 'function' || typeof services.workspace?.NameNow !== 'function') {
      throw new ContractViolation('ChatProviderAdapter: construct over the bound editor and workspace')
    }
    this.#documents = documentService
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

  /** @param {ReadonlyArray<ChatQuestionBlock>} question */
  requestAsk(question) {
    if (!Array.isArray(question) || question.length === 0) {
      console.warn('[chat-provider] requestAsk: a question holds at least one block, dropped')
      return
    }
    const uuid = this.getUuid()
    this.#documents.apply(uuid, () => this.#services.editor.AppendExchange(uuid, /** @type {any[]} */ (question)))
      .catch((err) => console.warn('[chat-provider] requestAsk failed', uuid, err))
  }

  /** @returns {Promise<void>} */
  nameNow() { return this.#services.workspace.NameNow(this.getUuid()) }

  /** @param {string} name @returns {Promise<void>} */
  rename(name) { return this.#services.workspace.Rename(this.getUuid(), String(name == null ? '' : name)).then(() => {}) }
}
