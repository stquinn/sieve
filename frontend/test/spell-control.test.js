// @ts-check
// spell-control.test.js — the workspace's spelling verbs and its share of the
// text-service lifecycle, through the bound editor.
import { describe, it, expect, beforeEach } from 'vitest'
import { SpellControl } from '../src/static/shell/spell-control.js'
import { Feature } from '../src/static/generated/bindings/sieve/sieve/domain/models.js'
import { fakeServices } from './helpers/service-rig.js'

describe('SpellControl', () => {
  /** @type {ReturnType<typeof fakeServices>['editor']} */ let editor

  beforeEach(() => { editor = fakeServices().editor })

  it('is ON until the persisted setting is read, and then what it says', () => {
    const spell = new SpellControl(/** @type {any} */ (editor))
    expect(spell.enabled).toBe(true)
    spell.enabled = false
    expect(spell.enabled).toBe(false)
  })

  // The toggle is the SHARED feature switch naming spelling, not a spelling
  // verb: it carries the feature word, the state it was put into, and the empty
  // parameter bag every feature has room for.
  it('toggle switches the feature to the state it flipped INTO, and reads back as that state at once', () => {
    const spell = new SpellControl(/** @type {any} */ (editor))
    expect(spell.toggle()).toBe(false)
    expect(spell.enabled).toBe(false)
    expect(spell.toggle()).toBe(true)
    expect(editor.SetWorkspaceFeature.mock.calls).toEqual([
      [Feature.FeatureSpellCheck, false, {}],
      [Feature.FeatureSpellCheck, true, {}],
    ])
  })

  it('ignore and learn give the word as it was written — the server folds it', () => {
    const spell = new SpellControl(/** @type {any} */ (editor))
    spell.ignore('Zzblorp’s')
    spell.learn('Zzblorp’s')
    expect(editor.IgnoreWord).toHaveBeenCalledWith('Zzblorp’s')
    expect(editor.LearnWord).toHaveBeenCalledWith('Zzblorp’s')
  })

  it('an empty word is not a verb — nothing is asked', () => {
    const spell = new SpellControl(/** @type {any} */ (editor))
    spell.ignore('')
    spell.learn('')
    expect(editor.IgnoreWord).not.toHaveBeenCalled()
    expect(editor.LearnWord).not.toHaveBeenCalled()
  })
})
