// @ts-check
// contract/ is the Lens↔Host wall: every module in it loads on its own. What
// it may import is its row of the package DAG (lens-isolation.test.js).

import { describe, it, expect } from 'vitest'
import { readdirSync } from 'node:fs'
import path from 'node:path'

// happy-dom's global `URL` shadows node's during the test run, so resolving
// this directory via `new URL(..., import.meta.url)` is unreliable here;
// vitest's root is the `frontend/` package root (vitest.config.js), which
// `process.cwd()` matches at test time.
const CONTRACT_DIR = path.resolve(process.cwd(), 'src/static/contract')

const jsFiles = readdirSync(CONTRACT_DIR).filter((f) => f.endsWith('.js')).sort()

describe('contract/', () => {
  it('found the files it means to police', () => {
    // A directory-read bug (wrong path, empty dir) must not pass the suite by
    // vacuously finding nothing to assert against.
    expect(jsFiles).toEqual([
      'chat-container-provider.js',
      'container-feed-listener.js',
      'container-provider.js',
      'container-update-listener.js',
      'ink-container-provider.js',
      'lens-capabilities.js',
      'lens-host.js',
      'selection-listener.js',
      'sieve-block.js',
    ])
  })

  it('every contract module loads as an ES module', async () => {
    const chatContainerProvider = await import('../src/static/contract/chat-container-provider.js')
    const containerFeedListener = await import('../src/static/contract/container-feed-listener.js')
    const containerProvider = await import('../src/static/contract/container-provider.js')
    const inkContainerProvider = await import('../src/static/contract/ink-container-provider.js')
    const containerUpdateListener = await import('../src/static/contract/container-update-listener.js')
    const lensCapabilities = await import('../src/static/contract/lens-capabilities.js')
    const lensHost = await import('../src/static/contract/lens-host.js')
    const selectionListener = await import('../src/static/contract/selection-listener.js')
    const sieveBlock = await import('../src/static/contract/sieve-block.js')
    expect(chatContainerProvider).toBeTypeOf('object')
    expect(containerFeedListener).toBeTypeOf('object')
    expect(containerProvider).toBeTypeOf('object')
    expect(inkContainerProvider.InkNoteSyncing).toBeTypeOf('function')
    expect(containerUpdateListener).toBeTypeOf('object')
    expect(lensCapabilities.LensCapability.BLOCKS).toBe('blocks')
    expect(lensCapabilities.LensCapability.ASK).toBe('ask')
    expect(Object.values(lensHost.INERT_LENS_HOST).concat([lensHost.INERT_LENS_HOST]).every(Object.isFrozen)).toBe(true)
    expect(selectionListener).toBeTypeOf('object')
    expect(sieveBlock.SieveBlock).toBeTypeOf('function')
  })
})
