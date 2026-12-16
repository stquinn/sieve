// @ts-check
// The host's WholeContentProvider, the middle rung of three:
//
//     ProviderAdapter        reads only          ← a pinned version viewer, an outline
//     WholeContentAdapter    + container as text ← a PROMPT, its text
//     BlockProviderAdapter   + the block verbs   ← a DOCUMENT
//
// A DOCUMENT reaches the block verbs THROUGH this rung, so the hierarchy cannot
// express "block verbs but no text projection" — a container Sieve does not have.
// Its text is the document's markdown mode: getContents enters it, setContents
// leaves it. A prompt is its text alone: getContents reads it, flushContents
// hands it to Go, and the workspace's save writes it. Verb semantics are
// contract/container-provider.js's.
//
// Possession of a provider is authorization for exactly ONE container: the uuid
// every verb names is the model's, and nothing above this class holds one.
//
import { ProviderAdapter } from './provider-adapter.js'
import { ContractViolation } from '../contract/sieve-block.js'

export class WholeContentAdapter extends ProviderAdapter {
  /** @type {import('./document-service.js').DocumentService} */ #documents
  /** @type {import('../shell/service-context.js').ServiceContext} */ #services

  /**
   * @param {import('./container-model.js').ContainerModel} model
   * @param {import('./document-service.js').DocumentService} documentService
   * @param {import('../shell/service-context.js').ServiceContext} services
   */
  constructor(model, documentService, services) {
    super(model)
    if (!documentService || typeof documentService.call !== 'function') {
      throw new ContractViolation('WholeContentAdapter: construct over the DocumentService')
    }
    if (!services || !services.editor) throw new ContractViolation('WholeContentAdapter: construct over the bound services')
    this.#documents = documentService
    this.#services = services
  }

  /**
   * The queue this mount's calls on its container go through, so
   * BlockProviderAdapter adds its verbs over the SAME service.
   * @protected
   * @returns {import('./document-service.js').DocumentService}
   */
  get _documents() { return this.#documents }

  /**
   * The bound services this mount's calls are made on.
   * @protected
   * @returns {import('../shell/service-context.js').ServiceContext}
   */
  get _services() { return this.#services }

  /**
   * Shows the document as markdown and answers its body, which is from then the
   * truth until `setContents` hands it back. Rejects when Go refuses, which is
   * what keeps a mode flip where it is.
   * @returns {Promise<string>}
   */
  getContents() {
    const uuid = this.getUuid()
    return this.#documents.call(uuid, () => this.#services.editor.EnterMarkdown(uuid)).catch((e) => {
      console.warn('[whole-content] getContents did not answer', e)
      throw e
    })
  }

  /**
   * The one whole-content member that answers: the mode flip must not unmount
   * anything until Go has taken the buffer, and stays where it is when it rejects.
   * @param {string} text @returns {Promise<void>}
   */
  setContents(text) { return this.#documents.setContents(this.getUuid(), text || '') }

  /**
   * The in-flight whole-document handoff: Go keeps this text and does NOT
   * re-parse it.
   * @param {string} text
   */
  flushContents(text) {
    const uuid = this.getUuid()
    this.#documents.call(uuid, () => this.#services.editor.UpdateMarkdown(uuid, text || ''))
      .catch((err) => console.warn('[whole-content] flushContents failed', uuid, err))
  }
}
