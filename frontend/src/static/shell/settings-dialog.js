// @ts-check
// settings-dialog.js — SettingsDialog: the settings dialog, drawn from the bound
// settings read and saved by the one bound save.

import { ContainerKind } from '../generated/bindings/sieve/sieve/domain/models.js'
import { LinkPhase } from '../generated/bindings/sieve/sieve/ink/models.js'

/** @typedef {import('../generated/bindings/sieve/sieve/domain/models.js').SettingsPanel} SettingsPanel */
/** @typedef {import('../generated/bindings/sieve/sieve/domain/models.js').SettingsForm} SettingsForm */
/** @typedef {import('../generated/bindings/sieve/sieve/domain/models.js').SettingsSave} SettingsSave */
/** @typedef {import('../generated/bindings/sieve/sieve/domain/models.js').ToolRow} ToolRow */
/** @typedef {import('../generated/bindings/sieve/sieve/domain/models.js').ServerRow} ServerRow */
/** @typedef {import('../generated/bindings/sieve/sieve/notebook/models.js').SyncView} SyncView */

/**
 * What the dialog asks of the bound services: the settings read and save, the
 * workspace that remembers the open panel, the notebooks' sync, and the
 * desktop's directory picker.
 * @typedef {object} SettingsServices
 * @property {{Settings: () => Promise<SettingsPanel>, SaveSettings: (save: SettingsSave) => Promise<void>}} settings
 * @property {{ShowSettingsPanel: (panel: string) => Promise<void>}} workspace
 * @property {{SyncStatus: () => Promise<SyncView>, SetSyncEnabled: (on: boolean) => Promise<void>, NewKey: () => Promise<void>}} notebooks
 * @property {{ChooseDirectory: (title: string) => Promise<string>}} desktop
 */

/**
 * How one simple input reads and writes its field of the form: `text` is a
 * string, `int` a whole number (blank is 0), `bool` a checkbox.
 * @typedef {'text'|'int'|'bool'} FieldType
 */

/**
 * The settings dialog of `doc` (`#settings-dialog`, painted into
 * `#settings-dialog-content`). `show` reads the settings (`Settings`), draws
 * every tab from the read with the remembered one open, and shows the dialog
 * modal. Choosing a tab tells the workspace (`ShowSettingsPanel`). The
 * typography controls preview on the page as they change, by writing the
 * `--theme-*` property each one overrides on the document element; closing the
 * dialog takes those back off, and a save's reloaded theme carries what was
 * saved. The Notebooks tab shows the sync as `SyncStatus` says it, and paints
 * it again, touching no other field, whenever the page hears the ink or a
 * notebook change while the dialog is open; its switch (`SetSyncEnabled`) and
 * New key (`NewKey`) act at once, apart from Save. The tabs are one form whose
 * submit (Save Changes, or Enter in a field) saves. `save` sends what the dialog holds (`SaveSettings`): one that
 * succeeds closes the dialog, one that is refused leaves it open with what was
 * typed and shows the reason. Every value the dialog prints is escaped. A page
 * without the dialog shows nothing.
 */
