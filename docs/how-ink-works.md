# How ink works in Sieve

A map of Sieve's side of SieveInk companions: what each type in `sieve/ink/` is and does, and
which views draw a Digital Note. The wire, the records and the rendering rules are
`docs/ink-contract.md`; this file names the Go and JS that implement them.

Related: the sidebar's Notebooks and Diary items are in `docs/how-the-sidebar-works.md`; the ink
lens and the ink renderers are in `docs/frontend-packages.md` (§ `lens/ink/`, § `renderers/`).

## 1. Packages

| Package | What it is |
|---|---|
| `sieve/ink/` | `InkService` and everything below. Sits beside `block/processors`: it imports `services/`, `domain/` and `block/` (for its kind), and nothing above it but the composition root imports it. |
| `sieve/ink/link/` | The replication protocol of `docs/ink-contract.md` over any `io.ReadWriter`: pairing key and proofs, sealed frames, records and their codecs, live feed, `Session`, `ScriptedCompanion` for tests. Imports no Sieve or Bluetooth package; pins SieveInk's vectors file (`vectors_test.go`). |
| `sieve/ink/radio/` | `Radio.Dial` → `Link`: Bluetooth per platform, a TCP radio for development and tests. The only package that imports Bluetooth, pinned by its import-walk test (`imports_test.go`). |

## 2. InkService

`InkService` = dial → replicate → follow. It holds the link state and its listeners, the
Settings → Notebooks status, and page export.

## 3. Replication: NoteReplicas

`NoteReplicas` holds a companion's notes as notebooks (`domain.Notebook`), written through
`services.NotebookService`. Each replica is
following, catching up or rewound.

- **Catch-up** (a HEAD past the cursor, to its DONE) is staged by `NoteStaging` in
  `os.TempDir()/sieve-ink/{uuid}.jsonl`, outside the library. It is resumed after a lost link and
  published at DONE in one write — the whole `strokes.jsonl` when there was none, else one append.
  Its records are heard only then; a first log is heard as `LogRestarted`.
- **Damage** rewinds the replica to its last good record. Damage is: a write leaving the log the
  wrong length, a replay short of the `.meta`'s `note_synced_seq`, staged records not reaching the
  cursor.
- **A chain mismatch, a `REFUSE` ahead, and `InkService.Resync`** rewind it to none. The damaged
  log is kept whole as `strokes.aside-N.jsonl` and the note is opened again from where it then
  stands (`link.ErrRewound`, `Session.Reopen`).
- **Resync** is `POST /api/ink/notes/{uuid}/resync` and Resync on the notebook menus. It answers
  `ErrNotOffered` unless the note's tablet is connected and lists it.

### Sync jobs

Every sync is a job on the `JobTracker` (`syncJobs`, category `ink-sync`), its tab spinning,
labelled Syncing/Repairing/Resyncing {name}. Progress is `done / total` = the record's seq of the
HEAD's, through `JobTracker.Update`. A job is queued when NOTES lists the note behind, active from
its HEAD, and finished at publish, at a `REFUSE` not ahead, and at the session's end.

### A record of an unknown op

A record of an op this Sieve does not know parks its note for the session (`link.ErrUnknownOp`,
`Observer.Parked`): nothing more of it is taken, the link and every other note carry on, and
Settings shows it as needing a newer Sieve.

## 4. The kind and the log

