// @ts-check
import { describe, it, expect, afterEach, vi } from 'vitest'
import { SettingsDialog } from '../src/static/shell/settings-dialog.js'
import { LinkPhase } from '../src/static/generated/bindings/sieve/sieve/ink/models.js'

/** A settings read with one of everything the dialog draws. */
function panelRead() {
  return {
    panel: 'editor',
    learnedWords: ['kubectl', 'Sieve <b>'],
    form: {
      cli: 'claude', cliPath: '', model: '', theme: 'nord', debug: false,
      diagram: { plantuml_server: 'https://plantuml.example', default_type: 'mermaid' },
      lookAndFeel: { editor_measure: '72', editor_scale: '1.25' },
      autosaveDebounce: 2, maxHistoryVersions: 50, maxAttachmentMB: 25, cliTimeoutLong: 60,
      chatSettleSeconds: 300, inkSettleSeconds: 300, inkAutoTranscribe: true,
      promptTimeouts: [{ name: 'note-meta', displayName: 'Note metadata', seconds: 0 }],
      customLogParsers: [{ name: 'Nginx', pattern: '^(?P<date>\\S+)' }],
      access: {
        baselineTools: [{ label: 'Read', cliName: 'Read', type: 'file', constraint: '' }],
        baselineDirectories: ['/library'], baselineServers: [{ name: 'sieve', builtin: true }, { name: 'docs', builtin: false }],
        tools: [{ label: 'WebFetch', cliName: 'WebFetch', type: 'network', constraint: 'docs.rs' }],
        directories: ['/home/me/src'],
        servers: [{ name: 'fs', transport: 'stdio', command: 'npx', args: 'fs-server /tmp', url: '', headers: '' }],
      },
    },
  }
}

/** What the notebooks' sync says; a test changes it to see it painted again. */
let sync = syncView(LinkPhase.LinkConnected, 'Boox <Note>')

/** @param {string} phase @param {string} companion */
function syncView(phase, companion = '') {
  return { enabled: true, supported: true, key: 'ABCD EFGH', sieveId: 'desk', phase, companion, problem: '', unreadable: 0,
    session: { companion: '', connectMs: 1000, records: 0, bytes: 12000, catchUpMs: 2000, kbps: 0 },
    companions: [{ name: 'Boox', notebooks: 1 }] }
}

/** The settings dialog in an otherwise empty page, over bound services that answer `read` and save by `save`. */
function rig(save = () => Promise.resolve()) {
  document.body.innerHTML = '<dialog id="settings-dialog"><div id="settings-dialog-content"></div></dialog>'
  const dialog = /** @type {any} */ (document.getElementById('settings-dialog'))
  dialog.showModal = vi.fn(() => { dialog.open = true })
  dialog.close = vi.fn(() => { dialog.open = false; dialog.dispatchEvent(new Event('close')) })
  const services = {
    settings: { Settings: vi.fn(() => Promise.resolve(/** @type {any} */ (panelRead()))), SaveSettings: vi.fn(save) },
    workspace: { ShowSettingsPanel: vi.fn(() => Promise.resolve()) },
    notebooks: {
      SyncStatus: vi.fn(() => Promise.resolve(/** @type {any} */ (sync))),
      SetSyncEnabled: vi.fn(() => Promise.resolve()),
      NewKey: vi.fn(() => Promise.reject(new Error('the key store is read-only'))),
    },
    desktop: { ChooseDirectory: vi.fn(() => Promise.resolve('/picked')) },
  }
  return { dialog, services, settings: new SettingsDialog(document, services) }
}

const content = () => /** @type {HTMLElement} */ (document.getElementById('settings-dialog-content'))
/** @param {string} sel @returns {HTMLInputElement} */
const input = (sel) => /** @type {HTMLInputElement} */ (content().querySelector(sel))
/** @param {string} sel */
const click = (sel) => /** @type {HTMLElement} */ (content().querySelector(sel)).click()
/** @param {HTMLElement} el @param {string} value */
function type(el, value) {
  /** @type {HTMLInputElement} */ (el).value = value
  el.dispatchEvent(new Event('input', { bubbles: true }))
  el.dispatchEvent(new Event('change', { bubbles: true }))
}

