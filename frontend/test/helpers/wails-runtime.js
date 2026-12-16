// @ts-check
// What `@wailsio/runtime` resolves to under vitest (vitest.config.js): the
// desktop app's runtime as the generated bindings and ServiceContext import
// it, each call a spy that resolves and each event subscription hearing
// nothing. A test file gets a fresh copy, so its spies are its own.

import { vi } from 'vitest'

/** @param {any} source */
const Any = (source) => source

export const Call = { ByID: vi.fn(() => Promise.resolve()) }

export const CancellablePromise = Promise

/** The runtime's creation functions, as the generated models call them. A
 *  fresh event registry on each read: every evaluation of the generated
 *  bindings fills one and freezes it. */
export const Create = {
  Any,
  /** @param {(source: any) => any} element */
  Array: (element) => (/** @type {any} */ source) => (source === null ? [] : element === Any ? source : source.map(element)),
  /** @param {(source: any) => any} _key @param {(source: any) => any} value */
  Map: (_key, value) => (/** @type {any} */ source) => {
    if (source === null) return {}
    if (value !== Any) for (const k in source) source[k] = value(source[k])
    return source
  },
  /** @param {(source: any) => any} element */
  Nullable: (element) => (/** @type {any} */ source) => (source === null ? null : element(source)),
  get Events() { return {} },
}

export const Events = { On: vi.fn(() => () => {}) }
