// @ts-check
// NotebookFacts — a notebook's facts read from its container's .meta, each value
// a string as the wire carries it: a number parsed from its decimal, a nested
// value from its JSON, and what is absent or unreadable as none.

import { describe, it, expect } from 'vitest'
import { NotebookFacts } from '../src/static/renderers/notebook-facts.js'

const RULED = { id: 'ruled', params: { margin: 0.12, spacing: 0.05 } }

/** A diary's .meta as Go writes it. */
const DIARY_META = Object.freeze({
  uuid: 'nb-1', note_title: 'November', note_created: '2023-11-14T22:13:20Z', note_page_aspect: '0.75',
  note_template: JSON.stringify(RULED), note_properties: '{"period":["2026-11"],"type":["diary"]}',
  note_device: 'Note Air 2', note_device_id: 'device-id', note_device_model: 'ONYX NoteAir2',
  note_source_id: '019a0000-0000-7000-8000-0000000000a0', note_companion: 'companion-identity',
})

describe('NotebookFacts', () => {
  it.each([
    ['a diary from a tablet', DIARY_META,
      { created: '2023-11-14T22:13:20Z', pageAspect: 0.75, template: RULED, properties: { period: ['2026-11'], type: ['diary'] } },
      true, 'Note Air 2', true],
    ['a note with no template and no properties', { ...DIARY_META, note_template: 'null', note_properties: '{}' },
      { created: '2023-11-14T22:13:20Z', pageAspect: 0.75, template: null, properties: {} }, false, 'Note Air 2', true],
    ['a note from no tablet, on no known device', { ...DIARY_META, note_source_id: '', note_device: '', note_properties: '{"type":["log"]}' },
      { created: '2023-11-14T22:13:20Z', pageAspect: 0.75, template: RULED, properties: { type: ['log'] } }, false, '', false],
    ['a .meta holding no facts', { uuid: 'nb-1' },
      { created: '', pageAspect: undefined, template: null, properties: {} }, false, '', false],
    ['facts that are not their JSON', { ...DIARY_META, note_template: '{', note_properties: 'nope' },
      { created: '2023-11-14T22:13:20Z', pageAspect: 0.75, template: null, properties: {} }, false, 'Note Air 2', true],
    ['no .meta at all', null, { created: '', pageAspect: undefined, template: null, properties: {} }, false, '', false],
  ])('reads %s', (_, meta, header, diary, device, fromTablet) => {
    const facts = new NotebookFacts(/** @type {any} */ (meta))
    expect(facts.header()).toEqual(header)
    expect(facts.isDiary).toBe(diary)
    expect(facts.device).toBe(device)
    expect(facts.fromTablet).toBe(fromTablet)
  })
})
