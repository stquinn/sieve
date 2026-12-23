// @ts-check
// JobsStatus: the status bar's jobs slot, and the count of running jobs, drawn
// from the snapshot the page hears.

import { describe, it, expect, beforeEach, afterEach } from 'vitest'
import { JobsStatus } from '../src/static/shell/jobs-status.js'
import { FakeEvents } from './helpers/service-rig.js'

const events = new FakeEvents()
const jobs = new JobsStatus(document, events).attach()

describe('JobsStatus draws the jobs slot from each snapshot', () => {
  const pushSnapshot = (/** @type {any} */ detail) => {
    events.emit('jobs:changed', detail)
  }

  beforeEach(() => {
    document.body.innerHTML = '<div class="status-bar"><div class="status-bar__left"><div class="status-bar__jobs"></div></div></div>'
    pushSnapshot({ active: [], queued: [] })
  })

  afterEach(() => {
    pushSnapshot({ active: [], queued: [] })
    document.body.innerHTML = ''
  })

  it('renders a single active job with its label and tooltip and no +N more cell', () => {
    pushSnapshot({
      active: [{ jobId: 'j1', docId: 'doc1', label: 'Transcribing Field Notes, page 3' }],
      queued: [],
    })
    const slot = document.querySelector('.status-bar__jobs')
    const active = slot.querySelector('.status-bar__job-active')
    const task = slot.querySelector('.status-bar__task')
    expect(active).not.toBeNull()
    expect(active.title).toBe('Transcribing Field Notes, page 3')
    expect(active.querySelector('.status-bar__spinner')).not.toBeNull()
    expect(task.textContent).toBe('Transcribing Field Notes, page 3')
    expect(slot.querySelector('.status-bar__job-more')).toBeNull()
    expect(slot.querySelector('.status-bar__job-queued')).toBeNull()
    expect(jobs.running).toBe(1)
  })

  it('renders +N more and multiline tooltips for multiple active jobs', () => {
    pushSnapshot({
      active: [
        { jobId: 'j1', label: '/btw: how do we wire the workspace channel?' },
        { jobId: 'j2', label: 'Filing Architecture Notes…' },
        { jobId: 'j3', label: 'Naming Scratchpad…' },
      ],
      queued: [],
    })
    const slot = document.querySelector('.status-bar__jobs')
    const active = slot.querySelector('.status-bar__job-active')
    const task = slot.querySelector('.status-bar__task')
    const more = slot.querySelector('.status-bar__job-more')
    expect(task.textContent).toBe('/btw: how do we wire the workspace channel?')
    expect(active.title).toBe(
      '/btw: how do we wire the workspace channel?\nFiling Architecture Notes…\nNaming Scratchpad…'
    )
    expect(more).not.toBeNull()
    expect(more.textContent).toBe('+2 more')
    expect(more.title).toBe('Filing Architecture Notes…\nNaming Scratchpad…')
    expect(jobs.running).toBe(3)
  })

  it.each([
    ['a job that says how far it has got', { done: 140, total: 295 }, 'Syncing Field Notes 140 / 295'],
    ['a job that does not', {}, 'Syncing Field Notes'],
  ])('draws done / total beside the label of %s', (_name, progress, text) => {
    pushSnapshot({ active: [{ jobId: 'j1', label: 'Syncing Field Notes', ...progress }], queued: [] })
    const active = document.querySelector('.status-bar__jobs .status-bar__job-active')
    expect(active.querySelector('.status-bar__task').textContent).toBe(text)
    expect(active.title).toBe(text)
  })

  it('renders active, +N more, and queued cells together and clears when idle', () => {
    pushSnapshot({
      active: [
        { jobId: 'j1', label: 'Explaining block…' },
        { jobId: 'j2', label: 'Transcribing Daily Log, page 1' },
      ],
      queued: [
        { jobId: 'q1', label: 'Describe image' },
        { jobId: 'q2', label: 'Smart file' },
      ],
    })
    const slot = document.querySelector('.status-bar__jobs')
    const active = slot.querySelector('.status-bar__job-active')
    const more = slot.querySelector('.status-bar__job-more')
    const queued = slot.querySelector('.status-bar__job-queued')
    expect(active.title).toBe('Explaining block…\nTranscribing Daily Log, page 1')
    expect(more.textContent).toBe('+1 more')
    expect(more.title).toBe('Transcribing Daily Log, page 1')
    expect(queued).not.toBeNull()
    expect(queued.textContent).toBe('2 queued')
    expect(queued.title).toBe('Describe image\nSmart file')

    pushSnapshot({ active: [], queued: [] })
    expect(slot.innerHTML).toBe('')
    expect(jobs.running).toBe(0)
  })

  it.each([
    ['a job with no id is none', [{ docId: 'doc1' }, { jobId: 'j2', label: 'Working' }], 1, 'Working'],
    ['a job with no label is Working...', [{ jobId: 'j1' }], 1, 'Working...'],
    ['a command is a job like every other', [{ jobId: 'cmd-1', category: 'commands', label: '/btw' }, { jobId: 'j2', category: 'ai', label: 'Filing...' }], 2, '/btw'],
  ])('counts and draws what runs: %s', (_name, active, running, first) => {
    pushSnapshot({ active, queued: [{ jobId: 'q1', category: 'commands' }, { label: 'no id' }] })
    expect(jobs.running).toBe(running)
    expect(document.querySelector('.status-bar__task')?.textContent).toBe(first)
    expect(document.querySelector('.status-bar__job-queued')?.textContent).toBe('1 queued')
  })

  it('spins the tab of the document a job works on while it runs, and the meta panel when that document is shown', () => {
    document.body.insertAdjacentHTML('beforeend', '<div data-tab-id="doc1"><span class="tab-icon-normal"></span><span class="tab-spinner hidden"></span></div>' +
      '<div id="tiptap-mount" data-uuid="doc1"></div><span id="meta-thinking-spinner" class="hidden"></span>')
    const spinning = () => [document.querySelector('.tab-icon-normal')?.classList.contains('hidden'),
      document.querySelector('.tab-spinner')?.classList.contains('hidden'),
      document.getElementById('meta-thinking-spinner')?.classList.contains('hidden')]
    pushSnapshot({ active: [{ jobId: 'j1', docId: 'doc1', spinTab: true }], queued: [] })
    expect(spinning()).toEqual([true, false, false])
    expect([jobs.spins('doc1'), jobs.spins('doc2'), jobs.spins('')]).toEqual([true, false, false])
    pushSnapshot({ active: [], queued: [] })
    expect(spinning()).toEqual([false, true, true])
    expect(jobs.spins('doc1')).toBe(false)
  })
})
