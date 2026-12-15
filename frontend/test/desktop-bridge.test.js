// @ts-check
import { describe, it, expect, vi } from 'vitest'
import { DesktopBridge } from '../src/static/shell/desktop-bridge.js'

/** The event names the generated bindings export. */
const NAMES = { AppClosing: 'app:closing', AppFilesDropped: 'app:files-dropped', MenuCommand: 'menu:command' }

/** A runtime whose subscription is a spy, and whose `emit(name, data)` raises
 *  an event as the app would. */
function fakeRuntime() {
  /** @type {Map<string, Array<(event: {data?: any}) => void>>} */ const heard = new Map()
  const stop = vi.fn()
  const events = {
    On: vi.fn((/** @type {string} */ name, /** @type {(event: {data?: any}) => void} */ cb) => {
      heard.set(name, [...(heard.get(name) || []), cb])
      return stop
    }),
  }
  /** @param {string} name @param {any} [data] */
  const emit = (name, data) => (heard.get(name) || []).forEach((cb) => cb({ data }))
  return { names: NAMES, events, emit, stop }
}

describe('DesktopBridge — the desktop app\'s runtime as the page uses it', () => {
  // Each subscription hears its own event and not another, as the generated
  // bindings name them, and hands the handler what the page needs of its data.
  it.each([
    ['onClosing', NAMES.AppClosing, NAMES.AppFilesDropped, undefined, []],
    ['onFilesDropped', NAMES.AppFilesDropped, NAMES.AppClosing, { x: 40, y: 50 }, [{ x: 40, y: 50 }]],
    ['onMenuCommand', NAMES.MenuCommand, NAMES.AppClosing, { verb: 'open-recent', path: '/lib' }, [{ verb: 'open-recent', path: '/lib' }]],
    ['onMenuCommand', NAMES.MenuCommand, NAMES.AppFilesDropped, { verb: 'save' }, [{ verb: 'save', path: '' }]],
  ])('%s calls its handler each time the app emits %s, until stopped', (subscribe, name, other, data, args) => {
    const rt = fakeRuntime()
    const handler = vi.fn()
    expect(/** @type {any} */ (new DesktopBridge(rt))[subscribe](handler)).toBe(rt.stop)
    rt.emit(other, data)
    rt.emit(name, data)
    rt.emit(name, data)
    expect(handler.mock.calls).toEqual([args, args])
  })
})
