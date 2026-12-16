// @ts-check
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { FocusDwell } from '../src/static/shell/focus-dwell.js'

describe('FocusDwell — counts the dwell on what is shown while the user is active', () => {
  /** @type {string[]} */ let focused
  /** @type {FocusDwell} */ let dwell
  beforeEach(() => {
    vi.useFakeTimers()
    focused = []
    dwell = new FocusDwell(document, (uuid) => focused.push(uuid)).attach()
  })
  afterEach(() => {
    dwell.arm('')
    vi.useRealTimers()
  })

  const act = () => document.dispatchEvent(new MouseEvent('click'))

  // Each step waits its ms, then, when it says so, the user acts.
  it.each([
    ['once shown FIRST_MS', [[FocusDwell.FIRST_MS, false]], ['a']],
    ['not before', [[FocusDwell.FIRST_MS - 1, false]], []],
    ['and again each EVERY_MS the user stays active',
      [[FocusDwell.EVERY_MS / 2, true], [FocusDwell.EVERY_MS / 2, false]], ['a', 'a']],
    ['but not when the user has been idle past IDLE_MS', [[FocusDwell.EVERY_MS, false]], ['a']],
  ])('counts a focus %s', async (_name, steps, counted) => {
    dwell.arm('a')
    for (const [ms, acts] of /** @type {Array<[number, boolean]>} */ (steps)) {
      await vi.advanceTimersByTimeAsync(ms)
      if (acts) act()
    }
    expect(focused).toEqual(counted)
  })

  it('ends the count on what was shown before, and counts nothing once disarmed', async () => {
    dwell.arm('a')
    dwell.arm('b')
    await vi.advanceTimersByTimeAsync(FocusDwell.FIRST_MS)
    dwell.arm('')
    await vi.advanceTimersByTimeAsync(FocusDwell.EVERY_MS)
    expect(focused).toEqual(['b'])
  })
})