- **`domain.Notebook`** — the notebook, a container: its `.meta`, which holds its facts, and its
  pages, which its content file `{uuid}.block` holds alone (contract §5). It is not a block and has
  no processor; `digital-note` is its container kind, not a registered block kind. Its facts are
  `.meta` keys written by `domain.NotebookFacts.Meta` and read through `domain.NotebookMeta`'s typed
  readings (title, created, page aspect, template, device, properties, type, period, provenance,
  source asset); `note_pages` and `note_whiteboard` are counts read off its pages
  (`Notebook.PageCounts`), written with the content file. `LoggedNotebook` (`logged_notebook.go`)
  is a notebook as the tablet's log gives it at one cursor: it builds the facts, as `.meta` values,
  and the `ink-page` blocks a `Notebook` is rebuilt from. A notebook whose content file still holds
  its facts beside its pages is migrated as it is read (`domain.NotebookMigrator`, run by
  `NotebookService`), written in the new shape at its next write, and every such notebook is written
  once at startup (`NotebookService.MigrateStored`). A notebook is born in
  `domain.DigitalInk`, `{root}/digitalink/{uuid}/`, a category that keeps no version
  history. A write of its pages still moves the `.meta` version, which is the optimistic lock, but
  writes no snapshot, and a write of its facts alone writes its `.meta` alone and moves none; a note lists no versions and an address pinned to one (`?version=n`) is not found.
- **Startup move.** `FileStore.MoveFolder`, called from `app.go` on every library open after
  `MoveFromMachineFolder(domain.Blocks)`, moves each note still in `{root}/blocks/digital-note/` to
  `digitalink` whole, by one rename, with its log, page images, transcripts and any `.history`
  directory, which is then neither read nor removed. What cannot move stays and is logged.