export class SettingsDialog {
  /** @type {ReadonlyArray<{id: string, label: string}>} */
  static #TABS = Object.freeze([
    ['ai', 'AI Provider'], ['aiaccess', 'AI Access'], ['appearance', 'Appearance'], ['editor', 'Editor'],
    ['diagrams', 'Diagrams'], ['logs', 'Logs'], ['spelling', 'Spelling'], ['ink', 'Notebooks'], ['chats', 'Chats'],
  ].map(([id, label]) => Object.freeze({ id, label })))

  /** @type {ReadonlyArray<[string, string]>} */
  static #CLIS = Object.freeze([['claude', 'Claude'], ['agy', 'AntiGravity'], ['copilot', 'Copilot']])

  /** @type {ReadonlyArray<[string, string]>} */
  static #THEMES = Object.freeze([
    ['sublime', 'Sublime'], ['tokyonight', 'Tokyo Night'], ['nord', 'Nord'], ['solarized', 'Solarized Dark'],
    ['vscode', 'VS Code Dark+'], ['darcula', 'IntelliJ Darcula'], ['onedark', 'One Dark'], ['monokai', 'Monokai Pro'],
    ['gruvbox', 'Gruvbox Dark'], ['catppuccin', 'Catppuccin Macchiato'], ['stardust', 'Stardust (Neon)'],
    ['emerald', 'Emerald City'], ['synthwave', "SynthWave '84"],
  ])

  /** @type {ReadonlyArray<{group: string, fonts: ReadonlyArray<[string, string]>}>} */
  static #FONTS = Object.freeze([
    { group: 'Monospace', fonts: Object.freeze([
      ['"JetBrains Mono", monospace', 'JetBrains Mono'], ['"Cascadia Code", monospace', 'Cascadia Code'],
      ['"Fira Code", monospace', 'Fira Code'], ['"Source Code Pro", monospace', 'Source Code Pro'],
      ['"IBM Plex Mono", monospace', 'IBM Plex Mono'], ['"Inconsolata", monospace', 'Inconsolata'],
      ['ui-monospace, monospace', 'System Mono'],
    ]) },
    { group: 'Sans', fonts: Object.freeze([
      ['"Inter", ui-sans-serif, system-ui, sans-serif', 'Inter'],
      ['"IBM Plex Sans", ui-sans-serif, system-ui, sans-serif', 'IBM Plex Sans'],
      ['"Source Sans 3", ui-sans-serif, system-ui, sans-serif', 'Source Sans 3'],
      ['ui-sans-serif, system-ui, sans-serif', 'System UI'],
    ]) },
    { group: 'Serif', fonts: Object.freeze([
      ['"IBM Plex Serif", ui-serif, serif', 'IBM Plex Serif'], ['"Source Serif Pro", ui-serif, serif', 'Source Serif Pro'],
      ['"Merriweather", ui-serif, serif', 'Merriweather'],
    ]) },
  ].map((g) => Object.freeze(/** @type {any} */ (g))))

  /**
   * The text-size stops, in the closed set Go's LookAndFeel validation accepts;
   * an unset scale rests on 1.0 without choosing it.
   * @type {ReadonlyArray<string>}
   */
  static #SCALES = Object.freeze(['0.85', '0.9', '1.0', '1.1', '1.25', '1.5', '1.75', '2.0'])
  static #SCALE_REST = 2

  /** Each typography field, the `--theme-*` property it previews and the unit it is written with.
   *  @type {Readonly<Record<string, readonly [string, string]>>} */
  static #PREVIEW = Object.freeze({
    'lookAndFeel.editor_font': Object.freeze(['--theme-editorFont', '']),
    'lookAndFeel.mono_font': Object.freeze(['--theme-monoFont', '']),
    'lookAndFeel.ui_font': Object.freeze(['--theme-uiFont', '']),
    'lookAndFeel.editor_scale': Object.freeze(['--theme-editorScale', '']),
    'lookAndFeel.editor_line_height': Object.freeze(['--theme-editorLineHeight', '']),
    'lookAndFeel.editor_measure': Object.freeze(['--theme-editorMeasure', 'ch']),
    'lookAndFeel.presentation_measure': Object.freeze(['--theme-presentationMeasure', 'ch']),
    'lookAndFeel.chat_measure': Object.freeze(['--theme-chatMeasure', 'ch']),
  })

  /** The built-in log parsers, shown read-only. @type {ReadonlyArray<[string, string]>} */
  static #BUILTIN_PARSERS = Object.freeze([
    ['Spring Boot', '^(\\d{4}-\\d{2}-\\d{2}[T\\s]\\d{2}:\\d{2}:\\d{2}(?:\\.\\d+)?(?:Z|[+-]\\d{2}:\\d{2})?)\\s+(\\w+)\\s+(.*?)\\s+---\\s+\\[(.*?)\\]\\s+(.*?)\\s+:\\s+(.*)$'],
    ['Home Assistant', '^(\\d{4}-\\d{2}-\\d{2}\\s\\d{2}:\\d{2}:\\d{2}\\.\\d{3})\\s+([A-Z]+)\\s+\\((.*?)\\)\\s+\\[(.*?)\\]\\s+(.*)$'],
  ])

  /** The constraint field's placeholder for each tool type. @type {Readonly<Record<string, string>>} */
  static #CONSTRAINT_HINT = Object.freeze({
    file: 'Scoped to your granted directories (above)',
    network: 'domains, e.g. api.example.com, docs.rs',
    other: 'specifier passed to the CLI verbatim',
  })

  static #TRASH = '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M3 6h18M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2"></path></svg>'

  /** @type {Document|null} */ #doc
  /** @type {SettingsServices} */ #services
  /** @type {SettingsForm|null} the form as read when the dialog opened */ #form = null
  /** @type {string} */ #panel = ''
  /** @type {Set<string>} the `--theme-*` properties the preview has written */ #previewed = new Set()
  /** @type {(() => void)|null} stops hearing the ink */ #unhear = null
  /** @type {Element|null} the content element its listeners are on, which outlives each drawing */ #wired = null

  /**
   * @param {Document|null} doc the page the dialog is in; none shows nothing
   * @param {SettingsServices} services
   */
  constructor(doc, services) {
    this.#doc = doc
    this.#services = services
  }

  /** Reads the settings, draws the dialog and shows it. @returns {Promise<void>} settles once shown; never rejects */
  show() {
    return Promise.resolve()
      .then(() => this.#services.settings.Settings())
      .then((panel) => {
        const dialog = this.#dialog()
        const content = this.#doc?.getElementById('settings-dialog-content')
        if (!dialog || !content) return
        this.#form = panel.form
        this.#panel = SettingsDialog.#TABS.some((t) => t.id === panel.panel) ? panel.panel : 'ai'
        content.innerHTML = this.#draw(panel)
        this.#wire(content, dialog)
        if (!dialog.open) dialog.showModal()
        this.#paintScale(content)
      })
      .catch((err) => console.warn('[settings] the dialog was not shown', err))
  }

  /**
   * Saves what the dialog holds: closes it once the save has succeeded, and on
   * a refusal keeps it open with what was typed and says why.
   * @returns {Promise<boolean>} whether the save succeeded; never rejects
   */
  save() {
    const content = this.#doc?.getElementById('settings-dialog-content')
    if (!content || !this.#form) return Promise.resolve(false)
    const save = this.#read(content)
    const error = content.querySelector('.settings-dialog__error')
    if (error) error.textContent = ''
    return Promise.resolve()
      .then(() => this.#services.settings.SaveSettings(save))
      .then(() => { this.#dialog()?.close(); return true })
      .catch((err) => {
        if (error) error.textContent = 'Could not save: ' + SettingsDialog.#reason(err)
        return false
      })
  }

  /** @returns {HTMLDialogElement|null} */
  #dialog() { return /** @type {HTMLDialogElement|null} */ (this.#doc?.getElementById('settings-dialog') ?? null) }

  // ── reading what the dialog holds ─────────────────────────────────────────

  /** @param {Element} content @returns {SettingsSave} */
  #read(content) {
    const form = /** @type {any} */ (structuredClone(this.#form))
    content.querySelectorAll('[data-field]').forEach((el) => {
      const input = /** @type {HTMLInputElement} */ (el)
      SettingsDialog.#set(form, input.dataset.field || '', SettingsDialog.#value(input))
    })
    form.promptTimeouts = form.promptTimeouts.map((/** @type {any} */ p) => {
      const input = /** @type {HTMLInputElement|null} */ (content.querySelector('[data-prompt="' + CSS.escape(p.name) + '"]'))
      return { ...p, seconds: input ? SettingsDialog.#int(input.value) : p.seconds }
    })
    form.customLogParsers = SettingsDialog.#rows(content, 'parser', (r) => ({ name: r.name, pattern: r.pattern }))
    form.access = {
      ...form.access,
      directories: SettingsDialog.#rows(content, 'dir', (r) => r.path),
      tools: SettingsDialog.#rows(content, 'tool', (r) => ({ label: r.label, cliName: '', type: r.type, constraint: r.constraint })),
      servers: SettingsDialog.#rows(content, 'server', (r) => ({
        name: r.name, transport: r.transport, command: r.command, args: r.args, url: r.url, headers: r.headers,
      })),
    }
    const words = Array.from(content.querySelectorAll('[data-learned]'), (el) => /** @type {HTMLElement} */ (el).dataset.learned || '')
    return /** @type {SettingsSave} */ ({ form, learnedWords: words, panel: this.#panel })
  }

  /**
   * Every row of `kind` the dialog holds, each made from its cells by `make`.
   * @template T
   * @param {Element} content @param {string} kind @param {(cells: Record<string, string>) => T} make
   * @returns {T[]}
   */
  static #rows(content, kind, make) {
    return Array.from(content.querySelectorAll('[data-row="' + kind + '"]'), (row) => {
      /** @type {Record<string, string>} */
      const cells = {}
      row.querySelectorAll('[data-cell]').forEach((el) => {
        const input = /** @type {HTMLInputElement} */ (el)
        cells[input.dataset.cell || ''] = input.value
      })
      return make(cells)
    })
  }

  /** @param {HTMLInputElement} input @returns {string|number|boolean} */
  static #value(input) {
    const type = /** @type {FieldType} */ (input.dataset.type || 'text')
    if (type === 'bool') return input.checked
    if (type === 'int') return SettingsDialog.#int(input.value)
    return input.value.trim()
  }

  /** @param {string} raw @returns {number} the whole number typed, 0 for none */
  static #int(raw) {
    const n = parseInt(String(raw).trim(), 10)
    return Number.isFinite(n) ? n : 0
  }

  /** @param {any} obj @param {string} path dotted @param {unknown} value */
  static #set(obj, path, value) {
    const keys = path.split('.')
    const last = /** @type {string} */ (keys.pop())
    let at = obj
    for (const k of keys) at = at[k] ??= {}
    at[last] = value
  }


  /** @param {unknown} err @returns {string} */
  static #reason(err) {
    const message = err instanceof Error ? err.message : String(err ?? '')
    return message || 'the settings were refused'
  }

  // ── behaviour ─────────────────────────────────────────────────────────────

  /** @param {Element} content @param {HTMLDialogElement} dialog */
  #wire(content, dialog) {
    dialog.addEventListener('close', () => { this.#clearPreview(); this.#stopHearing() }, { once: true })
    this.#hearInk(content)
    this.#paintInk(content, '')
    if (this.#wired === content) return
    this.#wired = content
    content.addEventListener('click', (e) => {
      const target = /** @type {Element} */ (e.target)
      const button = /** @type {HTMLElement|null} */ (target.closest('[data-action]'))
      if (!button) return
      e.preventDefault()
      const action = button.dataset.action
      if (action === 'tab') this.#showTab(content, button.dataset.tab || 'ai')
      else if (action === 'subtab') SettingsDialog.#showSubtab(content, button.dataset.subtab || 'directories')
      else if (action === 'remove') button.closest('[data-row]')?.remove()
      else if (action === 'add') this.#add(content, button.dataset.add || '')
      else if (action === 'scale-reset') this.#setScale(content, '')
      else if (action === 'cancel') dialog.close()
      else if (action === 'ink-key') this.#inkAct(content, () => this.#services.notebooks.NewKey(), 'Could not make a new key: ')
    })
    content.addEventListener('submit', (e) => { e.preventDefault(); this.save() })
    content.addEventListener('change', (e) => this.#changed(content, /** @type {HTMLInputElement} */ (e.target), e.type))
    content.addEventListener('input', (e) => this.#changed(content, /** @type {HTMLInputElement} */ (e.target), e.type))
  }

  /** @param {Element} content @param {HTMLInputElement} el @param {string} type the event's type */
  #changed(content, el, type) {
    if (el.id === 'settings-ink-enabled') {
      if (type === 'change') this.#inkAct(content, () => this.#services.notebooks.SetSyncEnabled(el.checked), 'Could not switch Notebooks: ')
      return
    }
    if (el.id === 'settings-scale-slider') {
      this.#setScale(content, SettingsDialog.#SCALES[parseInt(el.value, 10)] || '1.0')
      return
    }
    if (el.dataset.cell === 'type') SettingsDialog.#paintConstraint(/** @type {Element} */ (el.closest('[data-row]')))
    if (el.dataset.cell === 'transport') SettingsDialog.#paintTransport(/** @type {Element} */ (el.closest('[data-row]')))
    const spec = SettingsDialog.#PREVIEW[el.dataset.field || '']
    if (spec) this.#preview(content, spec, el.value)
  }

  /** @param {Element} content @param {string} id */
  #showTab(content, id) {
    this.#panel = id
    content.querySelectorAll('[data-tab]').forEach((b) => {
      const on = /** @type {HTMLElement} */ (b).dataset.tab === id
      b.classList.toggle('is-active', on)
      b.setAttribute('aria-selected', String(on))
    })
    content.querySelectorAll('[data-panel]').forEach((p) => { /** @type {HTMLElement} */ (p).hidden = /** @type {HTMLElement} */ (p).dataset.panel !== id })
    Promise.resolve()
      .then(() => this.#services.workspace.ShowSettingsPanel(id))
      .catch((err) => console.error('[settings] could not remember the panel', err))
  }

  /** @param {Element} content @param {string} id */
  static #showSubtab(content, id) {
    content.querySelectorAll('[data-subtab]').forEach((b) => b.classList.toggle('is-active', /** @type {HTMLElement} */ (b).dataset.subtab === id))
    content.querySelectorAll('[data-subpanel]').forEach((p) => { /** @type {HTMLElement} */ (p).hidden = /** @type {HTMLElement} */ (p).dataset.subpanel !== id })
  }

  /** @param {Element} content @param {string} kind */
  #add(content, kind) {
    const list = content.querySelector('[data-list="' + kind + '"]')
    if (!list) return
    if (kind === 'parser') list.insertAdjacentHTML('beforeend', SettingsDialog.#parserRow({ name: '', pattern: '' }))
    else if (kind === 'tool') list.insertAdjacentHTML('beforeend', SettingsDialog.#toolRow({ label: '', cliName: '', type: 'file', constraint: '' }))
    else if (kind === 'server') list.insertAdjacentHTML('beforeend', SettingsDialog.#serverRow({ name: '', transport: 'stdio', command: '', args: '', url: '', headers: '' }))
    else if (kind === 'dir') {
      Promise.resolve()
        .then(() => this.#services.desktop.ChooseDirectory('Select a directory to grant'))
        .then((picked) => { if (picked) list.insertAdjacentHTML('beforeend', SettingsDialog.#dirRow(picked)) })
        .catch((err) => console.error('[settings] ChooseDirectory failed', err))
    }
  }

  /** @param {Element} row */
  static #paintConstraint(row) {
    const type = /** @type {HTMLSelectElement} */ (row.querySelector('[data-cell="type"]')).value
    const input = /** @type {HTMLInputElement} */ (row.querySelector('[data-cell="constraint"]'))
    if (type === 'file') input.value = ''
    input.readOnly = type === 'file'
    input.placeholder = SettingsDialog.#CONSTRAINT_HINT[type] || ''
  }

  /** @param {Element} row */
  static #paintTransport(row) {
    const stdio = /** @type {HTMLSelectElement} */ (row.querySelector('[data-cell="transport"]')).value === 'stdio'
    const local = /** @type {HTMLElement} */ (row.querySelector('.settings-dialog__stdio'))
    const remote = /** @type {HTMLElement} */ (row.querySelector('.settings-dialog__remote'))
    local.hidden = !stdio
    remote.hidden = stdio
  }

  /** @param {Element} content @param {string} scale "" follows the theme */
  #setScale(content, scale) {
    const hidden = /** @type {HTMLInputElement|null} */ (content.querySelector('[data-field="lookAndFeel.editor_scale"]'))
    if (!hidden) return
    hidden.value = scale
    this.#preview(content, SettingsDialog.#PREVIEW['lookAndFeel.editor_scale'], scale)
    this.#paintScale(content)
  }

  /** @param {Element} content */
  #paintScale(content) {
    const hidden = /** @type {HTMLInputElement|null} */ (content.querySelector('[data-field="lookAndFeel.editor_scale"]'))
    const slider = /** @type {HTMLInputElement|null} */ (content.querySelector('#settings-scale-slider'))
    const readout = /** @type {HTMLElement|null} */ (content.querySelector('.settings-dialog__scale-readout'))
    if (!hidden || !slider || !readout) return
    const v = hidden.value.trim()
    const idx = SettingsDialog.#SCALES.indexOf(v)
    slider.value = String(idx < 0 ? SettingsDialog.#SCALE_REST : idx)
    readout.textContent = idx < 0 ? 'Theme' : Math.round(parseFloat(v) * 100) + '%'
    readout.classList.toggle('is-theme', idx < 0)
    const box = /** @type {HTMLElement|null} */ (content.querySelector('.settings-dialog__preview'))
    box?.style.setProperty('--doc-size', 'calc(16px * ' + (v || '1') + ')')
  }

  /** @param {Element} content @param {readonly [string, string]} spec @param {string} raw */
  #preview(content, [prop, unit], raw) {
    const root = this.#doc?.documentElement
    if (!root) return
    const v = String(raw || '').trim()
    if (v === '') root.style.removeProperty(prop)
    else root.style.setProperty(prop, v + unit)
    this.#previewed.add(prop)
  }

  #clearPreview() {
    const root = this.#doc?.documentElement
    for (const prop of this.#previewed) root?.style.removeProperty(prop)
    this.#previewed.clear()
  }

  // ── the Notebooks tab's sync ─────────────────────────────────────────────

  /** @param {Element} content */
  #hearInk(content) {
    const doc = this.#doc
    if (!doc) return
    this.#stopHearing()
    /** @param {Event} e */
    const notebook = (e) => {
      if (/** @type {CustomEvent} */ (e).detail?.kind === ContainerKind.NotebookKind) this.#paintInk(content, '')
    }
    const ink = () => this.#paintInk(content, '')
    doc.addEventListener('sieve:invalidate-ink', ink)
    doc.addEventListener('sieve:container-updated', notebook)
    doc.addEventListener('sieve:container-deleted', notebook)
    this.#unhear = () => {
      doc.removeEventListener('sieve:invalidate-ink', ink)
      doc.removeEventListener('sieve:container-updated', notebook)
      doc.removeEventListener('sieve:container-deleted', notebook)
    }
  }

  #stopHearing() {
    if (this.#unhear) this.#unhear()
    this.#unhear = null
  }

  /**
   * Paints the sync status into the Notebooks tab, with `error` above it.
   * @param {Element} content @param {string} error "" for none @returns {Promise<void>}
   */
  #paintInk(content, error) {
    return Promise.resolve()
      .then(() => this.#services.notebooks.SyncStatus())
      .then((view) => {
        const box = content.querySelector('.settings-dialog__ink-status')
        if (box) box.innerHTML = SettingsDialog.#inkStatus(view, error)
      })
      .catch((err) => console.warn('[settings] the sync status was not read', err))
  }

  /**
   * Runs a sync action, then paints the status again, with `failed` and the
   * reason when it fails.
   * @param {Element} content @param {() => Promise<void>} act @param {string} failed
   * @returns {Promise<void>}
   */
  #inkAct(content, act, failed) {
    return Promise.resolve()
      .then(act)
      .then(() => '', (err) => failed + SettingsDialog.#reason(err))
      .then((error) => this.#paintInk(content, error))
  }

  /** The link's phase in words. @param {SyncView} v @returns {string} */
  static #linkText(v) {
    if (v.phase === LinkPhase.LinkConnected) return 'Connected to ' + v.companion
    if (v.phase === LinkPhase.LinkLooking) return 'Looking for a companion'
    return 'Off'
  }

  /** Why the unreadable notebooks need attention. @param {number} n @returns {string} */
  static #unreadableText(n) {
    return n === 1
      ? '1 notebook holds records this Sieve does not understand: a newer Sieve is needed to sync it. It is marked in the sidebar.'
      : n + ' notebooks hold records this Sieve does not understand: a newer Sieve is needed to sync them. They are marked in the sidebar.'
  }

  /**
   * A duration in whole milliseconds under a second, and in seconds to a tenth
   * from one up. @param {number} ms @returns {string}
   */
  static #duration(ms) {
    const whole = Math.round(ms)
    if (ms <= 0) return '0 ms'
    if (whole === 0) return 'under 1 ms'
    if (whole < 1000) return whole + ' ms'
    return (ms / 1000).toFixed(1) + ' s'
  }

  /** @param {SyncView} v @param {string} error @returns {string} */
  static #inkStatus(v, error) {
    const esc = SettingsDialog.#esc
    const label = (/** @type {string} */ s) => '<label class="settings-dialog__label">' + s + '</label>'
    const row = (/** @type {string} */ k, /** @type {string} */ val) => val !== '' ? '<span class="is-dim">' + k + '</span><span>' + esc(val) + '</span>' : ''
    let html = '<div class="settings-dialog__check settings-dialog__field"><input type="checkbox" id="settings-ink-enabled"' + (v.enabled ? ' checked' : '') +
      '><label for="settings-ink-enabled">Sync notebooks from SieveInk on a Boox</label></div>'
    if (error) html += '<p class="settings-dialog__field settings-dialog__alarm" data-ink="error">' + esc(error) + '</p>'
    if (v.unreadable) html += '<div class="settings-dialog__field">' + label('Needs Attention') + '<p class="settings-dialog__alarm">' + esc(SettingsDialog.#unreadableText(v.unreadable)) + '</p></div>'
    if (v.enabled) {
      const s = v.session
      html += '<div class="settings-dialog__field">' + label('Pairing Key') +
        '<div class="settings-dialog__line"><span class="settings-dialog__key" data-ink="key">' + esc(v.key) + '</span>' +
        '<button type="button" class="settings-dialog__button" data-action="ink-key">New key</button></div>' +
        '<p class="settings-dialog__hint">Type this key into SieveInk under Pair new. This Sieve is named ' + esc(v.sieveId) + ' there.</p>' +
        '<p class="settings-dialog__hint">A new key unpairs every tablet: each one must be paired again with the new key.</p></div>' +
        '<div class="settings-dialog__field">' + label('Link') +
        (v.supported
          ? '<p class="settings-dialog__plain" data-ink="link">' + esc(SettingsDialog.#linkText(v)) + '</p>' + (v.problem ? '<p class="settings-dialog__alarm">' + esc(v.problem) + '</p>' : '')
          : '<p class="settings-dialog__plain is-dim" data-ink="link">Bluetooth ink is not supported on this computer.</p>') + '</div>' +
        '<div class="settings-dialog__field">' + label('Last Session') +
        (s
          ? '<div class="settings-dialog__session">' + row('Companion', s.companion) + row('Time to connect', SettingsDialog.#duration(s.connectMs)) +
            row('Records caught up', String(s.records)) + row('Received', (s.bytes / 1000).toFixed(1) + ' kB') +
            row('Catch-up took', SettingsDialog.#duration(s.catchUpMs)) + row('Throughput', s.kbps > 0 ? s.kbps.toFixed(1) + ' kB/s' : '') + '</div>'
          : '<p class="settings-dialog__plain is-dim">No session yet.</p>') + '</div>'
    }
    const companions = (v.companions || []).map((c) => '<div class="settings-dialog__companion"><span class="settings-dialog__grow">' + esc(c.name) +
      '</span><span class="is-dim">' + (c.notebooks === 1 ? '1 notebook' : c.notebooks + ' notebooks') + '</span></div>').join('')
    return html + '<div class="settings-dialog__field">' + label('Companions') + '<div class="settings-dialog__rows" data-ink="companions">' +
      (companions || '<p class="settings-dialog__plain is-dim">No notebooks have come from a companion yet.</p>') + '</div></div>'
  }

  // ── drawing ───────────────────────────────────────────────────────────────

  /** @param {SettingsPanel} panel @returns {string} */
  #draw(panel) {
    const f = panel.form
    const tabs = SettingsDialog.#TABS.map((t) => '<button type="button" role="tab" aria-selected="' + (t.id === this.#panel) + '" class="settings-dialog__tab' +
      (t.id === this.#panel ? ' is-active' : '') + '" data-action="tab" data-tab="' + t.id + '"' +
      (t.id === this.#panel ? ' autofocus' : '') + '>' + SettingsDialog.#esc(t.label) + '</button>').join('')
    /** @type {Record<string, string>} */
    const panels = {
      ai: SettingsDialog.#ai(f), aiaccess: SettingsDialog.#access(f), appearance: SettingsDialog.#appearance(f),
      editor: SettingsDialog.#editor(f), diagrams: SettingsDialog.#diagrams(f), logs: SettingsDialog.#logs(f),
      spelling: SettingsDialog.#spelling(panel.learnedWords || []), ink: SettingsDialog.#ink(f), chats: SettingsDialog.#chats(f),
    }
    const body = SettingsDialog.#TABS.map((t) => '<section class="settings-dialog__panel" data-panel="' + t.id + '"' +
      (t.id === this.#panel ? '' : ' hidden') + '>' + panels[t.id] + '</section>').join('')
    return '<div class="settings-container settings-dialog">' +
      '<nav class="settings-dialog__tabs" role="tablist"><h2 class="settings-dialog__title">Settings</h2>' + tabs + '</nav>' +
      '<form class="settings-dialog__main" novalidate><div class="settings-dialog__scroll">' + body + '</div>' +
      '<div class="settings-dialog__footer"><span class="settings-dialog__error" role="alert"></span>' +
      '<button type="button" class="settings-dialog__cancel" data-action="cancel">Cancel</button>' +
      '<button type="submit" class="settings-dialog__save">Save Changes</button></div></form></div>'
  }

  /** @param {SettingsForm} f @returns {string} */
  static #ai(f) {
    const S = SettingsDialog
    const timeouts = (f.promptTimeouts || []).map((p) => '<div class="settings-dialog__line">' +
      '<label for="settings-prompt-' + S.#esc(p.name) + '" class="settings-dialog__grow settings-dialog__op">' + S.#esc(p.displayName) + '</label>' +
      '<input type="number" min="1" class="settings-dialog__narrow" id="settings-prompt-' + S.#esc(p.name) + '" data-prompt="' + S.#esc(p.name) +
      '" placeholder="' + f.cliTimeoutLong + 's" value="' + (p.seconds > 0 ? p.seconds : '') + '"></div>').join('')
    return S.#heading('AI Configuration') +
      S.#field('AI Provider (CLI)', S.#select('cli', S.#CLIS, f.cli)) +
      S.#field('Custom CLI Path (Optional)', S.#text('cliPath', f.cliPath, '/absolute/path/to/wrapper.sh', true),
        "Absolute path to a script/binary invoked instead of the provider's default command. Arguments for the selected provider are passed through unchanged.") +
      S.#field('Model Override (Optional)', S.#text('model', f.model, 'e.g. claude-3-5-sonnet')) +
      S.#field('AI Timeout (seconds)', S.#number('cliTimeoutLong', f.cliTimeoutLong, 'min="1"'),
        'Global default time allowed for each AI call before it is cancelled.') +
      '<div class="settings-dialog__field"><label class="settings-dialog__label">Per-Operation Timeout Overrides</label>' +
      '<p class="settings-dialog__hint">Leave blank to use the global default (' + f.cliTimeoutLong + 's).</p>' +
      '<div class="settings-dialog__rows">' + timeouts + '</div></div>'
  }

  /** @param {SettingsForm} f @returns {string} */
  static #access(f) {
    const S = SettingsDialog
    const a = f.access
    const locked = '<span class="settings-dialog__pill">locked</span>'
    const baseline = (/** @type {string} */ label, /** @type {string} */ extra) => '<div class="settings-dialog__line is-locked">' +
      '<input type="text" value="' + S.#esc(label) + '" disabled class="settings-dialog__grow">' + extra + locked + '</div>'
    const tag = (/** @type {string} */ s, /** @type {string} */ cls) => s ? '<span class="settings-dialog__tag ' + cls + '">' + S.#esc(s) + '</span>' : ''
    const subtab = (/** @type {string} */ id, /** @type {string} */ label) => '<button type="button" class="settings-dialog__subtab' +
      (id === 'directories' ? ' is-active' : '') + '" data-action="subtab" data-subtab="' + id + '">' + label + '</button>'
    const add = (/** @type {string} */ kind, /** @type {string} */ label) => '<button type="button" class="settings-dialog__add" data-action="add" data-add="' + kind + '">' + label + '</button>'
    return S.#heading('AI Access') +
      '<p class="settings-dialog__intro">Controls what an AI CLI invocation is permitted to read, write, or call. Sieve grants a minimal baseline (locked, shown greyed-out below); anything you add here is a standing grant applied to <strong>every</strong> AI action, not just the one you\'re thinking of when you add it. Named tools follow the <strong>active CLI</strong> (' + S.#esc(f.cli) + '); a grant that a different CLI can\'t express is simply omitted from that call.</p>' +
      '<div class="settings-dialog__subtabs">' + subtab('directories', 'Directories') + subtab('tools', 'Tools') + subtab('mcp', 'MCP Servers') + '</div>' +
      '<div data-subpanel="directories">' +
      '<div class="settings-dialog__rows">' + (a.baselineDirectories || []).map((d) => baseline(d, '')).join('') + '</div>' +
      '<div class="settings-dialog__rows" data-list="dir">' + (a.directories || []).map((d) => S.#dirRow(d)).join('') + '</div>' +
      add('dir', '+ Add Directory…') + '</div>' +
      '<div data-subpanel="tools" hidden>' +
      '<div class="settings-dialog__rows">' + (a.baselineTools || []).map((t) => baseline(t.label, tag(t.cliName, 'is-mono') + tag(t.type, ''))).join('') + '</div>' +
      '<div class="settings-dialog__rows" data-list="tool">' + (a.tools || []).map((t) => S.#toolRow(t)).join('') + '</div>' +
      add('tool', '+ Add Tool') +
      '<p class="settings-dialog__hint"><strong>file</strong> tools auto-scope to the directories granted above — you never type a path. <strong>network</strong> tools take a domain list (empty = unrestricted). <strong>other</strong> tools pass their constraint to the CLI verbatim and are not confined by Sieve.</p>' +
      '<p class="settings-dialog__hint is-warning">Warning: granting a write tool (a <em>file</em> tool named <code>Edit</code> on claude) applies to every AI action Sieve performs — including background actions like web-clip on untrusted pages. Only add write access if you understand that trade-off.</p>' +
      '</div>' +
      '<div data-subpanel="mcp" hidden>' +
      (f.cli === 'agy' ? '<p class="settings-dialog__hint is-note">MCP servers are not available on agy — it has no per-call MCP inject mechanism. (Directory grants still apply.)</p>' : '') +
      '<div class="settings-dialog__rows">' + (a.baselineServers || []).map((s) => baseline(s.name + (s.builtin ? ' (built-in)' : ''), '')).join('') + '</div>' +
      '<div class="settings-dialog__rows" data-list="server">' + (a.servers || []).map((s) => S.#serverRow(s)).join('') + '</div>' +
      add('server', '+ Add MCP Server') + '</div>'
  }

  /** @param {string} path @returns {string} */
  static #dirRow(path) {
    return '<div class="settings-dialog__line" data-row="dir">' +
      '<input type="text" data-cell="path" class="settings-dialog__grow is-mono" value="' + SettingsDialog.#esc(path) + '" placeholder="/absolute/path/to/directory">' +
      SettingsDialog.#remove('Remove directory grant') + '</div>'
  }

  /** @param {ToolRow} t @returns {string} */
  static #toolRow(t) {
    const S = SettingsDialog
    const type = t.type || 'file'
    const options = ['file', 'network', 'other'].map((o) => '<option value="' + o + '"' + (o === type ? ' selected' : '') + '>' + o + '</option>').join('')
    return '<div class="settings-dialog__line" data-row="tool">' +
      '<input type="text" data-cell="label" class="settings-dialog__grow" value="' + S.#esc(t.label) + '" placeholder="Tool name (e.g. Edit, Bash)">' +
      '<select data-cell="type">' + options + '</select>' +
      '<input type="text" data-cell="constraint" class="settings-dialog__grow2 is-mono" value="' + S.#esc(t.constraint) + '" placeholder="' +
      S.#esc(S.#CONSTRAINT_HINT[type] || '') + '"' + (type === 'file' ? ' readonly' : '') + '>' +
      S.#remove('Remove tool grant') + '</div>'
  }

  /** @param {ServerRow} s @returns {string} */
  static #serverRow(s) {
    const S = SettingsDialog
    const transport = s.transport || 'stdio'
    const options = ['stdio', 'http', 'sse'].map((o) => '<option value="' + o + '"' + (o === transport ? ' selected' : '') + '>' + o + '</option>').join('')
    const cell = (/** @type {string} */ name, /** @type {string} */ value, /** @type {string} */ hint) =>
      '<input type="text" data-cell="' + name + '" class="settings-dialog__grow is-mono" value="' + S.#esc(value) + '" placeholder="' + S.#esc(hint) + '">'
    return '<div class="settings-dialog__server" data-row="server">' +
      '<div class="settings-dialog__line"><input type="text" data-cell="name" class="settings-dialog__grow" value="' + S.#esc(s.name) + '" placeholder="Name">' +
      '<select data-cell="transport">' + options + '</select>' + S.#remove('Remove MCP server') + '</div>' +
      '<div class="settings-dialog__line settings-dialog__stdio"' + (transport === 'stdio' ? '' : ' hidden') + '>' +
      cell('command', s.command, 'Command (e.g. npx)') + cell('args', s.args, 'args (space-separated)') + '</div>' +
      '<div class="settings-dialog__line settings-dialog__remote"' + (transport === 'stdio' ? ' hidden' : '') + '>' +
      cell('url', s.url, 'https://host/mcp') + cell('headers', s.headers, 'Key=Value,Key2=Value2') + '</div></div>'
  }

  /** @param {SettingsForm} f @returns {string} */
  static #appearance(f) {
    const S = SettingsDialog
    const lf = /** @type {Record<string, string|undefined>} */ (/** @type {unknown} */ (f.lookAndFeel || {}))
    const width = (/** @type {string} */ key, /** @type {string} */ label, /** @type {string} */ hint, /** @type {string} */ help) =>
      '<div><label class="settings-dialog__label">' + label + '</label>' +
      '<input type="number" min="48" max="140" step="1" data-field="lookAndFeel.' + key + '" placeholder="' + hint + '" value="' + S.#esc(lf[key] || '') + '">' +
      '<p class="settings-dialog__hint">' + help + '</p></div>'
    const ticks = S.#SCALES.map((_, i) => '<span class="settings-dialog__tick' + (i === S.#SCALE_REST ? ' is-rest' : '') + '"></span>').join('')
    return S.#heading('Appearance') +
      S.#field('Theme', S.#select('theme', S.#THEMES, f.theme)) +
      '<h3 class="settings-dialog__heading is-sub">Typography</h3>' +
      '<p class="settings-dialog__hint">Overrides the active theme\'s fonts and sizing. Leave a field on "Use theme default" (or blank) to let the theme decide.</p>' +
      '<div class="settings-dialog__typography"><div>' +
      S.#field('Prose font', S.#fontSelect('lookAndFeel.editor_font', lf.editor_font || '')) +
      S.#field('Code font', S.#fontSelect('lookAndFeel.mono_font', lf.mono_font || '')) +
      S.#field('Interface font', S.#fontSelect('lookAndFeel.ui_font', lf.ui_font || '')) +
      '<div class="settings-dialog__field"><label class="settings-dialog__label" for="settings-scale-slider">Text size</label>' +
      '<input type="hidden" data-field="lookAndFeel.editor_scale" value="' + S.#esc(lf.editor_scale || '') + '">' +
      '<div class="settings-dialog__scale"><span aria-hidden="true" class="settings-dialog__glyph">A</span>' +
      '<div class="settings-dialog__grow"><input type="range" id="settings-scale-slider" min="0" max="' + (S.#SCALES.length - 1) + '" step="1">' +
      '<div aria-hidden="true" class="settings-dialog__ticks">' + ticks + '</div></div>' +
      '<span aria-hidden="true" class="settings-dialog__glyph is-big">A</span><span class="settings-dialog__scale-readout"></span></div>' +
      '<p class="settings-dialog__hint">Scales the whole document proportionally, like zoom — not just one font. Also steppable via View ▸ Increase/Decrease/Reset Editor Font. ' +
      '<button type="button" class="settings-dialog__link" data-action="scale-reset">Use theme default</button></p></div>' +
      '<div class="settings-dialog__quad">' +
      '<div><label class="settings-dialog__label">Line height</label>' +
      '<input type="number" min="1.2" max="2.4" step="0.05" data-field="lookAndFeel.editor_line_height" placeholder="1.75" value="' + S.#esc(lf.editor_line_height || '') + '">' +
      '<p class="settings-dialog__hint">1.2-2.4. Blank = theme (1.75).</p></div>' +
      width('editor_measure', 'Line width', 'Full width', '48-140 chars. Blank = full width.') +
      width('presentation_measure', 'Presentation width', '72', '48-140 chars. Blank = 72.') +
      width('chat_measure', 'Chat width', '100', '48-140 chars. Blank = 100.') +
      '</div></div>' +
      '<div class="settings-dialog__sticky"><label class="settings-dialog__label">Preview</label>' +
      '<div class="settings-dialog__preview"><p class="settings-dialog__preview-prose">The quick brown fox jumps over the lazy dog. Pack my box with five dozen liquor jugs.</p>' +
      '<code class="settings-dialog__preview-code">const answer = 42 // Il1 O0\nif (x &lt;= y) return "ok";</code></div>' +
      '<p class="settings-dialog__hint">Updates as you choose. Save to apply.</p></div></div>'
  }

  /** @param {SettingsForm} f @returns {string} */
  static #editor(f) {
    const S = SettingsDialog
    return S.#heading('Editor & History') +
      S.#field('Autosave Delay (seconds)', S.#number('autosaveDebounce', f.autosaveDebounce, '')) +
      S.#field('Max History Versions', S.#number('maxHistoryVersions', f.maxHistoryVersions, '')) +
      S.#field('Max Attachment Size (MB)', S.#number('maxAttachmentMB', f.maxAttachmentMB, 'min="1"'),
        "The largest file an attachment block will hold. Attaching uses roughly three times the file's size in memory, so raise this against what your machine can spare. Past about 50MB the round trip itself is the wrong mechanism.") +
      S.#checkbox('debug', 'settings-debug', f.debug, 'Enable Debug Mode')
  }

  /** @param {SettingsForm} f @returns {string} */
  static #diagrams(f) {
    const S = SettingsDialog
    const d = f.diagram || {}
    return S.#heading('Diagrams') +
      S.#field('PlantUML Server URL', S.#text('diagram.plantuml_server', d.plantuml_server || '', 'https://www.plantuml.com/plantuml', true),
        'Diagram source is sent to this server for rendering.') +
      S.#field('Default Diagram Language', S.#select('diagram.default_type', [['mermaid', 'Mermaid'], ['plantuml', 'PlantUML']], d.default_type || ''))
  }

  /** @param {SettingsForm} f @returns {string} */
  static #logs(f) {
    const S = SettingsDialog
    const builtin = S.#BUILTIN_PARSERS.map(([name, pattern]) => '<div class="settings-dialog__line is-locked">' +
      '<input type="text" disabled class="settings-dialog__grow" value="' + S.#esc(name) + '">' +
      '<input type="text" disabled class="settings-dialog__grow3 is-mono" value="' + S.#esc(pattern) + '"></div>').join('') +
      '<div class="settings-dialog__line is-locked"><input type="text" disabled class="settings-dialog__grow" value="Smarter Fallback">' +
      '<input type="text" disabled class="settings-dialog__grow3 is-prose" value="Automatically extracts and isolates timestamps, thread names, class names, and log levels using heuristics"></div>'
    return S.#heading('Custom Log Parsers') +
      '<div class="settings-dialog__box"><strong>Regex Group Mapping</strong><br>Sieve uses <a href="https://pkg.go.dev/regexp/syntax" target="_blank">named capture groups</a> to extract specific columns from your log lines. Your regex can extract data into any of the following named groups:<br><br>' +
      '<code>(?P&lt;date&gt;...)</code>, <code>(?P&lt;level&gt;...)</code>, <code>(?P&lt;thread&gt;...)</code>, <code>(?P&lt;logger&gt;...)</code>, <code>(?P&lt;message&gt;...)</code></div>' +
      '<div class="settings-dialog__rows" data-list="parser">' + (f.customLogParsers || []).map((p) => S.#parserRow(p)).join('') + '</div>' +
      '<button type="button" class="settings-dialog__add" data-action="add" data-add="parser">+ Add Regex Parser</button>' +
      '<h4 class="settings-dialog__label is-section">Built-in Parsers (Read-only)</h4><div class="settings-dialog__rows">' + builtin + '</div>'
  }

  /** @param {{name: string, pattern: string}} p @returns {string} */
  static #parserRow(p) {
    const S = SettingsDialog
    return '<div class="settings-dialog__line" data-row="parser">' +
      '<input type="text" data-cell="name" class="settings-dialog__grow" value="' + S.#esc(p.name) + '" placeholder="Name (e.g., Nginx)">' +
      '<input type="text" data-cell="pattern" class="settings-dialog__grow3 is-mono" value="' + S.#esc(p.pattern) + '" placeholder="Regex ^(?P&lt;date&gt;...)">' +
      S.#remove('Delete Parser') + '</div>'
  }

  /** @param {string[]} words @returns {string} */
  static #spelling(words) {
    const S = SettingsDialog
    const rows = words.length
      ? words.map((w) => '<div class="settings-dialog__line" data-row="learned" data-learned="' + S.#esc(w) + '">' +
        '<span class="settings-dialog__word">' + S.#esc(w) + '</span>' + S.#remove('Remove from dictionary') + '</div>').join('')
      : '<p class="settings-dialog__hint is-empty">No learned words.</p>'
    return S.#heading('Spelling') + '<label class="settings-dialog__label">Learned Words</label>' +
      '<p class="settings-dialog__hint">Words added to the dictionary. Remove one and save, and it is flagged again wherever it is misspelled.</p>' +
      '<div class="settings-dialog__rows">' + rows + '</div>'
  }

  /** @param {SettingsForm} f @returns {string} */
  static #ink(f) {
    const S = SettingsDialog
    return S.#heading('Notebooks') + '<div class="settings-dialog__ink-status"></div>' +
      '<h4 class="settings-dialog__options">Options</h4>' +
      S.#field('A notebook settles after (seconds)', S.#number('inkSettleSeconds', f.inkSettleSeconds, 'min="1"'),
        'Once a notebook has gone this long with nothing written in it, the AI names and summarises it again. Blank is five minutes.') +
      S.#checkbox('inkAutoTranscribe', 'settings-ink-transcribe', f.inkAutoTranscribe, 'Transcribe pages automatically') +
      '<p class="settings-dialog__hint">When a notebook settles, each page written on since it was last transcribed is transcribed, one AI call a page. A page you stay on for a few seconds is transcribed too, if it has none or it is out of date. A page whose transcript failed waits until you write on it or ask.</p>'
  }

  /** @param {SettingsForm} f @returns {string} */
  static #chats(f) {
    return SettingsDialog.#heading('Chats') +
      SettingsDialog.#field('Name a chat again after (seconds)', SettingsDialog.#number('chatSettleSeconds', f.chatSettleSeconds, 'min="1"'),
        'A chat is named and summarised by the AI after its first answer, and again once it has grown and then gone this long with no question asked and no answer being written. Blank is five minutes.')
  }

  // ── controls ──────────────────────────────────────────────────────────────

  /** @param {string} title @returns {string} */
  static #heading(title) { return '<h3 class="settings-dialog__heading">' + SettingsDialog.#esc(title) + '</h3>' }

  /** @param {string} label @param {string} control @param {string} [hint] @returns {string} */
  static #field(label, control, hint) {
    const field = control.match(/data-field="([^"]+)"/)
    const forId = field ? ' for="' + SettingsDialog.#idFor(field[1]) + '"' : ''
    return '<div class="settings-dialog__field"><label class="settings-dialog__label"' + forId + '>' + SettingsDialog.#esc(label) + '</label>' + control +
      (hint ? '<p class="settings-dialog__hint">' + SettingsDialog.#esc(hint) + '</p>' : '') + '</div>'
  }

  /** @param {string} field @param {string} value @param {string} placeholder @param {boolean} [mono] @returns {string} */
  static #text(field, value, placeholder, mono = false) {
    return '<input type="text" id="' + SettingsDialog.#idFor(field) + '" data-field="' + field + '"' + (mono ? ' class="is-mono"' : '') + ' value="' + SettingsDialog.#esc(value) +
      '" placeholder="' + SettingsDialog.#esc(placeholder) + '">'
  }

  /** @param {string} field @param {number} value @param {string} attrs @returns {string} */
  static #number(field, value, attrs) {
    return '<input type="number" id="' + SettingsDialog.#idFor(field) + '" data-field="' + field + '" data-type="int" ' + attrs + ' value="' + (Number(value) || 0) + '">'
  }

  /** @param {string} field @param {string} id @param {boolean} checked @param {string} label @returns {string} */
  static #checkbox(field, id, checked, label) {
    return '<div class="settings-dialog__check"><input type="checkbox" id="' + id + '" data-field="' + field + '" data-type="bool"' +
      (checked ? ' checked' : '') + '><label for="' + id + '">' + SettingsDialog.#esc(label) + '</label></div>'
  }

  /** @param {string} field @param {ReadonlyArray<[string, string]>} options @param {string} value @returns {string} */
  static #select(field, options, value) {
    return '<select id="' + SettingsDialog.#idFor(field) + '" data-field="' + field + '">' + options.map(([v, label]) => SettingsDialog.#option(v, label, value)).join('') + '</select>'
  }

  /** @param {string} field @param {string} value @returns {string} */
  static #fontSelect(field, value) {
    const S = SettingsDialog
    return '<select id="' + S.#idFor(field) + '" data-field="' + field + '">' + S.#option('', 'Use theme default', value) +
      S.#FONTS.map((g) => '<optgroup label="' + g.group + '">' +
        g.fonts.map(([v, label]) => S.#option(v, label, value, 'font-family: ' + v)).join('') + '</optgroup>').join('') + '</select>'
  }

  /** @param {string} v @param {string} label @param {string} chosen @param {string} [style] @returns {string} */
  static #option(v, label, chosen, style) {
    const esc = SettingsDialog.#esc
    return '<option value="' + esc(v) + '"' + (style ? ' style="' + esc(style) + '"' : '') + (v === chosen ? ' selected' : '') + '>' + esc(label) + '</option>'
  }

  /** @param {string} field a dotted form path @returns {string} the id of the control that edits it */
  static #idFor(field) { return 'settings-' + field.replace(/[^A-Za-z0-9]/g, '-') }

  /** @param {string} title @returns {string} */
  static #remove(title) {
    return '<button type="button" class="settings-dialog__remove" data-action="remove" title="' + SettingsDialog.#esc(title) + '">' + SettingsDialog.#TRASH + '</button>'
  }

  /** @param {unknown} s @returns {string} */
  static #esc(s) {
    return String(s ?? '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')
  }
}
