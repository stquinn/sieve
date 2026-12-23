# How ink works in Sieve

A map of Sieve's side of SieveInk companions: what each type in `sieve/ink/` and `sieve/notebook/` is and does, and
which views draw a Digital Note. The wire, the records and the rendering rules are
`docs/ink-contract.md`; this file names the Go and JS that implement them.

Related: the sidebar's Notebooks and Diary items are in `docs/how-the-sidebar-works.md`; the ink
lens and the ink renderers are in `docs/frontend-packages.md` (§ `lens/ink/`, § `renderers/`). A
notebook's page is drawn by the `ink-page` kind's renderer, which owns the page's sheet: it asks
for the page, hears the notebook's feed for its strokes and the pen, and pans and zooms it.

## 1. Packages

| Package | What it is |
|---|---|
| `sieve/notebook/` | Everything that turns a companion's notes into notebooks: `NotebookService` (an interface embedding `services.ContainerService`), replicas, staging, page logs, images, drawings, transcripts, the namer, the Diary, `LoggedNotebook`, `StrokeBasedNote`, `InkPageKind`, open notes, the `Notebooks` Router source, the Live view, the sync jobs and the sync policy. Sits above `block/`: it imports `domain/`, `services/`, `block/`, `ink/` and `ink/link/`; only `editor/` and the composition root import it. |
| `sieve/ink/` | `InkService`: the link to SieveInk companions. A leaf: it imports `ink/link/`, `ink/radio/` and the logger, and knows nothing of notebooks. |
| `sieve/ink/link/` | The replication protocol of `docs/ink-contract.md` over any `io.ReadWriter`: pairing key and proofs, sealed frames, records and their codecs, live feed, `Session`, `ScriptedCompanion` for tests. Imports no Sieve or Bluetooth package; pins SieveInk's vectors file (`vectors_test.go`). |
| `sieve/ink/radio/` | `Radio.Dial` → `Link`: Bluetooth per platform, a TCP radio for development and tests. The only package that imports Bluetooth, pinned by its import-walk test (`imports_test.go`). |

### The macOS channel and its threads

On macOS the L2CAP channel's streams live on cbgo's one serial queue, which also delivers every
CoreBluetooth callback. **The channel's streams are closed on the queue that services them, by the
callback that reports their end**: a disconnect (`DidDisconnectPeripheral`), or a stream that ends
or fails, ends the channel (`endableChannel.end`) and closes its streams (`cb_l2cap_close`) in that
callback, once, however many reports come, before any waiting `Read` or `Write` is woken. From then
on no Go thread calls into the streams. A `Close` from Go never closes them: it ends the channel
and cancels the connection, and the session stays known to the central delegate until the
disconnect that cancel causes is reported, which closes the streams as above. If no disconnect
comes within ten seconds, `ink channel streams left open` is logged at warn with the peripheral.
A Go call into the streams and the close on the queue exclude each other, so the queue never closes
a stream a Go thread is inside. Each queue event is logged at info, the close as `ink channel
native close`; each call a Go thread makes into the streams (`read`, `write`, `statuses`) is logged
at debug before it is made, and one answered from the ended cause as `ink channel call skipped`,
so with debug on the log's last lines name the call in flight when a native fault ends the process.

## 2. InkService and the sync policy

`InkService` (`sieve/ink/ink_service.go`, an interface) = dial → run a session → dial again. It dials
a companion over a `radio.Radio`, runs one `link.Session` over each link that opens, and keeps the
link state (`LinkState`), the last session's numbers, and what each companion lists (`Listed`,
`KnownHead`) and offers (`Offering`: `NotConnected`, `Unlisted`, `Offered`, `Withdrawn`). It also
sends `META` to a companion, asks it to open a note (`OpenNote`) and has it send a note again
(`Reopen`). It is handed the `link.Replicas` a session keeps and the `ink.Observer` it tells at
`Start(key, replicas, obs)`, and ends at `Stop()`; it holds no notes and no settings.

