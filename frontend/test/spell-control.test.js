// @ts-check
// spell-control.test.js — whether spelling is checked, and the spelling verbs,
// through the bound workspace.
import { describe, it, expect, beforeEach } from 'vitest'
import { SpellControl } from '../src/static/container/spell-control.js'
import { Feature } from '../src/static/generated/bindings/sieve/sieve/domain/models.js'
import { fakeServices } from './helpers/service-rig.js'

describe('SpellControl', () => {
  /** @type {ReturnType<typeof fakeServices>['workspace']} */ let workspace

  beforeEach(() => { workspace = fakeServices().workspace })

  it('is ON until the persisted setting is read, and then what it says', () => {
    const spell = new SpellControl(/** @type {any} */ (workspace))
    expect(spell.enabled).toBe(true)
    spell.enabled = false
    expect(spell.enabled).toBe(false)
  })

  // The switch is the SHARED feature switch naming spelling, not a spelling
  // verb: it carries the feature word, the state it was put into, and the empty
  // parameter bag every feature has room for.
  it('check switches the feature to the state asked, and reads back as that state at once', () => {
    const spell = new SpellControl(/** @type {any} */ (workspace))
    spell.check(false)
    expect(spell.enabled).toBe(false)
    spell.check(true)
    expect(spell.enabled).toBe(true)
    expect(workspace.SetWorkspaceFeature.mock.calls).toEqual([
      [Feature.FeatureSpellCheck, false, {}],
      [Feature.FeatureSpellCheck, true, {}],
    ])
  })

  it('ignore and learn give the word as it was written — the server folds it', () => {
    const spell = new SpellControl(/** @type {any} */ (workspace))
    spell.ignore('Zzblorp’s')
    spell.learn('Zzblorp’s')
    expect(workspace.IgnoreWord).toHaveBeenCalledWith('Zzblorp’s')
    expect(workspace.LearnWord).toHaveBeenCalledWith('Zzblorp’s')
  })

  it('an empty word is not a verb — nothing is asked', () => {
    const spell = new SpellControl(/** @type {any} */ (workspace))
    spell.ignore('')
    spell.learn('')
    expect(workspace.IgnoreWord).not.toHaveBeenCalled()
    expect(workspace.LearnWord).not.toHaveBeenCalled()
  })
})
