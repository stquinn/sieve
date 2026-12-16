// @ts-check
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { LibraryActions } from '../src/static/shell/library-actions.js'
import { RunningJobs } from '../src/static/shell/running-jobs.js'
import { fakeServices } from './helpers/service-rig.js'

/** How many AI jobs run, as a test sets it. */
const jobs = { running: 0 }

describe('LibraryActions — opens another library as the page declares or the menu asks', () => {
  /** @type {ReturnType<typeof fakeServices>} */ let services
  /** @type {string[]} */ let order
  /** @type {any} */ let stop
  /** @type {any} */ let reload
  /** @type {LibraryActions} */ let actions

  beforeEach(() => {
    vi.useFakeTimers()
    services = fakeServices()
    order = []
    stop = vi.fn(() => { order.push('stop'); return Promise.resolve() })
    reload = vi.fn()
    services.library.OpenLibrary.mockImplementation((path) => { order.push('open ' + path); return Promise.resolve() })
    services.library.CreateLibrary.mockImplementation((path) => { order.push('create ' + path); return Promise.resolve() })
    document.body.innerHTML =
      '<button data-action="open-library"><span>Open</span></button>' +
      '<button data-action="create-library">Create</button>' +
      '<form data-action="create-library-at"><input name="path"><button type="submit">Init</button></form>'
    actions = new LibraryActions(document, services.library, services.desktop, stop, jobs, reload).attach()
  })

  afterEach(() => {
    actions.detach()
    vi.useRealTimers()
    vi.restoreAllMocks()
    document.body.innerHTML = ''
  })

  /** Runs the timers until the action the gesture started has settled. */
  const settle = () => vi.advanceTimersByTimeAsync(RunningJobs.POLL_MS * 2)

  it.each([
    ['the open button, by a click inside it', () => document.querySelector('[data-action="open-library"] span'), 'open /lib'],
    ['the create button', () => document.querySelector('[data-action="create-library"]'), 'create /lib'],
  ])('%s: a directory is chosen, the workspace stopped, then the library opened', async (_name, target, opened) => {
    services.desktop.ChooseDirectory.mockResolvedValue('/lib')
    const el = /** @type {HTMLElement} */ (target())
    el.click()
    await settle()
    expect(services.desktop.ChooseDirectory).toHaveBeenCalledTimes(1)
    expect(order).toEqual(['stop', opened])
  })

  it('a cancelled chooser opens nothing and stops nothing', async () => {
    services.desktop.ChooseDirectory.mockResolvedValue('')
    actions.open()
    await settle()
    expect(order).toEqual([])
  })

  it.each([
    ['a path: the library there is made or opened', '  ~/notes ', ['stop', 'create ~/notes']],
    ['no path: nothing', '   ', []],
  ])('the path form, submitted with %s', async (_name, path, done) => {
    const form = /** @type {HTMLFormElement} */ (document.querySelector('form'))
    const input = /** @type {HTMLInputElement} */ (form.elements.namedItem('path'))
    input.value = path
    const submit = new Event('submit', { bubbles: true, cancelable: true })
    form.dispatchEvent(submit)
    await settle()
    expect(submit.defaultPrevented).toBe(true)
    expect(order).toEqual(done)
  })

  it('a running AI job is waited for before the workspace is stopped and the library opened', async () => {
    jobs.running = 1
    actions.openAt('/lib')
    await vi.advanceTimersByTimeAsync(2000)
    expect(order).toEqual([])
    jobs.running = 0
    await settle()
    expect(order).toEqual(['stop', 'open /lib'])
  })

  it('a library that does not open is said, and the page is loaded again over the library still open', async () => {
    const alert = vi.spyOn(window, 'alert').mockImplementation(() => { order.push('alert') })
    vi.spyOn(console, 'error').mockImplementation(() => {})
    reload.mockImplementation(() => { order.push('reload') })
    services.library.OpenLibrary.mockRejectedValue(new Error('not a library'))
    actions.openAt('/nope')
    await settle()
    expect(alert.mock.calls[0][0]).toContain('not a library')
    expect(order).toEqual(['stop', 'alert', 'reload'])
  })

  it('reloads the page once the library it asked for is open', async () => {
    actions.openAt('/lib')
    await settle()
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('does not reload on the library topic, which every connect publishes', () => {
    document.dispatchEvent(new Event('sieve:invalidate-library'))
    expect(reload).not.toHaveBeenCalled()
  })
})