The sync policy is `NotebookService`'s (`notebook_sync.go`), and is its `domain.Lifecycle`: `Start` starts ink with the key in
settings when sync is enabled there, minting the key if there is none; `Stop` stops it;
`SetSyncEnabled` and `NewKey` write the settings and stop, start or restart ink to match. Its `syncObserver` is the
`ink.Observer`: it shows each sync as a job, sends each note's
description to its tablet and follows the note shown live. `NotebookService.Status` is the
Settings → Notebooks status (the link, the last session and its companion, the companions, and how
many notebooks are unreadable), and `Notebook` is one note's synced facts. Settings lists no
notebooks: the sidebar does.

## 3. Replication: NoteReplicas

`NoteReplicas` holds a companion's notes as notebooks (`domain.Notebook`), written through
`notebook.NotebookService`. Each replica is
following, catching up or rewound.

- **Catch-up** (a HEAD past the cursor, to its DONE) is staged by `NoteStaging` in
  `os.TempDir()/sieve-ink/{uuid}.jsonl`, outside the library. It is resumed after a lost link and
  published at DONE in one write — the whole `strokes.jsonl` when there was none, else one append.
  Its records are heard only then; a first log is heard as `LogRestarted`.
- **Damage** rewinds the replica to its last good record. Damage is: a write leaving the log the
  wrong length, a replay short of the `.meta`'s `note_synced_seq`, staged records not reaching the
  cursor.
- **A chain mismatch, a `REFUSE` ahead, and `NotebookService.Resync`** rewind it to none. The damaged
  log is kept whole as `strokes.aside-N.jsonl` and the note is opened again from where it then
  stands (`link.ErrRewound`, `Session.Reopen`).
- **Resync** is the bound `Notebooks.Resync` and Resync on the notebook menus. It answers
  `ErrNotOffered` unless the note's tablet is connected and lists it.
- **Delete** (Delete on the notebook menus, the bound `Workspace.Delete`) is `NotebookService.Delete`: refused with `domain.RefusalStillOffered` while the note's tablet offers it
  (`NotebookService.Deletion` is then `DeleteRefused`, read from `InkService.Offering`; the page's dialog asks it first), otherwise made once the open replica is forgotten,
  which is put back if the removal fails. Nothing remembers it: a note the tablet still has is synced
  again whole at its next listing.
- **Page logs** (`PageLogs`, `page_logs.go`). Each page present
  in a notebook's log has its own log beside it, the asset `strokes-{page}.jsonl`: the notebook's
  log with every record about another page left out, so its `note-header` and `note-property`
  records and the page's own, in order, each line byte for byte, `seq` included.
  `ReadPageLog` reads one (it reads over the gaps in its seqs) to a note of that one page,
  whose export and `PageKey` are the ones the whole log gives. `PageLogs.Bring` runs after every
  write of the published log (`NoteReplica.writeLog`, and the cut of a rewind) under the replica's
  lock: a write that appends to where the page logs stand appends each new line to the logs of
  the pages present it is about, begins a new page's log with the note-level lines before it, and
  deletes a removed page's log, reading nothing else; anything else (a first publish, a rewind, a
  page added back, a log written behind its back) reads the published log whole and brings every
  page log to it, writing only those that differ. `PageLogs.Reconcile` runs that whole pass for
  every notebook as a library opens (`ServiceProvider.ReconcileNotebooks`), as a job of category
  `ink-reconcile`, whose pool has one worker so it never runs beside `PageTranscripts.Reconcile`;
  it fills in a notebook from before. Writing a page log
  tells nobody; only the log of the notebook is replicated, and SieveInk knows nothing of page logs.
  `PageLogs` also keeps the cursor and running SHA-256 of the log the page logs stand at, so
  `PageLogs.read` gives a page's log, followed by the open replica's unwritten queue lines about
  that page or no page (`NoteReplica.pageLog`), with the key of the whole log, without reading the
  notebook's log. It refuses (and the caller replays the whole log) unless the page logs were
  brought to a log as long as the one stored, the page is present there with its log held, the
  replica (if any) follows with no failed write, and every queued line is the next record.

### Sync jobs

Every sync is a job on the `JobTracker` (`syncJobs`, category `ink-sync`), its tab spinning,
labelled Syncing/Repairing/Resyncing {name}. Progress is `done / total` = the record's seq of the
HEAD's, through `JobTracker.Update`. A job is queued when NOTES lists the note behind, active from
its HEAD, and finished at publish, at a `REFUSE` not ahead, and at the session's end.

### A record of an unknown op

