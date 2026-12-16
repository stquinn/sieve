// @ts-check
// BlockJob: the job of one block, as a person runs it again or stops it — the
// block named by the uuid of the container it is drawn from and its id, and
// both verbs called on the host's bound editor (LensHost.editor). The outcome
// arrives as the block changing; a refusal is logged, never thrown, since both
// are pressed mid-gesture (EditorCall.settle).

import { EditorCall } from '../contract/lens-host.js'

export class BlockJob {
  /** @type {Readonly<import('../contract/lens-host.js').EditorService>} */ #editor
  /** @type {string} */ #container
  /** @type {string} */ #block

  /**
   * The job of block `block` of container `container`, or null when none can be
   * run: the host carries no editor that runs a job, or the block is drawn from
   * no container.
   * @param {Readonly<import('../contract/lens-host.js').EditorService>|null|undefined} editor
   * @param {string} container @param {string} block
   * @returns {BlockJob|null}
   */
  static of(editor, container, block) {
    return editor && typeof editor.RetryBlockJob === 'function' && container && block ? new BlockJob(editor, container, block) : null
  }

  /**
   * @param {Readonly<import('../contract/lens-host.js').EditorService>} editor
   * @param {string} container @param {string} block
   */
  constructor(editor, container, block) {
    this.#editor = editor
    this.#container = container
    this.#block = block
  }

  /** Runs the block's job again. */
  retry() {
    EditorCall.settle(this.#editor.RetryBlockJob(this.#container, this.#block), 'retry of ' + this.#block)
  }

  /** Stops the block's job, queued or running. */
  stop() {
    EditorCall.settle(this.#editor.StopBlockJob(this.#container, this.#block), 'stop of ' + this.#block)
  }
}
