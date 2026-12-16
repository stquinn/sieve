// @ts-check
// BlockProviderAdapter: the host's provider for a DOCUMENT, the BlockContainerProvider
// and WholeContentProvider of contract/container-provider.js over one container.
// Possession of a provider is authorization for exactly ONE container: the uuid
// it answers is the model's.
//
// It is the MODEL: what the container holds, read, and the cue that it changed.
// A view edits the container on its host's editor, naming this uuid, and what
// the call changed is in the model before the call answers. Its text is the
// document's markdown mode, which the lens enters on the host's editor
// (EnterMarkdown) and `setContents` leaves: one turn of two calls, which only
// the host can make as one.

import { ContractViolation } from '../contract/sieve-block.js'
import { ProviderAdapter } from './provider-adapter.js'

export class BlockProviderAdapter extends ProviderAdapter {
  /** @type {import('./document-service.js').DocumentService} */ #documents

  /**
   * @param {import('./container-model.js').ContainerModel} model
   * @param {import('./document-service.js').DocumentService} documentService what
   *   hands the container's text back, and switches spelling
   */
  constructor(model, documentService) {
    super(model)
    if (!documentService || typeof documentService.setContents !== 'function') {
      throw new ContractViolation('BlockProviderAdapter: construct over the DocumentService')
    }
    this.#documents = documentService
  }

  /**
   * Hands the whole document back as text and shows it as blocks again, its
   * blocks resetting the model: the mode flip must not unmount anything until Go
   * has taken the buffer, and stays where it is when it rejects.
   * @param {string} text @returns {Promise<void>}
   */
  setContents(text) { return this.#documents.setContents(this.getUuid(), text || '') }

  /** @returns {boolean} whether spelling is checked, in this document and every other */
  isSpellChecked() { return this.#documents.spelling.enabled }

  /** Checks spelling, or stops, in this document and every other.
   *  @param {boolean} checked */
  requestSpellCheck(checked) { this.#documents.spelling.check(checked) }
}
