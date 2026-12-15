// @ts-check
// spell-control.test.js — the workspace's spelling verbs and its share of the
// text-service lifecycle, through the bound editor.
import { describe, it, expect, beforeEach } from 'vitest'
import { SpellControl } from '../src/static/shell/spell-control.js'
import { Feature } from '../src/static/generated/protocol.js'
import { fakeServices } from './helpers/service-rig.js'

describe('SpellControl', () => {
  /** @type {ReturnType<typeof fakeServices>['editor']} */ let editor

  beforeEach(() => { editor = fakeServices().editor })

  it('starts from the setting the page was served, and ON when it was served none', () => {
    expect(new SpellControl(/** @type {any} */ (editor), true).enabled).toBe(true)
    expect(new SpellControl(/** @type {any} */ (editor), false).enabled).toBe(false)
    expect(new SpellControl(/** @type {any} */ (editor), /** @type {any} */ (undefined)).enabled).toBe(true)
  })

  // The toggle is the SHARED feature switch naming spelling, not a spelling
  // verb: it carries the feature word, the state it was put into, and the empty
  // parameter bag every feature has room for.
  it('toggle switches the feature to the state it flipped INTO, and reads back as that state at once', () => {
    const spell = new SpellControl(/** @type {any} */ (editor), true)
    expect(spell.toggle()).toBe(false)
    expect(spell.enabled).toBe(false)
    expect(spell.toggle()).toBe(true)
    expect(editor.SetWorkspaceFeature.mock.calls).toEqual([
      [Feature.SPELL_CHECK, false, {}],
      [Feature.SPELL_CHECK, true, {}],
    ])
  })

  it('ignore and learn give the word as it was written — the server folds it', () => {
    const spell = new SpellControl(/** @type {any} */ (editor), true)
    spell.ignore('Zzblorp’s')
    spell.learn('Zzblorp’s')
    expect(editor.IgnoreWord).toHaveBeenCalledWith('Zzblorp’s')
    expect(editor.LearnWord).toHaveBeenCalledWith('Zzblorp’s')
  })

  it('an empty word is not a verb — nothing is asked', () => {
    const spell = new SpellControl(/** @type {any} */ (editor), true)
    spell.ignore('')
    spell.learn('')
    expect(editor.IgnoreWord).not.toHaveBeenCalled()
    expect(editor.LearnWord).not.toHaveBeenCalled()
  })
})
