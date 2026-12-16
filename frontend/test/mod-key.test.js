// @ts-check
// ModKey — the platform's command modifier: Command on a Mac, Control elsewhere.

import { describe, it, expect, afterEach, vi } from 'vitest'
import { ModKey } from '../src/static/renderers/mod-key.js'

describe('ModKey', () => {
  afterEach(() => { vi.restoreAllMocks() })

  it.each([
    ['MacIntel', { metaKey: true }, true, '⌘'],
    ['MacIntel', { ctrlKey: true }, false, '⌘'],
    ['Linux x86_64', { ctrlKey: true }, true, 'Ctrl'],
    ['Linux x86_64', { metaKey: true }, false, 'Ctrl'],
    ['Linux x86_64', null, false, 'Ctrl'],
  ])('on %s, %o is held: %s, and the hint says %s', (platform, event, held, label) => {
    vi.spyOn(navigator, 'platform', 'get').mockReturnValue(platform)
    expect([ModKey.held(event), ModKey.label]).toEqual([held, label])
  })
})
