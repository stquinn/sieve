// @ts-check
// The 'smart-card' kind's NodeView adapter. Opening the card's URL is the
// host's to do: the adapter hands it to the lens host's desktop.
//
// Registration needs a TipTap runtime (NodeViewRegistry.register is an inert
// no-op without one), so a marker Node.create is seeded BEFORE the import, the
// way code-node-view-menu.test.js does.
import { describe, it, expect, beforeAll, afterAll } from 'vitest'
import { getBlockKind } from '../src/static/renderers/block-kinds.js'
import { FakeLensHost } from './helpers/fake-lens-host.js'

const VENDOR = /** @type {any} */ (globalThis).TipTap

/** @type {any} */ let adapter

beforeAll(async () => {
  VENDOR.Node = { create: (/** @type {any} */ cfg) => ({ __node: cfg.name }) }
  VENDOR.mergeAttributes = (/** @type {any} */ a, /** @type {any} */ b) => Object.assign({}, a, b)
  await import('../src/static/lens/document-editor/surfaces/node-views/smart-card-node-view.js')
  adapter = getBlockKind('smart-card').renderer
})

afterAll(() => { delete VENDOR.Node; delete VENDOR.mergeAttributes })

describe('SmartCardNodeView — Open URL', () => {
  it.each([
    ['opens a card\'s link through the lens host\'s desktop', 'https://go.dev', [['https://go.dev']]],
    ['opens nothing for a card with none', '', []],
  ])('%s', (_name, href, opened) => {
    const lensHost = new FakeLensHost()
    const node = { type: { name: 'sieve-smart-card' }, attrs: { id: 'sc-1', kind: 'smart-card', href } }
    const items = adapter.buildContextMenuItems({ node, lensHost })
    items.find((/** @type {any} */ i) => i.label === 'Open URL').action()
    expect(lensHost.desktop.open.mock.calls).toEqual(opened)
  })
})
