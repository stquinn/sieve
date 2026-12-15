// @ts-check
// mention-service.test.js — the `@` picker's typeahead and address lookup,
// through the bound editor's Mentions and Resolve.
import { describe, it, expect, beforeEach, vi } from 'vitest'
import { MentionService } from '../src/static/shell/mention-service.js'
import { ContractViolation } from '../src/static/contract/sieve-block.js'
import { fakeServices } from './helpers/service-rig.js'

describe('MentionService', () => {
  /** @type {ReturnType<typeof fakeServices>['editor']} */ let editor
  /** @type {MentionService} */ let mentions

  beforeEach(() => {
    editor = fakeServices().editor
    mentions = new MentionService(/** @type {any} */ (editor))
    vi.spyOn(console, 'warn').mockImplementation(() => {})
  })

  it('requires the bound editor', () => {
    expect(() => new MentionService(/** @type {any} */ (null))).toThrow(ContractViolation)
    expect(() => new MentionService(/** @type {any} */ ({}))).toThrow(ContractViolation)
  })

  describe('search', () => {
    it('asks Go with the query alone, and answers its candidates', async () => {
      const offer = { uri: 'sieve://9f2b', title: 'Auth Design', kind: 'note', detail: 'design/ · #auth' }
      editor.Mentions.mockResolvedValueOnce([offer])
      expect(await mentions.search('auth')).toEqual([offer])
      expect(editor.Mentions).toHaveBeenCalledWith('auth')
    })

    it.each([
      ['a failed call', () => Promise.reject(new Error('down'))],
      ['no list', () => Promise.resolve(null)],
    ])('answers an empty list for %s, never rejecting', async (_name, answer) => {
      editor.Mentions.mockImplementationOnce(/** @type {any} */ (answer))
      expect(await mentions.search('auth')).toEqual([])
    })
  })

  describe('resolve', () => {
    it('hands the address over opaque and answers where it opens', async () => {
      editor.Resolve.mockResolvedValueOnce({ URI: 'sieve://9f2b/b1', UUID: '9f2b', BlockID: 'b1', Kind: 'note', Title: 'Auth Design' })
      expect(await mentions.resolve('  sieve://9f2b/b1 ')).toEqual({
        uri: 'sieve://9f2b/b1', found: true, uuid: '9f2b', blockId: 'b1', kind: 'note', title: 'Auth Design', error: '',
      })
      expect(editor.Resolve).toHaveBeenCalledWith('sieve://9f2b/b1')
    })

    it('answers an address Go refuses as not found, saying why', async () => {
      editor.Resolve.mockRejectedValueOnce(new Error('node not found'))
      expect(await mentions.resolve('sieve://gone')).toEqual({
        uri: 'sieve://gone', found: false, uuid: '', blockId: '', kind: '', title: '', error: 'node not found',
      })
    })

    it('answers null for an empty address and never asks', async () => {
      expect(await mentions.resolve('   ')).toBeNull()
      expect(editor.Resolve).not.toHaveBeenCalled()
    })
  })
})
