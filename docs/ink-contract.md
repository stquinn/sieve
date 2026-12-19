# Ink contract

**Status:** Normative. Implemented by SieveInk (the Boox companion) and by Sieve (`sieve/ink/`,
`frontend/src/static/renderers/ink-renderer.js`). Design and rationale:
`docs/design/specs/2026-10-31-boox-companion-live-ink-design.md` (epic #204).

The key words MUST, MUST NOT, SHOULD and MAY are used as in RFC 2119. A change to anything
here is a contract bump on both sides.

---

## 1. Units

- **Page units.** x runs 0..1 across the page width; y runs 0..1/`pageAspect` down a fixed
  page. A page is square-unit: one page unit is the same length on both axes.
- **Times.** `startMillis` is milliseconds since the note's `created`; `tMillis` is
  milliseconds since the stroke's first point.
- **Ids** are UUIDv7 strings, minted by the companion for notes, pages and strokes. Sieve
  never mints or rewrites them.

## 2. Note model

```
Note
  id          uuid
  created     RFC 3339 timestamp
  title       string, may be empty
  pageAspect  number > 0, page width / page height (Note Air 2 portrait: 1404/1872)
  template    TemplateRef | null          the note default
  device      DeviceInfo                  the device it was written on, for the note's life
  properties  map of key to list of string, empty when nothing has been set (§3)
  pages       ordered list of Page

DeviceInfo
  id          string, a stable opaque id for the device under the companion's signing key
  name        string, what the user called the device when the note was created
  model       string, manufacturer and model

Page
  id          uuid
  template    TemplateRef | null          null = the note default
  bounds      "fixed" | "unbounded"
  properties  map of key to list of string, empty when nothing has been set (§3)
  strokes     ordered list of Stroke      the replay of the log, never stored as such

Stroke
  id           uuid
  tool         "pen" | "pencil"
  widthClass   1 | 2 | 3
  startMillis  uint64
  points       list of Point, at least one

Point
  x, y         page units (float)
  pressure     0..1 (float)
  tMillis      uint32
  tiltX, tiltY degrees, int8
```

- `bounds: fixed` is a sheet of the note's aspect. `bounds: unbounded` is a whiteboard: the
  plane has no edge and coordinates MAY fall outside 0..1 and below 0. Where a viewer's
  window sits on an unbounded page is UI state and MUST NOT appear in the log.
  A live feed may carry the window (§4.3 VIEW), and a consumer may ignore it. A replay, if ever
  built, derives its framing from the strokes, or gets a new additive op then.
- `bounds` is chosen when the note is created and never changes, in either direction. A
  whiteboard note has exactly one page, `unbounded`; every other note has only `fixed` pages.
  The producer enforces this at creation; a consumer replays what it receives.
- `device` is fixed when the note is created and is the same in every `note-header` of the note. A
  later change of the device's name does not reach existing notes. The same physical device may
  report different ids under different signing keys or after a factory reset, so `id` identifies a
  device for display and grouping and MUST NOT be used as a security credential.
- Strokes are never edited in place. The model is the replay of the log (§3).

## 3. Operation log

The log is the note. It is an ordered list of records, each with a `seq` exactly one greater
than the previous; the first record is `seq` 1.

| op | fields | |
|---|---|---|
| `note-header` | `id`, `created`, `title`, `pageAspect`, `template`, `device` | `seq` 1; re-emitted with a new `seq` on any header change |
| `page-add` | `page`, `index`, `template`, `bounds` | |
| `page-remove` | `page` | |
| `page-template` | `page`, `template` | |
| `stroke-add` | `page`, and the Stroke's `id`, `tool`, `widthClass`, `startMillis`, `points` | |
| `stroke-remove` | `page`, `id` | |
| `note-property` | `key`, `values` | |
| `page-property` | `page`, `key`, `values` | |

Replay rules:

1. The eraser removes whole strokes: touching any point of a stroke emits one
   `stroke-remove`. There is no partial erase and no stroke edit.
2. Undo of a `stroke-remove` is a `stroke-add` with the same id and points. Undo of a
   `page-remove` is a `page-add` with the same page id and index. Undo is a new record, never
   a rewind.
3. A `stroke-add` whose id is currently present, and a `stroke-remove` or `page-remove` of an
   absent id, are no-ops.
4. A removed page's strokes become unreachable; they are not deleted from the log.
5. Pages are never reordered.
6. Neither side compacts or rewrites the log. A replica holding `seq` 1..N holds the complete
   history to N.
7. A `page-add` of a removed page's id restores that page with the strokes it had and takes the
   record's `template`. A `page-add` of an id present is a no-op. A stroke record naming a page not
   currently present is a no-op.
8. A property record sets `key` to `values`, replacing what the key held; the last record wins. An
   empty `values` removes the key.
9. A `page-property` naming a page not currently present is a no-op. A removed page keeps its
   properties, and a `page-add` that restores it restores them with its strokes.

Properties:

- A `key` is 1 to 64 bytes of `a-z`, `0-9`, `-` and `.`, beginning with a letter. `values` holds at
  most 64 strings, each at most 128 bytes of UTF-8.
- **A reader MUST keep and otherwise ignore a key it does not know.** New keys are added to the table
  below without a contract bump. A key in the table means what the table says and nothing else.
- A Sieve that meets an op it does not know stops replicating that note, says so, and carries on
  with every other note.

| scope | key | values |
|---|---|---|
| note | `type` | one value. `diary`. Absent: a notebook or a whiteboard, told apart by its page bounds as before. Set, if at all, before the note's first stroke, and never changed. |
| note | `period` | one value, the calendar period the chunk covers, as an ISO 8601 year and month: `2026-11`. No other form is written; a reader treats any other value as a key it does not know. Periods order as text. |
| note | `named-by` | one value. `user`: a person chose the note's title on the companion. The companion writes it when a person types over the offered name of a new note, and before the `note-header` of a rename. A rename to a blank name hands naming back: the companion writes a `note-header` titled `Untitled dd/MM` of the day the note began, then this property with no values. Absent: the title is the one the note was offered. A diary chunk never has it. Sieve names a note by its title only when this is `user`. |
| page | `name` | one value: the page's name. Absent: the page is shown by its 1-based number. Names need not be unique within a note. |

- A device has one diary: the set of notes with `type` = `diary` whose `note-header` carries the same
  device id, in `period` order, and where two have the same `period`, in the order of their headers'
  `created`. Nothing names the diary and no chunk refers to another. A consumer SHOULD present them as
  one diary.
- In a diary a page's `name` is its date as an ISO date (`2026-11-20`). Adjacent pages with the same
  name are one day. A viewer MAY show a date name relatively ("Today", "Yesterday") from the stored
  date and the actual date, and never stores the label.
- A diary chunk's title is the companion's. Sieve does not rename or describe it, and sends no
  `META` for one — except once, with an empty `title`, `namedBy`, `summary`, `keywords` and
  `categories`, to clear a description an earlier Sieve had already sent.

## 4. Codecs

One record shape (§3), and its encodings: the **JSON Lines** asset (§4.1), the **export page**
that fixtures use (§4.2), the **binary** live point feed (§4.3) and the **binary** log records
of the device and the radio (§4.4).

### 4.1 JSON Lines — the log on disk

`strokes.jsonl` holds the log, one record per line.

- UTF-8, each line one JSON object followed by `\n`; no blank lines, no trailing data.
- Lines appear in `seq` order with no gaps. A line that fails to parse, or breaks contiguity,
  truncates the replay to the line before it.
- Keys appear in the order listed below. Writers MUST NOT add keys; readers MUST reject an
  unknown `op`.
- Numbers are JSON numbers; a float is written in its shortest round-tripping form.
- `template` is `null` or a TemplateRef object `{"id": …, "params": {…}}` (§6).
- `created` is an RFC 3339 time in UTC with `Z`, to the millisecond, the fraction left out when
  it is zero. A reader rejects anything finer, and keys that are missing, extra or out of order.

```
{"seq":1,"op":"note-header","id":U,"created":T,"title":S,"pageAspect":F,"template":R,"device":D}
{"seq":N,"op":"page-add","page":U,"index":I,"template":R,"bounds":"fixed"|"unbounded"}
{"seq":N,"op":"page-remove","page":U}
{"seq":N,"op":"page-template","page":U,"template":R}
{"seq":N,"op":"stroke-add","page":U,"id":U,"tool":"pen"|"pencil","widthClass":1|2|3,"startMillis":I,"points":[P,…]}
{"seq":N,"op":"stroke-remove","page":U,"id":U}
{"seq":N,"op":"note-property","key":S,"values":[S,…]}
{"seq":N,"op":"page-property","page":U,"key":S,"values":[S,…]}

P = [x, y, pressure, tMillis, tiltX, tiltY]
D = {"id": S, "name": S, "model": S}
```

### 4.2 Export page — fixtures

What SieveInk's Export writes and what the renderer takes: one page, already replayed.

```json
{"note": {"id": U, "created": T, "title": S, "pageAspect": F, "template": R,
          "device": {"id": S, "name": S, "model": S}, "properties": {S: [S, …], …}},
 "page": {"id": U, "properties": {S: [S, …], …}},
 "strokes": [{"id": U, "tool": "pen", "widthClass": 2, "startMillis": I,
              "points": [{"x": F, "y": F, "pressure": F, "tMillis": I, "tiltX": I, "tiltY": I, "size": F}]}]}
```

`size` is the Onyx touch size. It is not part of the record, no rule reads it, and a page exported
from its replay carries 0. A fixture that predates `device` has none, and no rule reads that either.

`note.properties` are the note's properties and `page.properties` the page's (§3). Keys of a
properties object are written in ascending order. A writer always writes both, with
`"properties": {}` when there are none, so every export page has one shape. The note's `type` and the
page's `name` give a page its heading (§6); no other rule reads them. A fixture that predates them
has neither, and no heading.

### 4.3 Binary — the live point feed

The stroke under the pen (design §7.4) travels as fixed-size records: little-endian, type
byte first, the size fixed per type. An unknown type byte is a framing loss: the receiver MUST
drop the connection.

| type | name | bytes | fields after the type byte |
|---|---|---|---|
| 1 | CLOCK | 7 | `tabletMs` u32, `pageAspect` u16 (×10000) |
| 2 | BEGIN | 19 | `strokeSeq` u32, `tool` u8 (0 pen, 1 pencil), `widthClass` u8, `tabletMs` u32, `originX` i32, `originY` i32 |
| 3 | POINT | 17 | `strokeSeq` u32, `x` u16, `y` u16, `pressure` u16, `tiltX` i8, `tiltY` i8, `tabletMs` u32 |
| 4 | END | 13 | `strokeSeq` u32, `pointCount` u32, `tabletMs` u32 |
| 5 | REMOVE | 5 | `strokeSeq` u32 |
| 6 | VIEW | 9 | `originX` i32, `originY` i32 |

- `x`, `y` are page units × 32768 (range [0, 2)), relative to the stroke's origin; `pressure`
  is × 65535.
- A BEGIN's origin is in page units × 32768. A point's place is origin + (x, y). A fixed page
  sends 0,0. An unbounded page sends the view's top-left when the pen landed, rounded down.
- VIEW is the top-left of an unbounded page's view, in the same units. The view is one sheet of
  the note's aspect at one to one, 1 by 1/pageAspect page units: the sender pans and never zooms.
  It is sent when the page goes live, when a receiver joins, on a pan's steps at most once per
  100 ms, and at a pan's end; never for a fixed page. It is ephemeral: never logged, acked or
  reconciled. A sender MAY drop it when the link falls behind, since only the latest matters. A
  receiver holding no VIEW places its window from BEGIN's origin.
- Records travel only inside INK frames (§7), whole. CLOCK goes on connect and every 2 s,
  with `pageAspect` 0 when no consented note is live.
- `tabletMs` is the tablet's monotonic clock in ms, truncated to u32, taken when the record
  is made. A point's `tMillis` is its `tabletMs` minus its BEGIN's.
- `strokeSeq` names a stroke within one connection; it is not the stroke id. `pointCount` is
  the number of POINTs sent for the stroke.
- Points are ephemeral: never logged, acked or reconciled. The committed stroke arrives as a
  `stroke-add` record of the log. A receiver that joins mid-stroke draws from the next BEGIN.

### 4.4 Binary: log records

The same encoding on the device's log and on the replication channel. All integers little-endian.

```
log file  := "SINKLOG2" frame*
frame     := length u32, body, crc u32       crc = CRC-32 (IEEE) of body; 1 <= length <= 16 MiB
body      := op u8, seq u32, fields
```

| op | name | fields |
|---|---|---|
| 16 | note-header | id, created i64 (Unix ms), title string, pageAspect f32, template, device |
| 17 | page-add | page id, index u32, template, bounds u8 (0 fixed, 1 unbounded) |
| 18 | page-remove | page id |
| 19 | page-template | page id, template |
| 20 | stroke-add | page id, stroke id, tool u8 (0 pen, 1 pencil), widthClass u8, startMillis u64, count u32, count × (x f32, y f32, pressure f32, tMillis u32, tiltX i8, tiltY i8) |
| 21 | stroke-remove | page id, stroke id |
| 22 | note-property | key string, values list |
| 23 | page-property | page id, key string, values list |

An id is its 16 RFC 9562 bytes, most significant first. A string is u16 byte length + UTF-8. f32 is
IEEE 754 binary32. A template is u8 0 for null, or u8 1, id string, u8 count, count × (name string,
value f32), params in the order §6 lists them. A device is its id, name and model, each a string. A
list is u8 count + strings, as in §7.2. Op values do not overlap §4.3's type bytes.

The magic's last byte is the format's version. A log of another version is refused, not truncated,
and is left unaltered.

A reader stops at the first frame that is short, fails its CRC, does not decode, or whose seq is not
one greater than the last; everything before it is the log. What follows is not part of the log.

`headHash`: `h(n) = SHA-256(h(n-1) ‖ body(n))`, `h(0)` = 32 zero bytes. The encoding is canonical: a
replica holding JSON Lines (§4.1) re-encodes each record to its body to compute the chain, which holds
because §4.1 floats are shortest round-tripping binary32.

## 5. On-disk form

A Digital Note is a notebook, a container of page blocks (`.meta` `type: notebook`, `kind:
digital-note`) of two files beside its **source** asset in the same directory: its `.meta`, which
holds its facts, and `{uuid}.notebook`, which holds its pages. Neither carries ink.

A Digital Note is held in the Digital Ink category, `{root}/digitalink/{uuid}/`, which
keeps no version history: a save writes no snapshot, the note has no versions, and an address pinned
to a version of it (`sieve://{container}?version={n}`) is not found. The `.meta` `version` moves on
every write of `{uuid}.notebook`, and only then: a write of the facts alone writes the `.meta` alone. A
note found in `{root}/blocks/digital-note/` is moved there whole at startup; a `.history` directory
it brings is neither read nor removed.

A note stored before a notebook had a type of its own is `.meta` `type: block` with its pages in
`{uuid}.block`. At startup, after that move and before anything reads a note, each one is retyped
where it lies (`FileStore.Retype`): `{uuid}.block` is renamed `{uuid}.notebook`, then the `.meta`
`type` is rewritten `notebook`; nothing else in either file changes. A note already of type
`notebook` is left alone, one whose `.meta` still says `block` after its content was renamed is
finished, and one that cannot be retyped is logged, keeps its type, and is not read as a notebook.

**Facts.** A note's facts are `.meta` keys, every value a string, a number in decimal and a nested
value one key holding JSON. Each is written for every note, `""`, `null` or `{}` when it has none,
but `note_source_asset`, which is written when the note is created:

| `.meta` key | |
|---|---|
| `note_title` | the note title |
| `note_created` | the header's `created`, RFC 3339; `""` before any header |
| `note_page_aspect` | the header's `pageAspect` |
| `note_template` | the header's `template`, `{"id", "params"}` with params by name, as JSON; `null` for none |
| `note_device`, `note_device_id`, `note_device_model` | the header's `device`: its name, id and model |
| `note_type` | the note's `type` property when it has exactly one, otherwise `""` |
| `note_period` | its `period` property when that is a `YYYY-MM` month, otherwise `""` |
| `note_properties` | every note property, as one JSON object of key to list of strings, keys ascending |
| `note_companion` | the companion's identity (the GATT `identity` value) |
| `note_source_id` | the companion's note id |
| `note_synced_seq` | the `seq` of the last record of the source the note describes; the source holds at least that far, and the note may lag it between saves |
| `note_source` | `strokes` |
| `note_source_asset` | the source asset's absolute address, `sieve://{container}/{key}` |
| `note_named_by` | `tablet` for a diary chunk (see **Description**) |

`note_pages` (how many page entries `{uuid}.notebook` holds) and `note_whiteboard` (`true` when one is
unbounded) are counts read off the pages, not facts, written with `{uuid}.notebook`. So a listing, a
diary's chunks found by `note_type` and `note_device_id` and ordered by `note_period` and
`note_created`, reads `.meta` alone. The container's uuid is its own, Sieve's (`ident.New`), never
the companion's note id.

**`{uuid}.notebook`** is one YAML map, `kind: digital-note` first, then `pages`: the note's page
entries in order, a list of `{id, template, bounds}` each with `name` when the page has one and the
page attrs below when Sieve has derived them. It holds no `id` and no facts.

A note stored before its facts were its `.meta` holds them in its content file beside its pages
(`id`, `title`, `note`: the header with the pages under `note.pages`, `note_device`,
`note_companion`, `note_source_id`, `note_synced_seq`, `source`). Such a note is read with those facts
laid into its `.meta` where it lacks the key, and is written in the shape above at its next write,
or at startup, when every note still in that shape is written once.

**Pages.** Each entry of `pages` is a block of kind `ink-page` whose id is the tablet's page id
(a UUID; an entry whose id is not one, is the nil UUID or repeats an earlier entry's is skipped). Its
`id`, `template`, `bounds` and `name` are the log's, rebuilt by replication on every save. These are
Sieve's, derived from the page and carried across every rebuild for a page the log still holds; a page
the tablet removes loses them:

| page attr | written by | |
|---|---|---|
| `origin` | `InkPageKind.Place` | the page's own address in its notebook, `sieve://{note}/{pageId}`; written from the ids alone, it never changes |
| `strokes` | `InkPageKind.Place` | the absolute address of the page's own log, `strokes-{pageId}.jsonl` (`PageLogs`) |
| `image` | `PageImages` | the absolute address of the page's image, `page-{pageId}-{key}.png` |
| `drawing` | `PageDrawings` | the absolute address of the SVG a view drew of the page, `drawing-{pageId}-{key}.svg` |
| `transcript` | `PageTranscripts` | the transcript: `prose` and `diagram` blocks as elements, in the page's order, ids minted by `ident.New` |
| `transcript_key` | `PageTranscripts` | the page key the transcript is of; a page that has it is transcribed, even when nothing was found on it |
| `tags` | `PageTranscripts` | the words the page is found by, answered with its transcript: a list of lower-case strings, absent when it has none. Sieve's own; never sent to the tablet |
| `status` | the page's job (its transcription); replication sets it due | `PENDING` waiting to be transcribed, `DISPATCHED` being transcribed, `COMPLETE` with no job, `ERROR` or `TIMEOUT` failed; absent is `COMPLETE` |
| `error` | the page's job | what the last failure said |
| `createdAt` | the page's job | when it was last asked for |

A page stored with `transcript_status` and `transcript_error` is read with them as its `status` and
`error` (`running` `DISPATCHED`, `ready` `COMPLETE`, `stale` `PENDING`, `failed` `ERROR`) and is written
so at its next write, or at startup.

The log's attrs are replication's to write, the page attrs Sieve's; every writer goes through
`NotebookService.Update`, so none loses what another wrote.

- **StrokeBasedNote:** the source is `strokes.jsonl` (§4.1).
- **FileBasedNote:** the source is the PDF or PNG a producer delivered.
- A committed record is appended to the source first, then sent to an open lens. Points of
  the live feed go to an open lens only and never to the source.
- The catch-up cursor is the `seq` the source replays to: replication resumes with `OPEN {noteId,
  haveSeq}` from there. `note_synced_seq` is a copy of it and is never ahead of the source.
- During a catch-up — from a `HEAD` past the cursor to that note's `DONE` — the records that arrive
  are kept outside the library, and the source is published at `DONE` in one write: the whole
  source for a note that had none, otherwise one append. Until then the source, the cursor a view
  reads and `note_synced_seq` stand where the catch-up began; a note with no source yet is shown as
  syncing.
- A source found damaged — a write that leaves it the wrong length, a replay that ends short of
  `note_synced_seq`, staged records that do not replay to the cursor — is rewound: kept whole as
  `strokes.aside-N.jsonl`, cut to its last good record, `note_synced_seq` set there, and the note
  opened again with `OPEN` from it. A chain that does not hold against `HEAD`, a `REFUSE` `ahead`
  and a Resync asked by hand rewind it to no record.
- `note_device`, `note_device_id` and `note_device_model` are copied from the `note-header` and never
  edited. They say which device a note came from; `note_companion` remains the companion's identity
  on the link.
- One Sieve holds at most one live container per `(note_companion, note_source_id)`.
- **Unknown op.** A note whose catch-up meets an op this Sieve does not know keeps its records before
  that one staged and unpublished, as after a lost link; its source and `note_synced_seq` stay where
  the catch-up began, and a Sieve that knows the op takes it up from there.
- **Description.** What Sieve says of a note is kept in `.meta` beside its facts: `display_name`
  (its name), `summary`, `tags` (its keywords, a comma within one written as `;`), `note_keywords`
  and `note_categories` (JSON arrays of strings, as described), `note_meta_seq` (the `seq` the
  description is of), `note_meta_sent_seq` (the `seq` of the description last sent as `META`) and
  `note_named_by`, whose only written value is `hand`, for a name a person gave, kept as
  `display_name` and sent as `META` `title`. Who names a note is read from what its `.meta` holds,
  in this order: a person when `note_named_by` is `hand`; otherwise its tablet when it is a diary
  chunk (`note_type` `diary`), or its `named-by` property is `user` and its `note_title` is not blank;
  otherwise the describer. A title with no `named-by` mark, such as the `Untitled dd/MM` the tablet
  writes for a new note, does not name the note: the describer does, as for a note written before
  the tablet marked titles. A note named by its tablet is shown by `note_title`, has no
  `display_name` read, and is sent with an empty `title`. Except for a diary chunk, which is never
  described, the describer still writes the rest. `note_title` stays what the tablet wrote. What a person does to the name on the companion takes it back from
  a person who named the note in Sieve, removing `note_named_by` and `display_name`: a title that
  is not blank, is marked `named-by` `user` and is new (it differs from the one held, or the one
  held was not marked), and the mark removed, which hands naming back to the describer. The title
  and its mark may arrive in either order. The same marked title again, as a template change sends
  it, and an unmarked title over one never marked do not. Only a diary chunk is not renamed in Sieve; any other note is renamed by hand, and a
  blank rename hands naming back to the tablet's title when it is marked, otherwise to the describer.
- **Transcript.** A page is transcribed when the reader asks and, while `ink.auto_transcribe` is on
  (the default) and an AI is configured, without being asked when it is due: when its note settles, a page written on since
  and one waiting to be transcribed again, and a page the reader stays on. Its transcript is kept in its
  page (the table above), with the page key it is of: 16 hex digits of a SHA-256 of what is on the page
  — its ink, template, bounds and heading (§6) — `StrokeBasedNote.PageKey`, as for its image. A
  PlantUML diagram's SVG is the asset `transcript-{pageId}-{key}-{blockId}.svg`, and the block's
  `svgAsset` is its absolute address; an SVG the page no longer holds is deleted. A page whose
  `transcript_key` is its key now is never transcribed again. Writing on a page whose job has ended
  (a stroke, its template or a property), or on the note's header or properties, sets it due:
  `PENDING` when it holds a transcript, which it keeps until the new one lands, otherwise no status. Older Sieves kept a transcript as
  `transcript-{pageId}-{key}.json`; such a file is moved into its page and deleted when a library opens.

## 6. Templates

A template is data, never an image: `TemplateRef = {id, params}`, lengths in page units.

| id | params |
|---|---|
| `blank` | none |
| `ruled` | `spacing`, `margin` (optional) |
| `grid` | `spacing` |
| `dots` | `spacing` |

An unknown id is drawn as `blank` and the page is marked "unknown template".

A template is drawn under the strokes, in `#888888`, from these rules. Positions are in the §8 grid
(1404 units across a page), with `round(p · 1404)` for a position p in page units.

- `ruled`: a horizontal line at every y = k·spacing. When `margin` is present and above 0, a vertical
  line at x = margin + k (one per page width). Absent or 0 draws no vertical line.
- `grid`: horizontal and vertical lines at every k·spacing.
- `dots`: a dot at every crossing of (k·spacing, l·spacing).
- A line is 1 grid unit wide, covering c to c + 1 from its position c, across the page's full extent.
  A dot is a disc of radius 3 grid units (2.1368e-3 page units) centred on its position.
- A missing or zero `spacing` draws no marks. k and l are all integers: a fixed page shows those inside
  it, and an unbounded page tiles without end, into negative coordinates, on the plane's own origin,
  so marks never move with the viewer's window.
- A mark is drawn where its extent overlaps what is shown: a line at the far edge of a fixed page lies
  outside it, and a dot centred on an edge is drawn and cut by it.

**Heading.** A page of a note whose `type` is `diary` (§3) and whose `name` is a valid ISO date
`yyyy-MM-dd` is headed with that date; every other page has no heading. Both sides draw it wherever
they draw the page's template.

- The text is the date in full in English: weekday, day of the month with no leading zero, month,
  year — `Saturday 21 November 2026`. It is the date itself, never relative ("Today"), and its names
  are English whatever the viewer's locale.
- From the template the page is drawn with: s is its `spacing` when above 0, otherwise 0.05; m is its
  `margin` when its id is `ruled` and the margin is above 0, otherwise 0. A page on a blank, unknown or
  spacing-less template is headed as if ruled at 0.05 with no margin.
- The text's left edge is at x = m + 0.02, its baseline at y = 0.8·s, its size 0.55·s, all in page
  units. It is black (`#000000`), in a regular-weight sans-serif face. Glyph widths follow the face
  and need not match between sides; position and size MUST. The SVG names the face `sans-serif`; a
  Sieve view draws it in the reader's interface font.
- It is drawn above the template's marks and below every stroke. It is print, never a stroke: it is
  not in the log, not sent over the link, not selectable or erasable, and not counted or exported as
  a stroke. A page whose name changes or is cleared is drawn with its new heading or with none.

The companion offers these presets:

| name | id | params |
|---|---|---|
| blank | `blank` | |
| ruled (default) | `ruled` | spacing 0.05, margin 0.12 |
| ruled, no margin | `ruled` | spacing 0.05 |
| narrow | `ruled` | spacing 0.038, margin 0.12 |
| narrow, no margin | `ruled` | spacing 0.038 |
| grid | `grid` | spacing 0.04 |
| dots | `dots` | spacing 0.04 |

## 7. Transport

- **Roles.** Companion = BLE peripheral and GATT server; Sieve = central.
- **Reserved UUIDs.**

  | UUID | |
  |---|---|
  | `a378dfef-96d7-4aa8-a37f-3bd6e376da00` | Sieve ink service, advertised |
  | `a378dfef-96d7-4aa8-a37f-3bd6e376da01` | `psm`: read, u16 little-endian |
  | `a378dfef-96d7-4aa8-a37f-3bd6e376da02` | `identity`: read, UTF-8 |
  | `a378dfef-96d7-4aa8-a37f-3bd6e376da03` | `offer`: read + notify, UTF-8 `library/{catalogue}`, `catalogue` an unsigned decimal |

- **Advertisement.** The advertisement holds the service UUID. The scan response holds service
  data on that UUID: `catalogue` u32 LE. No device name fits the 31-byte legacy limit.
  `catalogue` changes on Sync now, and a scanning Sieve seeing a change should connect at once.
- **Identity.** `identity` is a stable random UUID string minted once per install, and is what
  `note_companion` holds.

- **Channel.** An LE L2CAP connection-oriented channel opened by the companion with the
  *insecure* listener (`listenUsingInsecureL2capChannel`). The PSM is dynamic: Sieve MUST
  read `psm` on every connect and MUST NOT cache it.
- **SDU size.** No SDU on the channel is larger than 4096 bytes. Sieve advertises that as its
  receive MTU; the companion writes a longer frame as successive SDUs of at most 4096 bytes. A
  frame is a run of bytes on the stream and may span SDUs. Android delivers larger SDUs with
  bytes altered.
- **Link priority.** Once the channel is accepted, the companion MUST open a GATT client
  handle on the same link and request `CONNECTION_PRIORITY_HIGH`. Requested earlier, it is
  overridden.
- **Matching.** Sieve matches a companion by the service UUID, never by its address, which
  is a resolvable private address that changes when the tablet's adapter restarts.
- **Bounds.** Sieve MUST bound its GATT connect on every platform; a stack may never answer.

### 7.1 Pairing and session

- **Key.** 16 RFC 4648 base32 characters, decoding to 10 bytes; whitespace, hyphens and case are
  ignored. It never travels.
- **`sieveId`.** Lowercase hex of the first 8 bytes of `HMAC-SHA256(key, "sieve-id")`. The name a
  Sieve is paired under is a local label.
- **Proofs.** Sieve: `HMAC-SHA256(key, cNonce ‖ "sieve")`. Companion:
  `HMAC-SHA256(key, sNonce ‖ "companion")`. The companion checks Sieve's proof before any ink moves.
- **Session key.** `HKDF-SHA256(salt = cNonce ‖ sNonce, ikm = key, info = "sieve-ink session v1", L = 32)`.
- **Sealing.** ChaCha20-Poly1305 with no AAD. The nonce is direction u32 LE (0 companion→Sieve,
  1 Sieve→companion) then counter u64 LE, starting at 0, one per sealed frame per direction.
- **Framing.** `length u32 LE, payload`: the plaintext frame or ciphertext + tag.
- **Limits.** 256 bytes before proof, 64 KiB from a proved Sieve, 16 MiB + 1 KiB from the
  companion; sealed frames get 16 more for the tag. Over the limit drops the link. A peer has
  10 s to prove, or the link drops. One connection at a time; a second is turned away.

### 7.2 Frames

All integers little-endian. An id is 16 RFC 9562 bytes; a string is u16 + UTF-8; a list is u8
count + strings; a seq is u32, at most 2³¹−1. Everything after `OK` is sealed.

| type | name | direction | fields |
|---|---|---|---|
| 32 | CHALLENGE | C→S, clear | `version` u8 (2), `cNonce` 16 |
| 33 | HELLO | S→C, clear | `sieveId` string, `sNonce` 16, `proof` 32 |
| 34 | OK | C→S, clear | `proof` 32 |
| 35 | REFUSE | C→S | note id (nil if none), `reason` string; clear only answering HELLO |
| 36 | LIST | S→C | |
| 37 | NOTES | C→S | `count` u32, count × (note id, `title` string, `pages` u32, `headSeq` u32) |
| 38 | OPEN | S→C | note id, `haveSeq` u32 |
| 39 | HEAD | C→S | note id, `headSeq` u32, `headHash` 32 |
| 40 | OP | C→S | note id, the record's log frame (§4.4) |
| 41 | ACK | S→C | note id, `seq` u32 |
| 42 | DONE | C→S | note id |
| 43 | META | S→C | note id, `title` string, `keywords` list, `categories` list, `summary` string, `asOfSeq` u32, `namedBy` string |
| 44 | OPEN-NOTE | S→C | note id, page id; a nil page id = the companion's own choice of page |
| 45 | LIVE | C→S | note id, page id; both nil = no note live |
| 46 | INK | C→S | one or more whole §4.3 records |

`REFUSE` reasons: `refused`, `not-offered`, `ahead` (`haveSeq` is past the head),
`not-foreground`. A companion accepts only `HELLO` before proof, and only `LIST`, `OPEN`, `ACK`,
`META` and `OPEN-NOTE` after it; anything else drops the link, as does a frame of the wrong
length: `OPEN-NOTE` is always 1 + 16 + 16 bytes, and one carrying a note id alone is malformed.

### 7.3 Behaviour

- The companion sends `CHALLENGE` on accept.
- A companion answers a note's requests in the order it reads them: `HEAD` or `REFUSE` for an
  `OPEN`, `LIVE` or `REFUSE` for an `OPEN-NOTE`. A `REFUSE` names the note and not the request,
  so that order is how a Sieve tells which request was refused.
- `OPEN-NOTE` asks the companion to show the note at the page it names. A page the note has: the
  companion opens the note at it, or turns to it when the note is already in front, and stays
  put when it is already shown. A nil page id, or a page the note does not have: the companion
  opens the note at the page it would open it at by itself, and a note already in front does not
  move.
- A companion answers every `OPEN-NOTE` it does not refuse with `LIVE` naming the note and the
  page now shown, also when nothing moved.
- `LIVE` names the note and page being written, and is sent only for notes this Sieve receives.
  After it names a note, the Sieve sends `OPEN` with its cursor; committed records then keep
  following after `DONE` until the note stops being live, and `OPEN` is needed again next time.
- A Sieve ignores `OP` and `DONE` of a note between sending `OPEN` and receiving its `HEAD` or
  `REFUSE`.
- `NOTES.title` is the log header's title. A title one Sieve gave is never sent to another.
- A companion may send `NOTES` unasked when a note changes outside the live one, as when it is
  renamed or moved. A Sieve takes it as it takes the answer to `LIST`.
- `META`: title at most 512 bytes, summary 4 KiB, at most 64 terms of 128 bytes. It is dropped if
  the note was not offered on this connection, over limit, past the known head, or the Sieve's
  tick is off, or if it breaks the `namedBy` rule. An older `asOfSeq` does not replace a newer one.
- `META.namedBy` is `ai` (the describer's name) or `user` (a name a person gave in Sieve), exactly
  and case-sensitively, and is empty exactly when `title` is empty. `user` is the same word as the
  note property `named-by`'s value: it means a person, on whichever side. A `META` that breaks the
  rule (another word, a title with none, none with a title) is dropped and the link stays up, as one
  over its limits is; a frame of the wrong length drops the link, as any malformed frame does. The
  companion keeps one description per Sieve, the latest, so a Sieve sends `user` for as long as a
  person's name stands there. A note its companion names is described with an empty title and an
  empty `namedBy`. A diary chunk is not described; one that was previously sent a description is
  sent one `META` with an empty title, `namedBy`, summary, keywords and categories, and none after.

## 8. Rendering

Sieve's renderer is the only implementation; SieveInk draws with the Onyx engines. All
lengths are in page units unless marked as grid units.

**Grid.** Outlines are computed and emitted in a grid of 1404 units across the page (the
Note Air 2's pixel width), as `viewBox="0 0 1404 round(1404/pageAspect)"`. The grid is
required because the outline algorithm's thresholds are absolute.

**Widths.** Nominal class widths `n(1) = 0.0012`, `n(2) = 0.0024`, `n(3) = 0.0045`. Tilt
has no effect on any rule.

| tool | drawn width at pressure p |
|---|---|
| pen | `(0.002991 + 0.76·n) · (0.5 − 0.75·(0.5 − p)) / 0.8375` — so `0.002991 + 0.76·n` at p = 0.95 |
| pencil | `0.002991 + 1.09·n` at every pressure |

(0.002991 is 4.2 grid units.)

**Pen.** One outline per stroke: perfect-freehand 1.2.3 `getStroke` over
`[x·1404, y·1404, pressure]` with `size` = the pen width at p = 0.5 in grid units,
`thinning 0.75, smoothing 0.5, streamline 0.3, simulatePressure false, last true`. Fill black.

**Pencil.** The stroke is cut into chunks: for i = 0, 10, 20, … the points
`max(0, i−1) .. i+10` (inclusive), skipping a chunk of fewer than two points. Each chunk is
one outline: `size` = the pencil width in grid units,
`thinning 0, smoothing 0.5, streamline 0.2, simulatePressure false, last true`, start and end
`{taper: 0, cap: true}`. Filled with the tone of its mean pressure p̄.

**Tone** is grain density: a pencil's pressure changes how much of its width is covered, never
the width. The tablet covers a fraction p̄ of a chunk with one-pixel black grains. Sieve covers
`1 − (1 − p̄)^(1/1.3)` with grains of `#4d4d4d`: a screen's black on white is a harder contrast
than the tablet's, so black grains read darker and coarser there than the same grains on the tablet. A chunk's band is the one of the keep
fractions `0.04, 0.1, 0.17, 0.25, 0.35, 0.47, 0.6, 0.73, 0.87, 1` nearest that coverage (the
lighter of two as near). Each band is one group filled with one pattern, and all its chunks
are one path: a renderer pays for every element a pattern fills, so the cost of a page must
not follow its chunk count. The tone is geometry, never a filter: a filter is rasterised at
the display's pixel size, so its grain changes with zoom, while a pattern scales with the page.

```
<pattern id="ink-b{i}" patternUnits="userSpaceOnUse" width="96" height="96">
  <path stroke="#4d4d4d" stroke-width="1" d="M{x} {y}.5h{n}m{gap} 0h{n}…M{x} {y}.5h{n}…"/>
</pattern>
```

The tile is 96 grid units square and a grain is one unit cell of it. One grain field serves
every band: a value for each cell, row by row (x within y), from mulberry32 with state t
starting at the seed `1000`:

```
t = (t + 0x6D2B79F5) mod 2³²
z = imul(t ^ (t >>> 15), 1 | t)
z ^= z + imul(z ^ (z >>> 7), 61 | z)
rnd = ((z ^ (z >>> 14)) >>> 0) / 2³²
```

Band i (keep fraction k) paints the cells whose value is under k, so a darker band holds every
grain of a lighter one, and passes laid over each other show the darkest of them, not their
sum. Its path is stroked one unit wide along each row's centre line: for each row holding a
painted cell, `M{x} {y}.5h{n}` for its first run of n painted cells starting at x, then
`m{gap} 0h{n}` for each later run, gap being the unpainted cells before it. The last band
(k = 1) paints every cell.

**Document.** In paint order: a white background; group `ruling`, `<g data-ink="ruling">`, holding the
page's template marks (§6) and then, when the page has one, its heading (§6) as
`<text x y font-size font-family="sans-serif" fill="#000000">`, its position and size in grid units to
one decimal; group `pen`; groups `b0`…`b9`, each filled
with pattern `ink-b{i}`; group `live`. Each group is `<g data-ink="{name}">`; `pen` carries
`fill="#000"` and `b{i}` carries `fill="url(#ink-b{i})"`, which every path in it inherits. A
pen stroke is `<path data-stroke="{id}">`. A band's group holds one `<path>` and no more: its
`d` is the path data of every chunk in the band, strokes in page order and each stroke's chunks
in stroke order, one closed subpath after another; a band with no chunk is an empty group. A
pencil stroke therefore has no element of its own.

**Window.** An unbounded page is drawn through a window, a rectangle `x0 < x1`, `y0 < y1` of the
plane in page units: the `viewBox` is the window in grid units, `x0·1404 y0·1404 (x1−x0)·1404
(y1−y0)·1404` (each to one decimal), with `width` and `height` its two sizes; the white background
is a `<rect>` filling exactly that box; and strokes and the ruling are placed on the plane, so they
do not move when the window does. A fixed page is drawn with no window.

**Path data.** For an outline o₀…oₘ: Douglas–Peucker with tolerance 0.25 grid units, vertices
snapped to multiples of 0.2 and consecutive duplicates dropped; then `M o₀`, a quadratic with
control o₀ to mid(o₀,o₁), and a smooth quadratic (`t`) through each following midpoint, so each
vertex is its segment's control point; closed with `z`. Coordinates after the first are
relative, in tenths, with no redundant zeros or separators. Fewer than three vertices draw
nothing.

**Live.** A stroke under the pen is drawn in the `live` group from the points so far: a pen
stroke exactly as it will commit; a pencil stroke as `<g data-stroke="{id}">` of one `<path>` per
band it touches, lightest first, each with `fill="url(#ink-b{i})"` of its band and the path data of
its chunks there, toned from its first points. A chunk all of whose points (`max(0, i−1) .. i+10`)
have arrived is exactly the outline, in exactly the band, it commits with, so it is computed once
and kept; only the last chunk, still growing, may differ, and a view may hold it in a path of its
own after the bands'. At END the live markup is replaced by the committed markup, which draws the
same.

## 9. Conformance set

`docs/design/specs/assets/` holds the fixtures, one directory each:

| file | |
|---|---|
| `boox-page-strokes.json` | a page as SieveInk exports it (§4.2) |
| `boox-page-strokes.svg` | what the renderer MUST emit for it, byte for byte |
| `boox-tablet-render.png` | what the tablet drew; the look-and-feel reference, judged by eye, never diffed |

Current set: `2026-10-31-boox-test-page`, `2026-11-02-live-page`,
`2026-11-02-width-tilt-pressure-ladder`, `2026-12-17-pencil-shading`, the page the pencil's width and
tone are fitted to, and `2026-11-21-diary-page`, a diary page named by a date on
the default ruled template, whose SVG carries its heading; it was assembled rather than written, so
has no tablet render. `frontend/test/ink-renderer.test.js` pins every SVG. A change that alters any
fixture's SVG is a contract change and lands with this document and the regenerated SVGs in the same
commit. SieveInk's obligation is to export pages
faithfully; it has no SVG to match.
