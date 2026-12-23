// @ts-check
// JobsStatus — the AI jobs the app runs, as the status bar's jobs slot draws
// them and each tab whose document a job works on shows them, from the jobs
// snapshot the app tells (`jobs:changed`).

import * as AppEvent from '../generated/bindings/events/index.js'

/** @typedef {import('../generated/bindings/sieve/sieve/domain/models.js').JobInfo} ReportedJob */

/** @typedef {{label: string, docId: string, spinTab: boolean, done: number, total: number}} RunningJob */

export class JobsStatus {
  /** @type {Document} */ #doc
  /** @type {Pick<import('./desktop-bridge.js').DesktopBridge, 'on'>} */ #events
  /** @type {RunningJob[]} */ #active = []
  /** @type {ReportedJob[]} */ #queued = []

  /**
   * @param {Document} doc the page the status bar and the tabs are in
   * @param {Pick<import('./desktop-bridge.js').DesktopBridge, 'on'>} events what the desktop app tells the page
   */
  constructor(doc, events) {
    this.#doc = doc
    this.#events = events
  }

  /** How many jobs run now. @returns {number} */
  get running() { return this.#active.length }

  /** Whether a job that runs now shows as work on document `id`.
   *  @param {string} id @returns {boolean} */
  spins(id) { return !!id && this.#active.some((job) => job.spinTab && job.docId === id) }

  /** Starts hearing the snapshots. @returns {this} */
  attach() {
    this.#events.on(AppEvent.JobsChanged, (snapshot) => {
      this.#apply(snapshot?.active || [], snapshot?.queued || [])
    })
    return this
  }

  /** Takes a snapshot whole: what it reports running and queued is all that is.
   *  A job with no id is none. @param {ReportedJob[]} active @param {ReportedJob[]} queued */
  #apply(active, queued) {
    for (const job of this.#active) if (job.spinTab && job.docId) this.#spin(job.docId, false)
    this.#active = active.filter((j) => !!j.jobId).map((j) => ({
      label: j.label || 'Working...', docId: j.docId || '', spinTab: !!j.spinTab, done: j.done || 0, total: j.total || 0,
    }))
    for (const job of this.#active) if (job.spinTab && job.docId) this.#spin(job.docId, true)
    this.#queued = queued.filter((j) => !!j.jobId)
    this.#draw()
  }

  /** Draws the jobs slot: the first running job's text with a spinner, how many
   *  more run, and how many wait; empty when none does either. */
  #draw() {
    const slot = this.#doc.querySelector('.status-bar__jobs')
    if (!slot) return
    slot.innerHTML = ''
    if (this.#active.length) {
      const labels = this.#active.map((job) => JobsStatus.#text(job))
      const active = this.#span('status-bar__job-active', '', labels.join('\n'))
      active.appendChild(this.#span('status-bar__spinner', '', ''))
      active.appendChild(this.#span('status-bar__task', labels[0], ''))
      if (labels.length > 1) {
        active.appendChild(this.#span('status-bar__job-more', '+' + (labels.length - 1) + ' more', labels.slice(1).join('\n')))
      }
      slot.appendChild(active)
    }
    if (this.#queued.length) {
      slot.appendChild(this.#span('status-bar__job-queued', this.#queued.length + ' queued',
        this.#queued.map((j) => j.label || 'queued').join('\n')))
    }
  }

  /** @param {string} cls @param {string} text @param {string} title @returns {HTMLElement} */
  #span(cls, text, title) {
    const span = this.#doc.createElement('span')
    span.className = cls
    if (text) span.textContent = text
    if (title) span.title = title
    return span
  }

  /** A job's label, followed by "done / total" when it says how far it has got.
   *  @param {RunningJob} job @returns {string} */
  static #text(job) {
    return job.total > 0 ? job.label + ' ' + job.done + ' / ' + job.total : job.label
  }

  /** Shows or hides the spinner of the tab of document `id`, and of the meta
   *  panel when the editor shows that document. @param {string} id @param {boolean} on */
  #spin(id, on) {
    const tab = this.#doc.querySelector('[data-tab-id="' + id + '"]')
    if (tab) {
      tab.querySelector('.tab-icon-normal')?.classList.toggle('hidden', on)
      tab.querySelector('.tab-spinner')?.classList.toggle('hidden', !on)
    }
    const meta = this.#doc.getElementById('meta-thinking-spinner')
    if (meta && this.#doc.getElementById('tiptap-mount')?.getAttribute('data-uuid') === id) meta.classList.toggle('hidden', !on)
  }
}
