// @ts-check
import { describe, it, expect, vi } from 'vitest'
import { DesktopBridge } from '../src/static/shell/desktop-bridge.js'
import { AppClosing, MenuCommand } from '../src/static/generated/bindings/events/index.js'

/** A runtime whose subscription is a spy, and whose `emit(name, data)` raises
 *  an event as the app would. */
function fakeRuntime() {
  /** @type {Map<string, Array<(event: {data?: any}) => void>>} */ const heard = new Map()
  const stop = vi.fn()
  const On = vi.fn((/** @type {string} */ name, /** @type {(event: {data?: any}) => void} */ cb) => {
    heard.set(name, [...(heard.get(name) || []), cb])
    return stop
  })
  /** @param {string} name @param {any} [data] */
  const emit = (name, data) => (heard.get(name) || []).forEach((cb) => cb({ data }))
  return { On, emit, stop }
}

describe('DesktopBridge — the desktop app\'s runtime as the page uses it', () => {
  it('calls a handler with the data of each event of the name it heard, and not another, until stopped', () => {
    const rt = fakeRuntime()
    const handler = vi.fn()
    expect(new DesktopBridge(rt).on(MenuCommand, handler)).toBe(rt.stop)
    rt.emit(AppClosing, undefined)
    rt.emit(MenuCommand, { verb: 'open-recent', path: '/lib' })
    rt.emit(MenuCommand, { verb: 'save', path: '' })
    expect(handler.mock.calls).toEqual([[{ verb: 'open-recent', path: '/lib' }], [{ verb: 'save', path: '' }]])
  })
})
