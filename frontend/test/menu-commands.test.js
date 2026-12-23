// @ts-check
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { MenuCommands } from '../src/static/shell/menu-commands.js'
import { HelpDialog } from '../src/static/shell/help-dialog.js'
import { MenuVerb } from '../src/static/generated/bindings/sieve/models.js'
import { fakeServices } from './helpers/service-rig.js'


/** The page's window, as the scripts that are not modules see it. */
const win = /** @type {any} */ (window)

/** A workspace and a library whose every verb a command may ask is a spy. */
function fakes() {
  const editor = { toggleMode: vi.fn(), toggleAiBlocks: vi.fn(), createBlock: vi.fn(), insertWebClip: vi.fn(), insertLinkCard: vi.fn() }
  const workspace = {
    newNote: vi.fn(), newChat: vi.fn(), flushSave: vi.fn(), closeActiveTab: vi.fn(), copyDocumentAs: vi.fn(),
    toggleFind: vi.fn(), findNext: vi.fn(), findPrev: vi.fn(), findInNotes: vi.fn(), togglePresentation: vi.fn(),
    fileContainer: vi.fn(), activeEditor: editor, activeBlockEditor: () => editor,
  }
  const help = { showShortcuts: vi.fn(), showLicenses: vi.fn() }
  const quickSwitcher = { show: vi.fn() }
  const library = { open: vi.fn(), create: vi.fn(), openAt: vi.fn() }
  return { workspace: { ...workspace, help, quickSwitcher }, editor, help, quickSwitcher, library }
}

describe('MenuCommands — does what a menu item asks of the page', () => {
  afterEach(() => { vi.restoreAllMocks(); document.body.innerHTML = '' })

  // Every verb the menu raises, what it asks for, and with what.
  it.each([
    [MenuVerb.MenuNewNote, 'workspace', 'newNote', []],
    [MenuVerb.MenuNewChat, 'workspace', 'newChat', []],
    [MenuVerb.MenuSave, 'workspace', 'flushSave', []],
    [MenuVerb.MenuCloseTab, 'workspace', 'closeActiveTab', []],
    [MenuVerb.MenuExportMarkdown, 'workspace', 'copyDocumentAs', ['markdown']],
    [MenuVerb.MenuExportConfluence, 'workspace', 'copyDocumentAs', ['confluence']],
    [MenuVerb.MenuExportConfluenceCloud, 'workspace', 'copyDocumentAs', ['confluence-cloud']],
    [MenuVerb.MenuOpenLibrary, 'library', 'open', []],
    [MenuVerb.MenuCreateLibrary, 'library', 'create', []],
    [MenuVerb.MenuOpenRecent, 'library', 'openAt', ['/lib']],
    [MenuVerb.MenuFind, 'workspace', 'toggleFind', []],
    [MenuVerb.MenuFindNext, 'workspace', 'findNext', []],
    [MenuVerb.MenuFindPrevious, 'workspace', 'findPrev', []],
    [MenuVerb.MenuFindInNotes, 'workspace', 'findInNotes', []],
    [MenuVerb.MenuToggleEditorMode, 'editor', 'toggleMode', []],
    [MenuVerb.MenuToggleAIBlocks, 'editor', 'toggleAiBlocks', []],
    [MenuVerb.MenuPresentation, 'workspace', 'togglePresentation', []],
    [MenuVerb.MenuSmartMetadata, 'workspace', 'fileContainer', ['metadata']],
    [MenuVerb.MenuSmartFile, 'workspace', 'fileContainer', ['file']],
    [MenuVerb.MenuKeepAndSmartFile, 'workspace', 'fileContainer', ['keep-and-file']],
    [MenuVerb.MenuInsertWebClip, 'editor', 'insertWebClip', []],
    [MenuVerb.MenuInsertURLCard, 'editor', 'insertLinkCard', []],
    [MenuVerb.MenuInsertDiagram, 'editor', 'createBlock', ['diagram', {}]],
    [MenuVerb.MenuShortcuts, 'help', 'showShortcuts', []],
    [MenuVerb.MenuLicenses, 'help', 'showLicenses', []],
    [MenuVerb.MenuQuickSwitcher, 'quickSwitcher', 'show', []],
  ])('%s asks the %s for %s', (verb, owner, method, args) => {
    const f = fakes()
    const path = verb === MenuVerb.MenuOpenRecent ? '/lib' : ''
    new MenuCommands(fakeServices(), f.workspace, f.library).run({ verb, path })
    const all = [...Object.values(f.workspace), ...Object.values(f.editor), ...Object.values(f.help), ...Object.values(f.quickSwitcher), ...Object.values(f.library)]
      .filter((v) => typeof v === 'function' && 'mock' in v)
    const asked = /** @type {any} */ (f)[owner][method]
    expect(asked.mock.calls).toEqual([args])
    expect(all.filter((spy) => spy !== asked && /** @type {any} */ (spy).mock.calls.length)).toEqual([])
  })

  it.each([
    [MenuVerb.MenuSettings, '/ui/views/settings', 'settings-dialog'],
  ])('%s renders %s into its dialog and shows it modal', async (verb, view, dialog) => {
    document.body.innerHTML = `<dialog id="${dialog}"><div id="${dialog}-content"></div></dialog>`
    const shown = vi.fn()
    const el = /** @type {any} */ (document.getElementById(dialog))
    el.showModal = shown
    const ajax = vi.fn(() => Promise.resolve())
    const prev = /** @type {any} */ (window).htmx
    win.htmx = { ajax }
    const f = fakes()
    await new MenuCommands(fakeServices(), f.workspace, f.library).run({ verb, path: '' })
    win.htmx = prev
    expect(ajax.mock.calls).toEqual([['GET', view, { target: '#' + dialog + '-content', swap: 'innerHTML' }]])
    expect(shown).toHaveBeenCalledTimes(1)
  })

  it('with no active editor, an editor verb does nothing; a recent library with no path opens nothing', () => {
    const f = fakes()
    const commands = new MenuCommands(fakeServices(), { ...f.workspace, activeEditor: null, activeBlockEditor: () => null }, f.library)
    expect(() => commands.run({ verb: MenuVerb.MenuToggleEditorMode, path: '' })).not.toThrow()
    expect(() => commands.run({ verb: MenuVerb.MenuInsertWebClip, path: '' })).not.toThrow()
    commands.run({ verb: MenuVerb.MenuOpenRecent, path: '' })
    expect(f.library.openAt).not.toHaveBeenCalled()
  })

  it('hears the menu once attached, and not once detached', () => {
    const services = fakeServices()
    /** @type {(c: any) => void} */ let tell = () => {}
    const stop = vi.fn()
    services.events.on.mockImplementation((_name, h) => { tell = h; return stop })
    const f = fakes()
    const commands = new MenuCommands(services, f.workspace, f.library).attach()
    tell({ verb: MenuVerb.MenuNewNote, path: '' })
    commands.detach()
    expect(f.workspace.newNote).toHaveBeenCalledTimes(1)
    expect(stop).toHaveBeenCalledTimes(1)
  })
})

