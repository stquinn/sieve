// @ts-check
import { describe, it, expect } from 'vitest'
import { ServiceContext } from '../src/static/shell/service-context.js'
import { Editor, Desktop, Library, Notebooks, Workspace } from '../src/static/generated/bindings/sieve/sieve/bound/index.js'
import { Events } from '@wailsio/runtime'
import { MenuCommand } from '../src/static/generated/bindings/events/index.js'

describe('ServiceContext — the page\'s one way to the Go services hosting it', () => {
  it('by default, each bound service\'s member is its generated binding module itself, and its events hear the Wails runtime', () => {
    const services = new ServiceContext()
    expect([services.editor, services.desktop, services.library, services.workspace, services.notebooks])
      .toEqual([Editor, Desktop, Library, Workspace, Notebooks])
    services.events.on(MenuCommand, () => {})
    expect(/** @type {any} */ (Events.On).mock.calls.map((/** @type {any[]} */ c) => c[0])).toEqual(['menu:command'])
  })

  it('withEditor answers a context with that editor, every other member as it was', () => {
    const editor = /** @type {any} */ ({})
    const services = new ServiceContext().withEditor(editor)
    expect(services.editor).toBe(editor)
    expect([services.desktop, services.library, services.workspace, services.notebooks]).toEqual([Desktop, Library, Workspace, Notebooks])
  })
})