describe('SettingsDialog — the settings dialog, drawn by the page and saved by one bound call', () => {
  afterEach(() => { vi.restoreAllMocks(); document.body.innerHTML = ''; document.documentElement.removeAttribute('style') })

  it('opens modal on the remembered tab, every field drawn from the read and every value escaped', async () => {
    const { dialog, settings } = rig()
    await settings.show()
    expect(dialog.showModal).toHaveBeenCalledTimes(1)
    const shown = [...content().querySelectorAll('[data-panel]')].filter((p) => !(/** @type {HTMLElement} */ (p).hidden))
    expect(shown.map((p) => /** @type {HTMLElement} */ (p).dataset.panel)).toEqual(['editor'])
    expect([...content().querySelectorAll('.settings-dialog__tab')].map((b) => b.textContent)).toEqual(
      ['AI Provider', 'AI Access', 'Appearance', 'Editor', 'Diagrams', 'Logs', 'Spelling', 'Notebooks', 'Chats'])
    expect(content().querySelector('.settings-dialog__tab.is-active')?.textContent).toBe('Editor')
    expect([input('[data-field="theme"] option[selected]').value, input('[data-field="maxAttachmentMB"]').value,
      input('[data-field="lookAndFeel.editor_measure"]').value, input('[data-field="inkAutoTranscribe"]').checked])
      .toEqual(['nord', '25', '72', true])
    expect(content().querySelector('.settings-dialog__scale-readout')?.textContent).toBe('125%')
    expect(content().querySelector('[data-row="learned"]:nth-child(2) .settings-dialog__word')?.innerHTML).toBe('Sieve &lt;b&gt;')
  })

  it('a save that succeeds sends the typed save, every row and the open tab, and closes the dialog', async () => {
    const { dialog, services, settings } = rig()
    await settings.show()
    type(input('[data-field="autosaveDebounce"]'), '5')
    type(input('[data-prompt="note-meta"]'), '120')
    click('[data-tab="aiaccess"]')
    click('[data-add="parser"]')
    const added = /** @type {HTMLElement} */ (content().querySelector('[data-list="parser"] [data-row="parser"]:last-child'))
    type(/** @type {HTMLElement} */ (added.querySelector('[data-cell="name"]')), 'Mine')
    click('[data-row="learned"] [data-action="remove"]')
    click('.settings-dialog__save')
    await vi.waitFor(() => expect(dialog.open).toBe(false))
    const [save] = services.settings.SaveSettings.mock.calls[0]
    expect(save.panel).toBe('aiaccess')
    expect(save.learnedWords).toEqual(['Sieve <b>'])
    expect([save.form.autosaveDebounce, save.form.maxAttachmentMB, save.form.promptTimeouts[0].seconds]).toEqual([5, 25, 120])
    expect(save.form.customLogParsers).toEqual([{ name: 'Nginx', pattern: '^(?P<date>\\S+)' }, { name: 'Mine', pattern: '' }])
    expect(save.form.access.tools).toEqual([{ label: 'WebFetch', cliName: '', type: 'network', constraint: 'docs.rs' }])
    expect(save.form.access.directories).toEqual(['/home/me/src'])
    expect(save.form.access.servers[0]).toEqual({ name: 'fs', transport: 'stdio', command: 'npx', args: 'fs-server /tmp', url: '', headers: '' })
    expect(services.workspace.ShowSettingsPanel.mock.calls).toEqual([['aiaccess']])
  })

  it('opened again, it acts once a click', async () => {
    const { dialog, services, settings } = rig()
    await settings.show()
    dialog.close()
    await settings.show()
    click('[data-add="parser"]')
    expect(content().querySelectorAll('[data-row="parser"]').length).toBe(2)
    click('.settings-dialog__save')
    await vi.waitFor(() => expect(dialog.open).toBe(false))
    expect(services.settings.SaveSettings).toHaveBeenCalledTimes(1)
  })

  it('every field is in one form whose submit button is Save Changes, and submitting it saves', async () => {
    const { dialog, services, settings } = rig()
    await settings.show()
    const model = input('[data-field="model"]')
    const form = /** @type {HTMLFormElement} */ (model.form)
    expect(form).not.toBeNull()
    expect([...content().querySelectorAll('[data-field]')].every((el) => /** @type {HTMLInputElement} */ (el).form === form)).toBe(true)
    expect([...form.querySelectorAll('button[type="submit"]')].map((b) => b.textContent)).toEqual(['Save Changes'])
    type(model, 'opus')
    form.requestSubmit()
    await vi.waitFor(() => expect(dialog.open).toBe(false))
    expect(services.settings.SaveSettings).toHaveBeenCalledTimes(1)
    expect(services.settings.SaveSettings.mock.calls[0][0].form.model).toBe('opus')
  })

  it('a save that is refused leaves the dialog open with what was typed, and says why', async () => {
    const { dialog, settings } = rig(() => Promise.reject(new Error('editor_scale "3" is not a step')))
    await settings.show()
    type(input('[data-field="model"]'), 'opus')
    expect(await settings.save()).toBe(false)
    expect(dialog.open).toBe(true)
    expect(input('[data-field="model"]').value).toBe('opus')
    expect(content().querySelector('.settings-dialog__error')?.textContent).toBe('Could not save: editor_scale "3" is not a step')
  })

  it('a tool\'s type drives its constraint; an MCP server\'s transport shows its fields; a picked directory is a row', async () => {
    const { services, settings } = rig()
    await settings.show()
    const tool = /** @type {HTMLElement} */ (content().querySelector('[data-row="tool"]'))
    type(/** @type {HTMLElement} */ (tool.querySelector('[data-cell="type"]')), 'file')
    expect([input('[data-row="tool"] [data-cell="constraint"]').readOnly, input('[data-row="tool"] [data-cell="constraint"]').value]).toEqual([true, ''])
    type(/** @type {HTMLElement} */ (content().querySelector('[data-row="server"] [data-cell="transport"]')), 'http')
    expect([/** @type {HTMLElement} */ (content().querySelector('.settings-dialog__stdio')).hidden,
      /** @type {HTMLElement} */ (content().querySelector('.settings-dialog__remote')).hidden]).toEqual([true, false])
    click('[data-add="dir"]')
    await vi.waitFor(() => expect(content().querySelectorAll('[data-row="dir"]').length).toBe(2))
    expect(services.desktop.ChooseDirectory).toHaveBeenCalledTimes(1)
  })

  it('the Notebooks tab paints the sync and paints it again on the ink or a notebook, keeping what was typed; its switch and key act at once', async () => {
    sync = syncView(LinkPhase.LinkConnected, 'Boox <Note>')
    const { services, settings, dialog } = rig()
    await settings.show()
    const ink = (/** @type {string} */ sel) => content().querySelector('.settings-dialog__ink-status ' + sel)
    await vi.waitFor(() => expect(ink('[data-ink="link"]')?.innerHTML).toBe('Connected to Boox &lt;Note&gt;'))
    expect(ink('.settings-dialog__session')?.textContent).toContain('Records caught up0')
    type(input('[data-field="inkSettleSeconds"]'), '42')
    sync = syncView(LinkPhase.LinkLooking)
    document.dispatchEvent(new CustomEvent('sieve:container-updated', { detail: { kind: 'chat' } }))
    document.dispatchEvent(new CustomEvent('sieve:container-updated', { detail: { kind: 'digital-note' } }))
    await vi.waitFor(() => expect(ink('[data-ink="link"]')?.textContent).toBe('Looking for a companion'))
    expect(services.notebooks.SyncStatus).toHaveBeenCalledTimes(2)
    expect(input('[data-field="inkSettleSeconds"]').value).toBe('42')
    const enabled = input('#settings-ink-enabled')
    enabled.checked = false
    enabled.dispatchEvent(new Event('input', { bubbles: true }))
    enabled.dispatchEvent(new Event('change', { bubbles: true }))
    await vi.waitFor(() => expect(services.notebooks.SetSyncEnabled.mock.calls).toEqual([[false]]))
    await vi.waitFor(() => expect(services.notebooks.SyncStatus).toHaveBeenCalledTimes(3))
    click('[data-action="ink-key"]')
    await vi.waitFor(() => expect(ink('[data-ink="error"]')?.textContent).toBe('Could not make a new key: the key store is read-only'))
    dialog.close()
    document.dispatchEvent(new Event('sieve:invalidate-ink'))
    expect(services.notebooks.SyncStatus).toHaveBeenCalledTimes(4)
  })

  it('words the sync from its numbers: the link, durations in fitting units, a rate only when given, the notebooks counted', async () => {
    const cases = [
      { phase: LinkPhase.LinkOff, unreadable: 1, connectMs: 1500, catchUpMs: 0, bytes: 0, kbps: 0, notebooks: 3,
        want: { link: 'Off', connect: '1.5 s', catchUp: '0 ms', received: '0.0 kB', rate: '', notes: '3 notebooks',
          unreadable: '1 notebook holds records this Sieve does not understand: a newer Sieve is needed to sync it. It is marked in the sidebar.' } },
      { phase: LinkPhase.LinkLooking, unreadable: 2, connectMs: 0.4, catchUpMs: 0.4, bytes: 1800, kbps: 0, notebooks: 1,
        want: { link: 'Looking for a companion', connect: 'under 1 ms', catchUp: 'under 1 ms', received: '1.8 kB', rate: '', notes: '1 notebook',
          unreadable: '2 notebooks hold records this Sieve does not understand: a newer Sieve is needed to sync them. They are marked in the sidebar.' } },
      { phase: LinkPhase.LinkConnected, unreadable: 0, connectMs: 820, catchUpMs: 999.6, bytes: 64000, kbps: 5.19, notebooks: 0,
        want: { link: 'Connected to boox-1', connect: '820 ms', catchUp: '1.0 s', received: '64.0 kB', rate: '5.2 kB/s', notes: '0 notebooks', unreadable: '' } },
    ]
    for (const c of cases) {
      sync = { ...syncView(c.phase, 'boox-1'), unreadable: c.unreadable, companions: [{ name: 'Boox', notebooks: c.notebooks }],
        session: { companion: 'Note Air', connectMs: c.connectMs, records: 3, bytes: c.bytes, catchUpMs: c.catchUpMs, kbps: c.kbps } }
      const { settings, dialog } = rig()
      await settings.show()
      const ink = (/** @type {string} */ sel) => content().querySelector('.settings-dialog__ink-status ' + sel)
      await vi.waitFor(() => expect(ink('[data-ink="link"]')).not.toBeNull())
      const session = [...(ink('.settings-dialog__session')?.children || [])].map((e) => e.textContent)
      const value = (/** @type {string} */ k) => { const i = session.indexOf(k); return i < 0 ? '' : session[i + 1] }
      expect({
        link: ink('[data-ink="link"]')?.textContent, connect: value('Time to connect'), catchUp: value('Catch-up took'),
        received: value('Received'), rate: value('Throughput'), notes: ink('[data-ink="companions"] .is-dim')?.textContent,
        unreadable: [...content().querySelectorAll('.settings-dialog__ink-status .settings-dialog__alarm')].map((e) => e.textContent).join(''),
      }).toEqual(c.want)
      dialog.close()
    }
  })

  it('a built-in baseline MCP server is shown as built-in', async () => {
    const { settings } = rig()
    await settings.show()
    expect([...content().querySelectorAll('[data-subpanel="mcp"] .is-locked input')].map((e) => /** @type {HTMLInputElement} */ (e).value))
      .toEqual(['sieve (built-in)', 'docs'])
  })

  it('typography previews on the page as it changes, and closing takes the preview back off', async () => {
    const { dialog, settings } = rig()
    await settings.show()
    const root = document.documentElement.style
    type(input('[data-field="lookAndFeel.editor_measure"]'), '90')
    type(input('#settings-scale-slider'), '5')
    expect([root.getPropertyValue('--theme-editorMeasure'), root.getPropertyValue('--theme-editorScale')]).toEqual(['90ch', '1.5'])
    expect(input('[data-field="lookAndFeel.editor_scale"]').value).toBe('1.5')
    click('[data-action="scale-reset"]')
    expect(content().querySelector('.settings-dialog__scale-readout')?.textContent).toBe('Theme')
    click('[data-action="cancel"]')
    expect(dialog.open).toBe(false)
    expect(root.getPropertyValue('--theme-editorMeasure')).toBe('')
  })
})