describe('HelpDialog — the Quick Reference and the licences, drawn by the page', () => {
  afterEach(() => { vi.restoreAllMocks(); document.body.innerHTML = '' })

  const about = { version: 'v1.2.3', credits: [
    { name: 'htmx <x>', version: '2.0', license: 'BSD-2-Clause', copyright: '(c) Big Sky', source: 'npm', note: '', text: 'LICENSE <text>' },
    { name: 'chi', version: '', license: 'MIT', copyright: '', source: 'go', note: 'a router', text: '' },
  ] }

  /** The help dialog in an otherwise empty page, and a desktop that says `about`. */
  function rig() {
    document.body.innerHTML = '<dialog id="help-dialog"><div id="help-dialog-content"></div></dialog>'
    const dialog = /** @type {any} */ (document.getElementById('help-dialog'))
    dialog.showModal = vi.fn(() => { dialog.open = true })
    dialog.close = vi.fn(() => { dialog.open = false })
    const desktop = { About: vi.fn(() => Promise.resolve(about)) }
    return { dialog, desktop, help: new HelpDialog(document, desktop) }
  }
  const content = () => /** @type {HTMLElement} */ (document.getElementById('help-dialog-content'))

  it('the Quick Reference is every tier\'s section, Formatting and the Markdown reference, with the version, shown modal', async () => {
    const { dialog, desktop, help } = rig()
    await help.showShortcuts()
    expect([...content().querySelectorAll('.help-modal__section-title')].map((h) => h.textContent)).toEqual([
      'Do & Navigate — Mod', 'Generate — Mod+Shift', 'Appearance & View — Mod+Alt', 'Formatting', 'Markdown Reference'])
    const row = [...content().querySelectorAll('tr')].find((tr) => tr.textContent?.includes('Find previous'))
    expect([...(row?.querySelectorAll('kbd') ?? [])].map((k) => k.textContent)).toEqual(['Shift', 'F3', 'Ctrl', 'Shift', 'G'])
    expect(content().querySelector('.help-modal__about')?.textContent).toContain('Sieve v1.2.3')
    expect([desktop.About.mock.calls.length, dialog.showModal.mock.calls.length]).toEqual([1, 1])
  })

  it('the licences list every credit, each value escaped, and only the parts it has', async () => {
    const { help } = rig()
    await help.showLicenses()
    const credits = [...content().querySelectorAll('details.licenses-modal__credit')]
    expect(credits.map((c) => c.querySelector('.licenses-modal__credit-name')?.textContent)).toEqual(['htmx <x>', 'chi'])
    expect(credits[0].querySelector('pre')?.textContent).toBe('LICENSE <text>')
    expect([!!credits[1].querySelector('.licenses-modal__credit-version'), credits[1].querySelector('.licenses-modal__credit-note')?.textContent])
      .toEqual([false, 'a router'])
    expect(content().querySelector('.licenses-modal__intro')?.textContent).toContain('(2)')
    expect(content().querySelector('.licenses-modal__about')?.textContent).toContain('Sieve v1.2.3')
  })

  it('its close button closes the dialog, and a page without the dialog shows nothing', async () => {
    const { dialog, help } = rig()
    await help.showLicenses()
    const close = /** @type {HTMLElement} */ (content().querySelector('.help-modal__close'))
    close.click()
    expect(dialog.close).toHaveBeenCalledTimes(1)
    document.body.innerHTML = ''
    await expect(new HelpDialog(document, { About: () => Promise.resolve(about) }).showShortcuts()).resolves.toBeUndefined()
  })
})