- **`StrokeBasedNote`** — the replay of a `strokes.jsonl` log: the note's and each page's
  `Properties` (contract §3: last record wins, unknown keys kept, a page's `name` among them) and
  its §4.2 export page.
- **`LivePen`** — live records as marks in page units.

## 5. Notes held open for views

- **`OpenNotes` / `OpenNote`** — the notes held open for views, each held by the destinations
  (sockets) that asked its pages. An open note answers pages and hands out stroke changes at the
  seq it reflects, and is restarted when its log is rewound or first published.
- **A page of a note with no published log** is refused as `syncing` (`ErrSyncing`,
  `protocol.InkPageSyncing`). The socket is kept as a holder so the restart reaches it. The page,
  transcript and live views show this as a `SyncingPanel` (`renderers/syncing-panel.js`) until
  that restart.
- **`PageDrawings`** — the SVG a view drew of a fixed page, kept as the asset
  `notebook-{page}.svg` beside the log and rewritten in place. It is handed back in place of the
  page while the note's key and the asking renderer's version are the ones it was made at. The key
  is the SHA-256 of the log's bytes, with their length and last seq; `OpenNote` checks it without
  replaying the log.

## 6. The Live view

`LiveView` is the tablet's live view as a container of its own, kind `ink-live`. Its uuid is
minted per run and stored nowhere. It is the Router's source for that uuid from the first live
note until `LiveGrace` (30 s) after the last. Its attrs name the live note, page and waiting state
beside that note's `note`/`note_device`. It is offered by name to a search that is not
durable-only.

## 7. Finding notes: Notebooks

`Notebooks` is the Router's source for Digital Notes, registered after the documents. Notes are found by name, summary and keywords/categories, read from `.meta`
(`InkService.searchNotebooks`), and, when a search asks for content and has terms, by the text of each
page's transcript, read from the block through `block.Registry.TextBearers` one page at a time; a content
hit's `Detail` is `Page n[, name] · {text around the match}`, cut by `SearchCriteria.Snippet` as a
document's is, and its `At` is that page's address, `sieve://{note}/{page}`, while its `URI` stays the
note's. The sidebar opens such a hit with `openAddress(At, query)`, and the lens shows that page in its
transcript at the first block holding the query. Each search parses every notebook's block (`BenchmarkNotebooks_SearchContent`). A note
is resolved from the notebook itself: `sieve://{note}` answers its name, summary and assets, and `sieve://{note}/{leaf}` a page or an asset of it, looked up by `block.ContainerLeaves`
over its pages. A notebook has no root block, so its own uuid is no leaf of it, and a pinned address
is not found. Both grains read as their transcripts' markdown. An open note offers find over every
page's transcript (its session holds text), and neither replace nor spelling, since it is read-only; the result is in page
order, and a page's changes raised by the session re-inspect it.

## 8. Naming

- **`NoteNamer`** names a settled note: no record for `ink.settle_seconds` (default 5 min), live or
  not, counted across a restart from its `.meta`'s `modified`, which a write of its pages moves. It runs ONE AI-pool job showing the
  model the note's first eight page images through `AIService.DescribeNote` (prompt `note-meta`),
  keeps the answer in `.meta` and sends it to the tablet as `META`.
- **The settle clock is shared.** The namer hands each settled note to the `SettledNoteListener`
  given to `OnSettled` (`PageTranscripts`, §9), with the seq it was last handed on at, once per seq the
  log moves to, on a watermark of its
  own (`namedNote.transcribed`) so a note named by hand before it settles is still handed on. A
  hand-off answered `false` is tried again after its own retry pause. A note first found at start
  counts as handed on up to the seq its stored description is of.
- **`NameNow`** names one at once: `POST /api/ink/notes/{uuid}/describe`, the `ink-describe` frame,
  the notebook menus and the Meta panel's button.
- **The Meta panel's times** (`InkService.Notebook`). *AI described* and the CLI are the run the
  description recorded. *Last written* is the note's created time plus the newest `startMillis` in its
  log (`link.NewestStart`), the tablet's clock; no record but a stroke carries a time, so an erasure, a
  rename or a template moves nothing.
- **`InkService.Rename`** is a name given by hand (Rename… on the notebook menus,
  `POST /api/ink/notes/{uuid}/rename`, `.meta` `note_named_by: hand`). The namer and `NameNow` keep
  it while describing the rest; it is sent as `META` as the AI's is. A blank one hands naming back.
- **A note whose `type` is `diary`** is named by its tablet (`note_named_by: tablet`, `NamedBy`):
  described as the rest are, its `META` title empty, Rename refused (`ErrNamedByTablet`) and not
  offered.

## 9. Transcripts

A Digital Note's pages are its blocks: `domain.Notebook` holds one `ink-page` block per entry of
its content file's `pages`, and `InkPageKind` (`ink_page_kind.go`) is a `BlockParent` answering a page's
`transcript` elements, as `ai-block` answers its answer. A page is not a `TextBearer` or
a `TextUpdater`: its text is its transcript's, which nobody edits. Its markdown, and a note's, is its
transcripts'.

**An open notebook is its pages.** The editor holds it as a notebook session over a
`block.ShadowNotebook`, as a chat is a chat session over a `ShadowChat`: the client gets
one `ink-page` block per page and hears of each by the standard block events. A page's wire shape is
its attrs with every `SteadyAttrs` key present, empty when the page has none (`name`, `image`,
`transcript`, `transcript_key`, `transcript_status`, `transcript_error`), because the client
merges an attrs update and never drops a key. A notebook is written only by its service; on each write the session's `reload` has the shadow
`Adopt` the stored notebook and raises an insert, remove, order or attrs event only for what
changed. The notebook's `.meta`, its facts among it, is the load answer's `meta`, as every
container's is, and its name the answer's `name`. When either changes (`ShadowNotebook.Adopt`
leaves out the keys a write of its pages moves: `version`, `modified`, `note_pages`,
`note_whiteboard`), the reload first tells the workspace, which sends every workspace socket one
`container-updated` read from the store, carrying both whole, which the client takes in place of
what it held. A write of its facts alone writes its `.meta` alone and is told this way alone. It
rides the workspace channel, not the notebook's own, so it is not ordered with the page events:
the lens reads the facts (`lens/ink/notebook-facts.js`) and the pages afresh on every change. A rename or a description kept (`InkService`'s
`metaChanged`) sends it too, whether the notebook is open or not.
`EditorService.Blocks`
answers the pages; the strokes log is held by the notebook itself, through its `note_source_asset`
(`EditorService.OwnHeldAssets`), which is what the Meta panel reads.

A page's retry (`retry-block-job`) reaches its kind through `OwnJobRunner`: `InkPageKind` runs
`PageTranscripts.Transcribe`, refused with nothing stored while no AI is configured. The load
answer's abilities carry `transcribe` and `describe` for a notebook while an AI is configured
(`Notebook.AIAbilities`), fixed while it is open.

**A page goes stale only when its key moves.** For a record that is not a stroke the replica takes
each page's `PageKey` before and after applying it and touches the pages whose key moved; a stroke
touches its page. A rename, a note property or a page name moves no key. `Reconcile` puts back to
`ready` a `stale` page whose `transcript_key` is its key now.

`PageTranscripts` transcribes a page on demand with ONE AI-pool job per page through
`AIService.TranscribePage` (prompt `page-transcript`). Its parts are made prose and diagram blocks
(PlantUML drawn through `PlantumlService`), and the page's `transcript`, `transcript_key`,
`transcript_status` and `transcript_error` are written through `NotebookService.Update`
(contract §5): `running` at the start, `failed` or the transcript `ready` at the end. Then the page's
key is worked out again, and a key the job did not draw sets the page due; checking after the write
closes the race with a flush that saw `running`. A page whose `transcript_key` is its key runs no job.

Replication writes the notebook only through `Update` too, rebuilding it from the log
(`LoggedNotebook.Rebuild`), which carries each page's derived attrs across. It keeps the pages records touched since
its last save and, on each save and timed flush, sets each `ready` or `failed` one due
(`InkPageKind.MarkDue`). Replaying the log on open touches only records past `note_synced_seq`. An
edit passed to `Update` is pure: a page's key is worked out before the call, because `noteLog` takes
the replicas' locks and the replica calls `Update` holding its own.

**Transcribed without being asked.** With `ink.auto_transcribe` on (the default; absent reads as on)
and an AI configured, a page is transcribed when it is *due*: it has ink, no job of it runs here, and its
stored `transcript_status` is absent or `stale` (`PageTranscripts.due`). `ready` costs nothing and
`failed` waits until the page is written on (`MarkDue`) or someone asks. Two triggers ask:

- `NoteSettled`, when the namer hands on a settled note (§8): through the existing `Transcribe`, each due
  page that was written on since the note was last handed on, and each `stale` one. The other pages of an
  old notebook are left for their reader. The first page to transcribe is drawn first; `ErrNoDrawer` (no window) or a drawing that times
  out answers `false`, submitting nothing and marking no page `failed`, so the note stays due.
- `PageViewed`, from the `ink-page-viewed` frame: `DigitalNoteLens` sends it once the reader has
  stayed 3 s on one page in Page view with the window showing. A page written on in a note that has not
  settled since is left for `NoteSettled` (`NoteNamer.beingWritten`). Showing a transcript never starts one;
  thumbnails and the image endpoint never trigger it.

There is no backfill: an old notebook catches up page by page, as it is written in and read.

`PageTranscripts.Reconcile` runs in the background each time a library opens. It moves an older
Sieve's `transcript-{page}-{key}.json` files into their pages, deleting them once stored, names a page's
image file, and sets a page left `running` due. The transcript and its state reach the client as
the page's attrs. `EditorService.NewDocument` copies a transcript into an ordinary note.

## 10. The Diary

The Diary is derived, never stored. `ink.Status.Diaries` groups the synced notes whose
`SyncedNote.Type` is `diary` by `DeviceID` into `ink.Diary` values, chunks ordered by `Period`
then `Created` (the note-header's `created`, the `.meta`'s `note_created`), read from the `.meta` or
the open replica alike.

`InkService.DiaryOn(diary, day)` answers where one opens on a day: the chunk whose month holds the
day, at its last page named the day's date, else its last page; the newest chunk when none holds
it. `GET /api/ink/diary/today?device=` (`protocol.InkDiaryTodayResponse`) asks it for today by
`InkHandler`'s clock. The answer `sieve://{chunk}/{page}` is opened through
`window.sieveWorkspace.openAddress`, which has the note's lens reveal that page.