A record of an op this Sieve does not know parks its note for the session (`link.ErrUnknownOp`,
`Observer.Parked`): nothing more of it is taken, the link and every other note carry on, and
its sidebar row shows it as needing a newer Sieve, with a count in Settings → Notebooks.

## 4. The kind and the log

- **`domain.Notebook`** — the notebook, a container of store type `notebook`: its `.meta`, which
  holds its facts, and its pages, which its content file `{uuid}.notebook` holds alone (contract §5). It is not a block and has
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
- **Startup retype.** Next, before `NotebookService` is built, `FileStore.Retype` makes every note
  still stored as a `block` of kind `digital-note`, in any of `domain.NotebookCategories`, a
  `notebook` where it lies: its content file renamed `{uuid}.notebook`, then its `.meta` type
  rewritten. It is idempotent, finishes a retype cut short, and logs and skips one it cannot retype;
  `NotebookService` owns the type alone and asks no `.meta` kind. Its own sweep
  (`MigrateStored`) then reads the retyped notes, those still holding their facts beside their pages
  among them.
- **The page's place.** Every page of a notebook names its own address in it, `origin`
  (`AttrPageOrigin`, `sieve://{note}/{page}`, a block's address and never an asset), and its log,
  `strokes` (`AttrPageStrokes`, `sieve://{note}/strokes-{page}.jsonl`, held as an asset of the
  page). `InkPageKind.Place` writes both, from the ids alone, wherever a page's attrs are built
  (`LoggedNotebook.Pages`) and in `PageLogs`' whole pass; neither changes for the life of the page.
- **`StrokeBasedNote`** — the replay of a `strokes.jsonl` log: the note's and each page's
  `Properties` (contract §3: last record wins, unknown keys kept, a page's `name` among them) and
  its §4.2 export page.
- **`LivePen`** — live records as marks in page units.

## 5. Notes held open for views

- **`OpenNotes` / `OpenNote`** — the notes held open for views, each held by the views (a
  notebook's uuid or the Live view's) that asked its pages. An open note answers pages and hands out stroke changes at the
  seq it reflects, and is restarted when its log is rewound or first published. Opening one reads
  no log. A page is answered from its own log (the notebook service's `pageLog`) when that log stands at the
  note's key, or the note stands at none and the key reaches the seq the log is known to reach;
  the answer is the one the whole log gives. The note then stands at that key unreplayed, as after
  a kept drawing, and is replayed up to it when a record is committed, a drawing is kept of a page
  not answered so, or a page's log no longer stands there. A kept drawing the log has moved past
  (strokes after it handed out as changes) is still answered from the whole log.
- **A page of a note with no published log** is answered refused as `syncing`
  (`InkPageAnswer.Refused` is `domain.RefusalSyncing`, from `ErrSyncing`), not as an error; any
  other page refused is an error. The view asking is kept as a holder so the restart reaches it. The page,
  transcript and live views show this as a `SyncingPanel` (`renderers/syncing-panel.js`) until
  that restart.
- **`PageDrawings`** — the SVG a view drew of a fixed page (the bound `Notebooks.KeepDrawing`), kept beside the
  log as the asset `drawing-{page}-{key}.svg` and named in the page's `drawing` attr
  (`AttrPageDrawing`) as its absolute address, `sieve://{note}/drawing-{page}-{key}.svg`, as `image`
  names the page's PNG. Keeping one writes the page through `NotebookService.Update`, so every view
  hears the page's ordinary `block-attrs-updated`, and then deletes the page's other drawings, a
  `notebook-{page}.svg` among them; keeping again the drawing the page names, by the renderer that
  made it, writes nothing. A drawing of a new key is a new address. The drawing the page names is
  handed back in place of the page while the note's key and the asking renderer's version are the
  ones it was made at. The key is the SHA-256 of the log's bytes, with their length and last seq;
  `OpenNote` checks it without replaying the log. Only a view that draws a page keeps its drawing,
  and nothing asks a view to draw one, so a page changed on the tablet since it was last opened
  names the drawing it had. An unbounded page (a whiteboard) keeps no drawing, since its sheet is a
  moving window: away from its notebook it is shown by its `image`. `image` stays what a model is
  given (`InkPageKind.BuildContext`).

## 6. The Live view

`LiveView` is the tablet's live view as a container of its own, kind `ink-live`. Its uuid is
minted per run and stored nowhere. It is the Router's source for that uuid from the first live
note until `LiveGrace` (30 s) after the last. Its attrs name the live note, page and waiting state
beside that note's `note`/`note_device`. It is offered by name to a search that is not
durable-only.

## 7. Finding notes: Notebooks

`Notebooks` is the Router's source for Digital Notes, registered after the documents. Notes are found by name, summary and keywords/categories, read from `.meta`
(the notebook service's `searchNotebooks`), and, when a search asks for content and has terms, by the text of each
page's transcript and then the page's tags, read from the pages through `block.Registry.SearchTexts`, so a
page is found by a subject its tags name and its handwriting does not; a content
hit's `Detail` is the page's place, `Page n` or `Page n - name` (`domain.Notebook.PageName`), then ` · ` and the text around the match, cut by `SearchCriteria.Snippet` as a
document's is, and its `At` is that page's address, `sieve://{note}/{page}`, while its `URI` stays the
note's. The sidebar opens such a hit with `openSoughtAt(uuid, At, query)`, and the lens shows that page in its
transcript at the first block holding the query. Each search parses every notebook's block (`BenchmarkNotebooks_SearchContent`). A note
is resolved from the notebook itself: `sieve://{note}` answers its name, summary and assets, and `sieve://{note}/{leaf}` a page or an asset of it, looked up by `block.ContainerLeaves`
over its pages. A notebook has no root block, so its own uuid is no leaf of it, and a pinned address
is not found. Both grains read as their transcripts' markdown. A page is titled what its notebook
calls it (`domain.Notebook.PageName`) and summarised from where it is, made at each resolve and
stored nowhere: `Handwritten page n of the notebook "name".` (`domain.Notebook.PageOrigin`), then the
words for its transcript's state (`InkPageKind.TranscriptState`): `Not transcribed yet` for a page holding no transcript and `Its transcript is out of date` for a
`PENDING` page holding one, each followed by `: the page as written is the image in its assets.`
when the page has an image and by a full stop when it has none. Its
`assets` are what it holds, as every block's are (`block.ContainerLeaves.BlockNode`): its image, its
log, its kept drawing, and the SVG of any diagram in its transcript; its body stays its transcript, empty until it is
transcribed. A command run on a page with nothing to read refuses quoting that summary, so
`/summary` on a page awaiting its transcript says it is not transcribed yet. An open note offers find over every
page's transcript (it holds text), and neither replace nor spelling, since it is read-only; the result is in page
order, and a page's changes the open notebook adopts re-inspect it.

## 8. Naming

- **`NoteNamer`** names a settled note: no record for `ink.settle_seconds` (default 5 min), live or
  not, counted across a restart from its `.meta`'s `modified`, which a write of its pages moves. It runs ONE AI-pool job showing the
  model the note's first eight page images through `AIService.DescribeNote` (prompt `note-meta`),
  keeps the answer in `.meta` and sends it to the tablet as `META`. Diary chunks are never
  described: when the namer meets a diary chunk holding a summary, keywords or categories in its
  `.meta`, it clears them (`NotebookMeta.ClearDescription`), sending one empty `META` if a
  description had been sent to the tablet and nothing otherwise.
- **The settle clock is shared.** The namer hands each settled note to the `SettledNoteListener`
  given to `OnSettled` (`PageTranscripts`, §9), with the seq it was last handed on at, once per seq the
  log moves to, on a watermark of its
  own (`namedNote.transcribed`) so a note named by hand before it settles is still handed on. A
  hand-off answered `false` is tried again after its own retry pause. A note first found at start
  counts as handed on up to the seq its stored description is of.
- **`NameNow`** names one at once: the bound `Editor.NameNow`, which the notebook menus and the
  Meta panel's button call. Opening a notebook on its tablet is the bound `Notebooks.OpenOnTablet`.
- **The Meta panel's times** (`NotebookService.Notebook`). *AI described* and the CLI are the run the
  description recorded. *Last written* is the note's created time plus the newest `startMillis` in its
  log (`link.NewestStart`), the tablet's clock; no record but a stroke carries a time, so an erasure, a
  rename or a template moves nothing.
- **A name given by hand** (Rename… on the notebook menus, the bound `Workspace.Rename`;
  `.meta` `note_named_by: hand`) is `NotebookService.Rename`, the
  notebook's service, which refuses a name longer than `META` carries and a diary's, and makes its
  `.meta` write under the open replica,
  which is then shown to the namer, the Live view and the tablet. The editor renames the tabs. The namer and
  `NameNow` keep it while describing the rest; it is sent as `META` as the AI's is, its `namedBy`
  `user` where the AI's is `ai`, every time. A blank one hands naming back.
- **Who names a note** is read from what its `.meta` holds (`NotebookMeta.NamedBy`): a person when
  `note_named_by` is `hand`; otherwise its tablet when its `type` is `diary`, or its `named-by`
  property is `user` (`NotebookMeta.TitledByUser`) and its `note_title` is not blank; otherwise the
  namer. A title with no mark does not name a note: the tablet writes `Untitled dd/MM` for every new
  one. A tablet-named note that is not a diary is described as the rest are, its `META` title and
  `namedBy` empty, and its name is `note_title`. A diary chunk is never described: it refuses both
  Rename (`domain.RefusalNamedByTablet`) and `NameNow` (`ErrDiaryNotDescribed`), and its Meta tab offers no
  refresh. What a person does to the name on the tablet takes it back from a person who
  named the note in Sieve (`NotebookMeta.Laid`, applied wherever facts are laid over a `.meta`,
  reading the mark from the facts): a marked title new to the note, and the mark removed, which
  hands naming back to the namer. Only a diary refuses Rename (`domain.RefusalNamedByTablet`) and is not offered it. A sync
  that moves a name shows it as `metaChanged` does: open tabs (`showName`), the Live view and the
  listing.

## 9. Transcripts

A Digital Note's pages are its blocks: `domain.Notebook` holds one `ink-page` block per entry of
its content file's `pages`, and `InkPageKind` (`ink_page_kind.go`) is a `BlockParent` answering a page's
`transcript` elements, as `ai-block` answers its answer. A page is not a `TextBearer` or
a `TextUpdater`: its text is its transcript's, which nobody edits. Its markdown, and a note's, is its
transcripts'. It is a `block.TagBearer`: its `tags` are searched with its text and are no text of it,
so find and spelling never read them. The notebook's Meta tab holds each tagged page's tags, named by
the page's address, and the page shows those of the page its lens is at (`ContainerPanel`); the page
itself does not draw them. A transcript's text is kept without the underline tags a model writes
(`domain.TranscriptPart.Written`), prose having no underline.

**What a page says to a model** (`InkPageKind.BuildContext`), headed by its own address as every
block's is: its `name` when the tablet gave it one; for a copy of a notebook's page held elsewhere
(`InkPageKind.Copied`), its `origin` and its `notebook`, the two addresses a model reads to see the
page where it lives and the pages beside it; its image as `image: { path: …, uri: … }`, the
`path` (the asset's key) given only when the image is in the container being asked, as from its own
notebook through a `NotebookView`, since a run executes in that container's directory; the words for
its transcript's state (`TranscriptState`, the same words its resolved summary carries); and then its
transcript, each element as its kind reads (`block.Registry.ElementContexts`), their tags kept. Its
place in its notebook is not the page's to say: the notebook says that, at its address. A page with
none of these says nothing. Nothing here assumes the page is in a notebook: a page held in a
question, an answer or a document is read the same way against that container.

**An open notebook is its pages.** The editor holds it as a notebook session over a
`block.ShadowNotebook`, as a chat is a chat session over a `ShadowChat`: the client gets
one `ink-page` block per page and hears of each by the standard block events. A page's wire shape is
its attrs with every `SteadyAttrs` key present, empty when the page has none (`name`, `origin`,
`strokes`, `image`, `drawing`, `transcript`, `transcript_key`, `tags`, `error`), and its `status` `COMPLETE` when it has none, because the
client merges an attrs update and never drops a key. A notebook is written only by its service; on each write the session's `reload` has the shadow
`Adopt` the stored notebook, which returns only what changed of its pages, and raises an insert,
remove, order or attrs event for each. The notebook's `.meta`, its facts among it, is the load
answer's `meta`, as every container's is, and its name the answer's `name`. Neither the shadow nor
the reload announces a change of them: `NotebookService` does, as it writes. A content write whose
`.meta` changed beyond the keys the store stamps on it (the notebook service's `metaChanged` leaves out
`version` and `modified`), and every write of the `.meta` alone, is announced through
its lifecycle listeners (`MetaChanged`), and `EditorService` tells the page one `container:updated`
carrying both whole, which the client takes in place of what it held. A write of its facts alone
writes its `.meta` alone and is told this way alone. It is not ordered with the page events:
the lens and the page's renderer read the facts (`renderers/notebook-facts.js`) and the pages afresh on every change. A rename or a description kept (`NotebookService`'s
`metaChanged`) sends it too, whether the notebook is open or not.
`EditorService.Blocks`
answers the pages; the strokes log is held by the notebook itself, through its `note_source_asset`
(its `ContainerFunctions.heldAssets`), so the panel's Assets tab (`EditorService.ContainerPanel`) shows it in use.

**A page's transcription is its job.** `InkPageKind.DescribeJob` describes it
(`PageTranscripts.job`), and the job framework claims, runs, applies and reports it as it does a code
block's language or an ai-block's answer, open or closed: the open notebook holds jobs
(its `ContainerInstance`'s jobs are its `ShadowNotebook`), and the job's run holds a closed notebook open from
its claim until its write has landed, then lets it close (`EditorService`'s holds, `docs/go-packages.md`),
as a closed chat is for its answer.
The job, in the AI pool, named "Transcribing {note}, page {n}", draws the page, transcribes it through
`AIService.TranscribePage` (prompt `page-transcript`) and makes its parts prose and diagram blocks
(PlantUML drawn through `PlantumlService`, each SVG saved before the write that names it); its `Apply`
lands `transcript`, `transcript_key` and `tags`, the page `COMPLETE` (`pageTranscript.land`). The tags are
the words the page is found by, answered with the transcript in the one call
(`domain.PageTranscript.SearchTags`): the prompt asks for what the page is about, the broader subject
included when the page does not write it. An answer with none leaves the page with none, so tags never
outlive the transcript they came with; a page transcribed before tags were asked for has none until it is
transcribed again. A failure is the framework's: `ERROR` (or
`TIMEOUT`) with `error` saying why, in words the transcriber can act on, the transcript the page had
kept. Once the settle is written the job's `Settled` deletes the SVGs the page held and holds no longer,
and sets the page due again when its key moved while it ran. The job transcribes whatever the page
holds, because a job runs only when asked for: a person's ask (Transcribe, or **Replay** in the block
menu once the transcript is current, through `retry-block-job`) always transcribes, and what asks
unasked (`NoteSettled`, `PageViewed`, through `PageTranscripts.ask`) asks for nothing while
`transcript_key` is the page's key. A page in a container that holds no notebook naming no `origin` is a page made
from an image, transcribed where it is held (below).

**A notebook's page in a note is a copy.** It is a block of the note that names its `origin`, a
container other than the one holding it (`InkPageKind.Copied`). Its job is its notebook's, so it has
none in the note: `InkPageKind.AdmitJob` refuses it there (`ErrCopiedPage`), which the job framework
asks before it claims anything, so nothing is dispatched for a copy loaded or pasted `PENDING`,
recovered from `DISPATCHED`, or retried, and nothing of a job (no `DISPATCHED`, no `ERROR`) is
written into it. In the client its ink, its job's state and its transcript come from the source, the
notebook's page, through its link while the notebook can be reached; its transcript, tags, name, image and
drawing are cached in the note's block and written there when out of date (the transcript by its
`transcript_key`), a stale `status` or `error` cleared by the same write; with no source it shows
what it has cached (`frontend-packages.md`, the ink-page renderer). A page is pasted as itself from
its own `sieve/ink-page` view, every attr kept but its id and its transcript's element ids, which
are minted afresh (`InkPageKind.IsSupportedContent`, `Transform`); besides its notebook, only a smart
image turned into a page makes one (below).

**A page made from an image.** A smart image in a document is turned into a page by **Convert to Page**
on its menu: `InkPageKind.IsSupportedContent` offers `ActionTransform` for a `sieve/smart-image` view
naming a `src`, while an AI is configured (a page nothing can transcribe would wait with nothing to
press), and `Transform` gives `{image: <the src as an absolute sieve:// address>, status:
PENDING}`. The ordinary in-place transform (`EditorService.transformInPlace`) keeps the block's id and
index. The page has an `image` and nothing else of a notebook: no `origin`, no `strokes`, no
`drawing`, no log, no `PageKey`, no replication; nothing of it reaches the tablet, the Diary or the
Notebooks list. Its key is its image's absolute address. Its job (`PageTranscripts.imageJob`, named
"Transcribing an image") transcribes the image through the same `TranscribePage` and the same parts-to-blocks
step, and lands the transcript as a notebook
page's job does. Its PlantUML SVGs are kept in the document's assets through `services.AssetService`
(`PageTranscripts`' `DocumentAssets`), keyed `transcript-{block id}-{8 hex of sha256 of the image
address}-{diagram id}.svg`; its `Settled` runs only once the transcript has landed on the page, and
deletes the ones the page held before that no block of the document holds now, read as the document is
then, so a page deleted (and perhaps undone) while it was transcribed keeps its SVGs: its result lands
nowhere and nothing settles. A pasted copy of the page names none of them: its diagrams are copied as themselves and
drawn again into their own assets. **Convert to Image** (`SmartImageProcessor`) gives `src` as the
image's absolute address and drops the transcript. A page holds its transcript's elements as an AI
block holds its answer's, though in its attrs rather than as nodes: its node view answers which element
is drawn where (`heldElementAt`), so a right-click on a diagram or the text of its transcript names that
element with the page as its `parentId`, and the server offers it only as a copy placed after the page
(**Extract as Image**), the page untouched. The page whole, right-clicked anywhere, converts from its
`sieve/ink-page` view alone (`convertsWhole`), never from its text view, which is its transcript. A job result for a block that was turned into
another kind while the job ran lands nowhere (`LiveBlocks.PatchBlock` refuses a patch naming a kind
the block is no longer, its check, merge and drops under one lock), so a describe result never lands on the page and a transcript never on the
image. It never
touches `NotebookService`, `PageLogs` or the `PageImager`. A page in a document with no `image` has a
job that changes nothing and fails with `This page has no image, so there is nothing to transcribe it
from.` (`TranscriptNothingToRead`). Nothing transcribes an image unless someone turns it into a page,
and nothing transcribes it again unasked, since its image does not change; **Replay** transcribes it
again, which is how a poor transcript of a photograph is redone.

In the editor the page draws its image on an `InkSheet` of its own (`InkSheet.showImage`), with no
link and nothing asked of a notebook, as a fixed page at the image's aspect: the same header, zoom and
Fit, Ctrl-wheel and Ctrl-drag, the `60vh` height cap and the remembered `view` as a page of ink.

**The way back.** `SmartImageProcessor.IsSupportedContent` offers `ActionTransform` for a
`sieve/ink-page` view naming an `image` and no `origin`, and `Transform` gives `{src: image}`
(**Convert to Image**). The transcript is dropped, and the new smart image's own describe job runs as for
any image. A copy of a notebook's page is not offered it: its image is its notebook's.

The page's job status is the state of its transcription (`InkPageKind`): `COMPLETE` with no job, a page
with no `status` included, whether or not it has a transcript; `PENDING` waiting to be transcribed,
never or again, its transcript kept until the new one lands; `DISPATCHED` being transcribed; `ERROR` or
`TIMEOUT` failed. `domain.NotebookMigrator.Pages` reads a page stored with `transcript_status` and
`transcript_error` this way on load (`running` is `DISPATCHED`, `ready` `COMPLETE`, `stale` `PENDING`,
`failed` `ERROR`), and `NotebookService.MigrateStored` rewrites it at start-up.

**One writer.** The session never saves its shadow. Every write the job protocol makes to a page (the
claim, the retry's `PENDING`, the settle, a stuck page's reset) is kept by the shadow until it is
stored (`ShadowNotebook.Unstored`), and the session's save, made when a job is claimed or settles and on
close, makes those writes alone on the notebook as stored, in one `NotebookService.Update`. Replication
and the job's write are serialised there, each starting from what is stored, so neither loses what the
other wrote; an adoption meanwhile lays the writes not yet stored over what it adopts, so a claim is
never undone.

A page's retry (`retry-block-job`) is the framework's (`EditorService.RetryBlockJob`). It is refused
with nothing stored while no AI is configured (`InkPageKind.AdmitJob`: `ErrNoTranscriber`), for a page
being transcribed (`block.ErrJobRunning`), and for a block of a page's transcript. The load answer's
abilities carry `transcribe` and `describe` for a notebook (`transcribe` alone for a diary chunk)
while an AI is configured (`Notebook.AIAbilities`), and `transcribe` for a document
(`Document.AIAbilities`), fixed while it is open. A page whose source does not speak for it offers
Transcribe, and asks for it, only while the provider it is drawn from says `canTranscribe`, so a
document with no AI shows no way to ask.

**A page is due again only when its key moves.** For a record that is not a stroke the replica takes
each page's `PageKey` before and after applying it and touches the pages whose key moved; a stroke
touches its page. A rename, a note property or a page name moves no key. `Reconcile` puts back to
`COMPLETE` a `PENDING` page whose `transcript_key` is its key now.

Replication writes the notebook only through `Update` too, rebuilding it from the log
(`LoggedNotebook.Rebuild`), which carries each page's derived attrs (`pageDerivedAttrs`: its `image`, `drawing` and
transcript, its job status, error and stamps) across while the log still holds the page. It keeps the pages records touched since its last save and, on each save and timed
flush, sets each whose job has ended due (`InkPageKind.MarkDue`: `PENDING` with a transcript, no job
without one); a page waiting or being transcribed is left. Replaying the log on open touches only
records past `note_synced_seq`. An edit passed to `Update` is pure: a page's key is worked out before
the call, because `noteLog` takes the replicas' locks and the replica calls `Update` holding its own.

**Transcribed without being asked.** With `ink.auto_transcribe` on (the default; absent reads as on)
and an AI configured, a page is transcribed when it is *due*: it has ink and it waits to be transcribed,
never transcribed with no job or `PENDING` (`InkPageKind.Due`, `PageTranscripts.due`). A transcribed page
costs nothing and a failed one waits until the page is written on (`MarkDue`) or someone asks. Two
triggers ask, each through the page's job (`PageTranscripts.ask`, which asks the editor through the
`notebook.PageJobs` port the composition root wires to `EditorService`):

- `NoteSettled`, when the namer hands on a settled note (§8): each due page that was written on since the
  note was last handed on, and each `PENDING` one. A page written on that is being transcribed leaves
  the note due. The other pages of an
  old notebook are left for their reader. The first page to transcribe is drawn first; `ErrNoDrawer` (no window) or a drawing that times
  out answers `false`, submitting nothing and marking no page `failed`, so the note stays due.
- `PageViewed`, the bound `Notebooks.PageViewed`: `DigitalNoteLens` calls it once the reader has
  stayed 3 s on one page in Page view with the window showing. A page written on in a note that has not
  settled since is left for `NoteSettled` (`NoteNamer.beingWritten`). Showing a transcript never starts one;
  thumbnails and the image endpoint never trigger it.

There is no backfill: an old notebook catches up page by page, as it is written in and read.

`PageTranscripts.Reconcile` runs in the background each time a library opens. It moves an older
Sieve's `transcript-{page}-{key}.json` files into their pages, deleting them once stored, names a page's
image file, and has the jobs of a notebook with a page left `DISPATCHED` recovered
(`EditorService.RecoverJobs`, the framework's stuck-job recovery, as opening the notebook does). The
transcript and its state reach the client as the page's attrs. `EditorService.NewDocument` copies a transcript into an ordinary note.

## 10. The Diary

The Diary is derived, never stored. `notebook.Status.Diaries` groups the synced notes whose
`SyncedNote.Type` is `diary` by `DeviceID` into `notebook.Diary` values, chunks ordered by `Period`
then `Created` (the note-header's `created`, the `.meta`'s `note_created`), read from the `.meta` or
the open replica alike. Diary chunks are named by their tablet and never described by `NoteNamer`,
though they still settle for `PageTranscripts` so search finds individual days through their pages'
transcripts (§7).

`NotebookService.DiaryToday(device)` answers where a device's diary opens today: the chunk whose month
holds the day, at its last page named the day's date, else its last page; the newest chunk when none
holds it. The page asks it through the bound `Notebooks.DiaryToday`, and the answer
`sieve://{chunk}/{page}` is opened through the workspace's `openAddress`, which has the note's
lens reveal that page.
