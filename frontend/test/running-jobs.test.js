// @ts-check
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { RunningJobs } from '../src/static/shell/running-jobs.js'

/** How many jobs run, as each test sets it. */
const jobs = { running: 0 }

describe('RunningJobs — waits for the AI jobs running now, showing what waits', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    document.body.innerHTML = '<div id="pending-close-overlay" style="display:none">' +
      '<h2 class="pending-close-title"></h2><p class="pending-close-body"></p></div>'
  })
  afterEach(() => {
    vi.useRealTimers()
    jobs.running = 0
    document.body.innerHTML = ''
  })

  const overlay = () => /** @type {HTMLElement} */ (document.getElementById('pending-close-overlay'))

  it('resolves at once, showing nothing, when no job runs', async () => {
    await new RunningJobs(document, jobs).ended('Closing', 'waiting')
    expect(overlay().style.display).toBe('none')
  })

  it('shows the overlay with what waits while a job runs, and resolves once none does', async () => {
    jobs.running = 2
    let done = false
    new RunningJobs(document, jobs).ended('Closing', 'Waiting for AI tasks').then(() => { done = true })
    await vi.advanceTimersByTimeAsync(RunningJobs.POLL_MS * 3)
    expect(done).toBe(false)
    expect(overlay().style.display).toBe('flex')
    expect(overlay().textContent).toBe('ClosingWaiting for AI tasks')
    jobs.running = 0
    await vi.advanceTimersByTimeAsync(RunningJobs.POLL_MS)
    expect(done).toBe(true)
    new RunningJobs(document, jobs).hide()
    expect(overlay().style.display).toBe('none')
  })
})
