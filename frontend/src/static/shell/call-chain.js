// @ts-check

/**
 * The calls the page makes about each container, run one at a time per
 * container in the order they were made. A call waits for the call before it on
 * the same container to settle, however it settled: a rejected call is its own
 * caller's failure and holds up nothing behind it. Calls on different
 * containers do not wait for one another.
 */
export class CallChain {
  /** @type {Map<string, Promise<void>>} uuid → the settling of the last call queued on it */ #tails = new Map()

  /**
   * Queues `call` on the chain of `uuid`. It runs once every call queued before
   * it on that chain has settled, and what it answers is what this answers.
   * @template T
   * @param {string} uuid
   * @param {() => PromiseLike<T> | T} call
   * @returns {Promise<T>}
   */
  enqueue(uuid, call) {
    return this.enqueueAcross([uuid], call)
  }

  /**
   * Queues one `call` on the chain of every uuid in `uuids`: it runs once every
   * call queued before it on any of them has settled, and every call queued
   * after it on any of them waits for it.
   * @template T
   * @param {ReadonlyArray<string>} uuids
   * @param {() => PromiseLike<T> | T} call
   * @returns {Promise<T>}
   */
  enqueueAcross(uuids, call) {
    const ahead = uuids.map((uuid) => this.#tails.get(uuid) || Promise.resolve())
    const result = Promise.all(ahead).then(() => call())
    /** @type {Promise<void>} */
    const tail = result.then(() => {}, () => {})
    for (const uuid of uuids) this.#tails.set(uuid, tail)
    tail.then(() => {
      for (const uuid of uuids) if (this.#tails.get(uuid) === tail) this.#tails.delete(uuid)
    })
    return result
  }
}
