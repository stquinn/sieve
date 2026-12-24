# The Go packages

What each Go package holds and what it may import. The rules a change must respect are in
`CLAUDE.md` § Go package layout; this file is the fuller map. The original split is
`docs/design/archive/specs/2026-06-20-flat-package-decomposition-design.md` (its DAG predates the
removal of `AIPort`).

## 1. The DAG under `sieve/`

```
domain ← services ← ai ← block ← block/processors
                    ↑       ↑
        command, mcp        notebook ← editor
                                       ↑
                                      ink
```

`ink` is a leaf: `notebook` imports it and it imports no package above `ink/link` and `ink/radio`.

The root package `sieve` (`service_provider.go`) is the composition root and imports all of them.

| Package | Imports (within `sieve/`) |
|---|---|
| `domain` | nothing |
| `services` | `domain` |
| `command` | `domain`, `services` |
| `mcp` | `domain`, `services` |
| `ai` | `command`, `domain`, `lang`, `services` |
| `block` | `ai`, `domain`, `fencedblock` |
| `block/processors` | `ai`, `block`, `domain`, `lang` |
| `editor` | `ai`, `block`, `command`, `domain`, `fencedblock`, `notebook`, `services` |
| `notebook` | `block`, `domain`, `services`, `ink`, `ink/link` |
| `ink` | `ink/link`, `ink/radio` |
| `ink/link`, `ink/radio`, `lang`, `fencedblock` | nothing |
| `bound` | `ai`, `block`, `domain`, `editor`, `notebook`, `services` (and Wails' `application`) |

Regenerate this table with
`go list -f '{{.ImportPath}}: {{join .Imports " "}}' ./sieve/...`.

### Why `services/` cannot import `block/`

`block/` holds a concrete `*ai.AIService` (`processor_registry.go`) and `ai/` imports `services/`,
so a `services → block` edge closes a cycle. A type shared by a service and a block goes in
`domain/`.

### Ports

- **Owned by `block/`** (`ports.go`): `DocumentsPort`, `AssetsPort`, `StatePort`,
  `LinkPreviewPort`, `PlantumlPort`. They keep *processors* off concrete services and make them
  stubbable in tests; they are not breaking a cycle. `BlockServices.AI` is concrete while its
  siblings are ports, because the `block → ai` edge never needed inverting (see the note in
  `processor_registry.go`). `NodesPort` (the Router) and `HoldersPort` (`EditorService.AssetHolders`,
  which blocks of a document hold an asset, read from the open shadow) are the exception: their
  implementations live in `editor/`, above `block/`, so these two do break a cycle.
- **Owned by `services/`**: `DocumentFormat` and `ChatFormat` — what `DocumentService` and
  `ChatService` need of the format their container's content file is written in, expressed in
  `domain` types and implemented by `block.DocumentCodec` and `block.ChatCodec`. This is what lets
  a service read and write its container without importing `block/`. A service asks no kind for
  anything about its container: a container has no processor. `notebook.NotebookService` sits
  above `block/` and holds a `*block.NotebookCodec` itself.
- **Owned by `domain/`**: `EventPublisher`, `EventBus` and `EventSubscriber` (`event.go`). An event
  is a typed value that names itself (`EventName`, the Wails event name; empty for an event only Go
  hears) and is the payload every hearer is given. A service that tells what happened holds an
  `EventPublisher` as a constructor argument and publishes as the last act of the method it happened
  in. Each library's `ServiceProvider` builds one bus (`services.NewEventBus`, `ServiceProvider.Events`)
  over the page (`Wiring.Page`, the root's `App`, the only Wails-aware code, which registers every
  event type and emits it under its name). A Go hearer subscribes by type with `domain.Hears[E]`; the
  bus calls each subscriber synchronously, in subscription order, and only then sends the event to
  the page, so what Go does with an event is done before the page can ask about it.
- **Container events.** Each container's service is its one writer and tells Go each write once
  it is on disk through a `services.ContainerEvents` (`container_events.go`): a
  `services.ContainerWritten` (the container as it stands after the write, `Change` = `meta` and
  `Created` for the write that made it; `content` for a save and for a write the service makes on
  its own account, such as a notebook synced from its tablet; `meta` for a `.meta` write and a
  rename; `location` for a filing and a move) and a `services.ContainerRemoved`; a write that
  changes nothing tells nothing. Both are events with no name, so only Go hears them: a business
  service never authors what the page hears of a container, the session or the settings. The job
  tracker (`jobs:changed`) and ink sync (`workspace:invalidate` of `ink`) publish their own. `Containers.Changed` hands what the file watcher saw,
  read by the store (`FileStore.Changes`, a list of `store.Change`), to the owning service's
  `StoreChanged`, which tells it the same way. A hearer is called on the writing goroutine, inside
  the write: it returns promptly and writes nothing to the container it is told of.
  A container service tells a write inside it, under its write lock, so its hearers hear writes in
  the order they were made.
  `EditorService` hears both and is the one author of what the page hears of a stored container:
  the instance holding the container open adopts a `content` or `meta` write
  (`ContainerFunctions.adopt`), and then the page is told `editor.ContainerUpdated` or
  `editor.ContainerDeleted`.
- **Only a document is dirty**, and says so with its own event, `editor.DocumentSaveState`
  (`document:save-state`, `uuid`, `dirty`), published by the document's `ContainerFunctions` alone each
  time `ShadowDocument.Dirty` changes (an edit, an edit taken back, a save written or not written)
  and for every dirty open document when the page begins to listen (`EditorService.TellDirty`).
  `Dirty` is the hash of what the document would write against `DocumentMeta.ContentHash`, which the
  store stamps on every write of the body. A chat and a notebook are written as they change and are
  never dirty.
- **A claimed job carries its id and its deadline**: the claim (`LiveBlocks.TryDispatch`) stamps the
  block's `jobId` (`block.JobAttr`, the id of the one run claimed, minted by `EditorService`) and its
  `jobDeadline` (`block.JobDeadlineAttr`, RFC 3339), the claim's time plus the longest CLI run the
  settings allow (`Settings.LongestCLITimeout`, every per-prompt timeout counted) and a grace. The
  settle deletes `jobId`. The jobs snapshot names a job by that id, so a DISPATCHED block the snapshot
  does not hold is stale once its deadline has passed; the page only compares the deadline with now.
- **A block's status is `domain.BlockStatus`**, stored as its string in the `status` attr
  (`SieveBlock.Status` reads it): `PENDING`, `DISPATCHED`, `COMPLETE`, `ERROR`, `TIMEOUT`, `FOLDED`,
  `STOPPED`. It answers `Running` (PENDING or DISPATCHED), `Unfinished` (ERROR, TIMEOUT or STOPPED)
  and `Settled` (finished either way); code asks those, never a list of its own. A write into attrs
  stores `string(status)`, since attrs are compared and read as strings. It reaches the page as a
  generated enum through `EditorService.StopBlockJob`'s answer.
- **A job is a `services.Job`** (`services/job.go`): `ID`, `Run` and `Stop`. Every job embeds
  `services.JobBase`, whose `Stop` refuses with `ErrJobNotStoppable`; `services.NewJob(id, work)` is
  a job of a function. A stopped job's outcome is the error `services.ErrJobStopped`, the one
  sentinel the runner, `AIService`, the engine and the editor all name. The one stoppable job is the
  AI base job, `ai.Job` (`ai.NewJob(ai, id, work)`), whose work calls the one `AIService` for
  exchanges naming the job (`domain.Exchange.Job`); its `Stop` keeps a job not yet run from running
  and stops the runs of a job running (`AIService.StopRun`). A block's job (`ProcessorJob.Job`) is
  made with `JobContext.JobID`, so the block's `jobId` names it. `JobEngine.StopJob(id)` asks the job
  to stop: a queued one never runs and its `OnError` is given `ErrJobStopped` at once; a running
  one's outcome arrives when its `Run` returns; a job it does not hold is `ErrNoSuchJob`, and a job's
  own refusal is returned unchanged. `EditorService.StopBlockJob(uuid, id)` stops the job the block
  carries and answers the block as it stands, perhaps still DISPATCHED; the job's finish recognises
  `ErrJobStopped` (`classifyJobError`) and settles the block `STOPPED`, keeping what the job wrote and
  clearing `error` and `jobId`; in a chat the next exchange then runs.
- **Optional kind capabilities read by the editor** (`block/processor_registry.go`, asked through
  `block.Registry`): `SteadyAttrs` names the keys a block always carries on the wire, and
  `JobAdmitter` is a kind that may refuse to run a block's job now, given the block and the
  container holding it (`Registry.AdmitJob`), so the block is neither queued nor claimed. `notebook.InkPageKind` implements both (`docs/how-ink-works.md` §9).
  `OutOfDate` is a kind whose finished result depends on something outside the block, such as the
  theme, and reports whether a block's result is out of date now (`Registry.OutOfDate`);
  `DiagramProcessor` implements it for a PlantUML render, and its `OnChange` arms from the same answer.
  A `ProcessorJob`'s optional `Settled` runs once its settle is written to the container.

## 2. What each package holds

### `sieve/domain/` — persistent leaf types

`SieveBlock` (with its `Elements`) holds a block's own data and every operation on it. `Document`,
`Chat` and `Notebook` are the containers (§3), and `Container` is the contract a container answers: its
id, kind (`Kind`, a `ContainerKind`, the one typed kind every container, tab, bound call and event names),
name, summary, `.meta` (`Meta`, a `DocumentMeta`; a chat's and a
notebook's over a copy, since their services write it), blocks in order, assets and version. Every container
satisfies it — a `Note` or `Buffer` answering its blocks by a parse of its body — and
`services.Containers` (`Load(uuid)`) answers which one a uuid names, reading the storable once and
opening it through the service that owns its type, `domain.ErrNotContainer` for none. A notebook's
facts are its `.meta`: `NotebookFacts` writes them as `.meta` values and `NotebookMeta` reads a
notebook from its `.meta` alone, typed, for listings that parse no body. `NotebookMigrator` lifts the
facts a content file of the older shape held beside its pages into the `.meta`. Also `Address`, `Buffer`, `Note`, `Session`, `Settings`, `Categories`,
`ImageAsset`, `AssetName` (the name-only half of minting an asset key: what survives of a name and which suffix is its extension), `FilingRecommendation`, `ImageDesc`, `LinkPreviewResult`, `Candidate`.

`AssetName.MediaType` is Sieve's one rule for what a file is: its own extension table first (the same
on every host, never the host's `mime.types`), then the bytes with SVG read as SVG; the result is a bare
`MediaType`, which answers `IsImage`, `IsText` and `Family` (a reference chip's noun).
`AssetName.Viewable` is whether a file may be handed to the desktop's handler (`App.Open`, for an
address whose leaf is an asset, beside `App.RevealAsset` and `App.ExportAsset`),
decided by the name alone. `AssetRoutes` reads an asset written as the route the app serves it at
(`/ui/assets/…`, legacy `/sieve/…`); `ResolveAssetReference` and the load-time migrators go through it.

`ContainerTraits` is what a container is to a text service and to the page (`HoldsText`, `ReadOnly`,
`ReloadOnContentChange`), stated by the session type holding it open and served in `editor.Content`;
an `Ability` (`find`, `replace`, `spell-check`) names what it needs of
those traits, and `ContainerTraits.Offers` decides it. `BlockMarks` is one feature's marks for one block.

### `sieve/services/` — persistence

`DocumentService`, `AssetService`, `StateService`, `JobTracker`, `JobEngine`, `LinkPreviewService`,
`LibraryService`, `PlantumlService`, `ChatService`, `Containers` (which
container a uuid names, whatever its kind; it holds no state and writes nothing). The notebook's
service is `notebook.NotebookService`, not in `services/`.

`AssetService.Mint` is the one place a new asset's key is chosen: the name cleaned by `domain.AssetName`,
made unique in its container with a `-2`, `-3` suffix, and always given an extension (the store sniffs one,
`.bin` at worst), so an asset leaf never looks like a block id. `block.AssetsPort.Mint` exposes it to the
processors.

`StateService` holds the session and the settings, each a file in the State category read through a
`stateFile` (`state_file.go`). Each is changed only by its verb, `UpdateSession` or `UpdateSettings`,
which runs the caller's pure edit on the value as stored under that file's lock, writes the file, and
holds what it wrote and tells it (`services.SessionWritten`, `services.SettingsWritten`, both heard by
Go alone), all under that lock, so each Before is the After told before it; a write that changes
nothing tells nothing; there is no whole-value save. The `WorkspaceService` hears both and authors
what the page is told: `session:updated` and `workspace:invalidate` of `settings`. A load hands out a copy sharing nothing
with what is held (`Session.Clone`, `Settings.Clone`). `ServiceProvider.UpdateSettings` is the settings
verb that also puts the result in force (retention, open containers' jobs).

A **notebook** is a container of `ink-page` blocks, a sibling of `Document` and `Chat`: a storable of
type `notebook` whose content file, `{uuid}.notebook`, is one YAML map, `kind: digital-note` then
`pages`, and whose facts are its `.meta`.
`notebook.NotebookService` is its one writer and reads and writes a `domain.Notebook` through
`block.NotebookCodec`, writing what changed (the content file with the `.meta` when the pages
changed, the `.meta` alone when only facts did), migrating an older notebook as it reads it
(`domain.NotebookMigrator`) and, at startup, every one still stored the older way
(`MigrateStored`); it publishes each write as the other container services do.

`ChatService` is a chat's one writer in the same way. No business service knows whether a container
is open, and none has an interface for calling up into the editor. `Containers` only answers which
container a uuid names; it makes, renames and deletes nothing.

A container's kind has one service, the one that owns it and applies the kind's rules:
**`services.ContainerService`** (`New(kind) (Container, error)`, `Rename(uuid, name) (Container,
error)`, `Delete(uuid)`), implemented by `DocumentService` (a buffer and a note), `ChatService` (a
chat) and `notebook.NotebookService` (a notebook, in `sieve/notebook/`). Each verb writes, tells the service's lifecycle listeners,
and refuses what the kind's rules refuse: `New` makes a buffer or a chat, and refuses a note (a
buffer filed) and a notebook (made on its tablet) with `ErrNotMadeHere`; a blank name hands a chat's
or a notebook's naming back and is a document's `domain.RefusalBlankName`; a notebook's name is at most
`MaxNotebookNameBytes` (`domain.RefusalNameTooLong`, the longest `META` carries) and a diary's is not
given by hand (`domain.RefusalNamedByTablet`).

`services.Containers` opens every kind through `ContainerService.OpenStored`, from one table of the
services keyed by store type (`store.TypeDocument`, `store.TypeChat`, `store.TypeNotebook`).

A notebook may be held open beside its service by a tablet's sync session, so `NotebookService`
makes its `Rename` and `Delete` itself, under the open replica: the rename's `.meta` write is shown
to the namer, the Live view and the tablet, and the delete is made once the replica is forgotten, or
refused (`domain.RefusalStillOffered`) while the tablet offers the notebook (`InkService.Offering`).

### `sieve/block/` — the kinds and machinery around `domain.SieveBlock`

`DocumentCodec`, `RegionScanner`, `ShadowDocument`, `Registry` (which owns any reading of a block
that depends on what its kind can do), `ports.go`, `processor_registry.go`.
Outside a prose block's markers a fence is a block only when its opening line is exactly a kind's name,
it is closed, and it holds a YAML map whose `id` is a uuid; any other is read as prose, byte for byte. A document that
still cannot be read makes no `ShadowDocument`, so it is not opened and nothing is written over it.
`Registry.TextBearers` is the one walk of every block that bears text at any depth, each with its
reading and whether it can be written (its kind and every parent above it are `TextUpdater`s); the
inspection engine reads the blocks it inspects through it. `Registry.TextPlaces` is the same walk
from the kinds alone (id, root, writability, no text read and no block copied): reading order for a
whole result, and the lookup `ReplaceTextBatch` and replace-all make. `Registry.Holds` says whether
a top-level block is or holds an id. `Registry.SearchTexts` is what a container's search matches as
content: the `TextBearers` reading grouped by root, then the tags of every `TagBearer` under it (a
kind whose block carries words it is found by that are no text of it: a page's `tags`), one
`domain.BlockText` per top-level block that bears either (a document's block, a chat's exchange, a
notebook's page).
`Registry.Markdown` is the one reading of blocks as markdown text: each block its kind's
`MarkdownRepresentation`, in order, the blank ones left out, joined by a blank line; with an
`ExportGenerator`, asset routes become addresses and the generator renders each block. A document's
export, a chat's and a notebook's resolved body, and a page's own markdown are all it.
`Registry.ElementContexts` is the one reading of a block's elements to a model: each element as its
kind's `ContextProvider` reads it, in order, its address dropped since it is read as part of the block
holding it; the ai-block reads a question's and an answer's elements through it (taking their
content), and a page its transcript (taking their tags too).
A child block is a block: it is addressed `sieve://{container}/{id}` wherever it sits, its id unique
across the container at every depth. `Registry.Walk` is the one traversal of every block of a list
with each block's holders, `Registry.Find` the lookup by id on it, and `Registry.Rewrite` the
copy-on-write rewrite of every block on it. Every lookup by id (`ContainerView.Block`,
`ContainerLeaves`, the handle index) reaches every depth; what is about ORDER (`IndexOfBlock`,
`BlockIDs`, and `ShadowDocument.ApplyOp`'s create, replace, delete, move and set-order) acts on the
top-level blocks alone.
`ContainerLeaves` answers a block read by its address (`BlockNode`) with the assets it holds, its
children's included (`Registry.HeldAssets`), in the shape a whole container lists its own
(`ContainerNode`); what each asset is for is the kind's to say, in `BuildContext`. A child's node
names the block holding it (`NodeDescriptor.HeldBy`, `held_by` from `get_by_uri`).
`DocumentMigrator` is the one load-time migration pipeline, run over every block at every depth on
each container's load path (`NewShadow`, `NewShadowChat`, `NewShadowNotebook`) and by the
`/migrate-ids` sweep; `BlockIdentityMigrator` makes every id a uuid unique across the container,
re-identifying a child (`SieveBlock.Reidentify`) rather than a top-level block, and never a notebook
page, whose id is the tablet's (`KeepTopLevel`). A notebook stores what its migration changed as it
stores a job's writes.
`ShadowChat` answers one run at a time: an exchange asked while another is DISPATCHED waits PENDING,
and when the run settles (`EditorService.applyJobUpdate`, or a reopen) every exchange waiting goes as
one batch (`TryDispatch`): all but the last settle `FOLDED` with `answeredBy` holding the last's
absolute address, and the last runs, stamped `dispatchedAt`. `ChatView.Batch` reads a batch back from
those pointers; the ai-block prompt puts the batch's questions in QUESTION and a settled batch in
THREAD as one turn, and retrying the last re-runs the batch. Only the chat's last exchange can be
run again (`ShadowChat.AdmitRetry` refuses any other with `ErrNotLastExchange`): every later run was
given it as it stands. A batch that folds an exchange other
exchanges were folded into takes those too. Because one stranded DISPATCHED exchange would hold the
whole queue, a chat takes every DISPATCHED block this process is not running as stuck when its jobs
are brought up to date (`EditorService` keeps the runs it claimed and has not seen settle), whatever
its age; a document still waits `dispatchedStuckThreshold`.

### `sieve/block/processors/` — one processor per kind

code, diagram, log, prose, smart-image, smart-card, web-clip, ai-block, reference.

A kind whose job answers an exchange makes it stoppable by naming the job in the exchange
(`domain.Exchange{…, Job: jctx.JobID}`) and building the job with `ai.NewJob(svc.AI, jctx.JobID,
work)`, its work calling `svc.AI` as any caller does; only the ai-block does. Every other job, an AI
call without an exchange included (describe an image, refine a language, fetch a web clip, transcribe
a page), is `services.NewJob(jctx.JobID, …)` and refuses a stop.

`DiagramProcessor` themes PlantUML diagrams by injecting the `<style>` preamble from `sieve/block/processors/plantuml_theme.style` (populated from `StatePort.ActiveThemeVars()`) into allowlisted `@start<tag>` families (skipping `!theme` and non-allowlisted tags). To allowlist a new `@start<tag>`: add a fixture under `sieve/block/processors/testdata/plantuml/`, verify it live with `nix develop -c env CGO_ENABLED=0 go run ./tools/plantumlcheck`, and then add the tag to `DiagramProcessor.isStyleableStartTag`.

### `sieve/ai/`

`AIService`, one, holding nothing of any run. `AIService.StopRun(job)` stops the runs of the calls
made for exchanges naming job: the run's MCP token is ended at once (`MCPEndpoint.EndJob`) and the
runner ends its CLI process, the call failing with `services.ErrJobStopped`, as every call for the job
does until `ForgetRun`. `job.go` = `Job`, the AI base job, the one place the job framework and a run
meet (§1); `AIService` itself knows no job.
`cli.go` = the CLI runner (`execCLIRunner.Run`, which holds the process it runs for a job by job id
from its start until it has ended, however it ended, and the jobs stopped until forgotten) and the
per-backend argument
renderers, the point at which an API backend would be swapped in, and `Run`, one call to it;
`task.go` = `Task` (one kind of AI job, declared by `PromptService` in `prompts.go`), `Prompt`
(its layers) and each task's typed data; every run executes in the `Root` of the container it is for, read off the container's node through the Router, so a file the container keeps is a path relative to the CLI's cwd; `PromptService` also stores each task's addendum (`{task}.addendum.md` in the Prompts category), layer 4 of the task's prompt; eval helpers; `image_localise`.

### `sieve/mcp/`

`Server`, the internal Sieve MCP mounted at `/mcp`: read verbs (`search`, `get_meta`, `get_note`,
`get_by_uri`, `list_facets`, `fetch_page`) and write verbs (`add_to_answer`, `describe_answer`,
`add_asset`). `EndpointFor` issues each CLI run a bearer token bound to its exchange; `EndRun` revokes it.

A run that writes into a container also gets a **scratch directory**, `os.TempDir()/sieve/{container}/{run}/`
(0700, symlinked parents refused, recorded with its symlinks resolved), removed by `EndRun`; `SweepScratch`
clears what a crash left, sparing anything younger than the longest CLI run or an hour. `AIService.profileFor`
adds that directory to the run's copy of the containment profile with one write rule confined to it
(`Edit(//{scratch}/**)`, an `other` grant, so it is never scoped to the library or the note's directory, and
omitted by backends with no name for it); neither grant is saved or shown in the containment panel. The model
writes a file there, `add_asset` reads it through an `os.Root` (no `..`, no symlink out, regular files only,
10 MB, no ELF/PE/Mach-O), mints it into the container with a binary type's extension corrected to its content,
deletes it, and returns its `sieve://` uri for a `sieve/smart-image` or a `sieve/reference`.

### `sieve/editor/`

- `EditorService`, an interface (`docs/how-to-idiomatic-go.md` §1) with `editorService` behind it, which
  `NewEditorService(EditorWiring{…})` returns: one open container's content. Its consumers hold the
  interface; `PageEditor` is the part of it the page may call, composed of `OrderedVerbs` (served
  one at a time per container in the order the page made them; each takes the container's uuid
  first) and `ImmediateVerbs` (served as they arrive), every verb in exactly one, and `Ordered()`
  answers the ordered verbs' names by reflecting over `OrderedVerbs`, which is how the page's
  `OrderedEditor` knows what to queue (`editor_service_test.go` pins both rules). A page verb that
  changes blocks answers what it changed in one spelling, `Changed` (`changes.go`: its `Changes`,
  in order), as itself (`ApplyOp`, `Extract`, `PasteSlice`, `SetFeature`, `AppendExchange`) or
  embedded (`Pasted`, `TextReplaced`); a verb that reloads the container answers its `Content`. The
  page applies the one to its model of the container the call named and reloads it from the other.
  `EditorService` embeds the contracts it fulfils
  (`domain.Lifecycle`, `notebook.NodeListener`, `notebook.PageJobs`,
  `command.DocumentFiler`). The package's own `FindInspector` and `InspectionEngine` read its open
  containers, so each must be built over the value `NewEditorService` returned, and is set on it after
  (`SetInspectionEngine`); the engine hears the focus the editor publishes (`editor.FocusChanged`) on
  the bus, and the `ChatNamer` each chat answered (`editor.ChatAnswered`). A job whose run a call
  owes is started as that call's last act (deferred), so the call's answer is the state before the
  job.
- **An open container is a `ContainerInstance`** (`container_instance.go`): `EditorService` holds one
  map, uuid to instance. The instance holds the container's shadow, behind the one small interface
  every shadow answers (its blocks, the block holding a given one, where its text sits; a node's is
  `oneBlock`, its one read-only block), what its blocks' jobs run against (the shadow itself, none for
  a node), what is fixed while it is open (its AI abilities, a notebook's reload lock), its
  `ContainerFunctions`, and who holds it open. A document verb asks the instance for its
  `*block.ShadowDocument` (`ContainerInstance.document`) and any other kind answers `ErrNotDocument`.
  The verbs (`ApplyOp`, `Paste`, `Extract`, `Flush`, the job machinery) stay on `EditorService` and
  work on the shadow.
- **Holders are named.** A container is held open by whoever needs it live, each by name: the person
  (`personHolder`) from `Open` to `Close` (once, however often opened), and each piece of work by what
  it is (`EditorService.work` names it, numbered: `load 7`, `run {block} 12`) for as long as it runs
  (`holding`, and a claimed run from its claim until its settle has landed, so a job on a closed
  container runs, writes and settles in the instance it was claimed in). A hold is let go by name, a
  name let go twice ends nothing, a release that leaves holders logs who they are, and the last to
  let go ends the instance, closed as its kind closes. The holders are guarded by `editorService.mu`;
  a uuid's opening, end, run claims and stuck-job surveys take turns (`lifecycles`), always taken
  before `mu`: a hold arriving mid-open shares the instance, one arriving mid-end opens what the end
  saved, and no survey sees a block a claim has marked DISPATCHED before its run is recorded. The
  holders say who is present, never who made a change.
- **What differs by kind is `ContainerFunctions`** (`container_functions.go`): a strategy chosen by
  kind when the container opens, one implementation per kind made once with that kind's service
  (`documentFunctions` over `DocumentService`, `chatFunctions` over `ChatService`,
  `notebookFunctions` over `NotebookService`, `nodeFunctions` over the node resolver, which in the
  library is the Live view). It opens the kind, saves, closes, reloads, adopts a write its service
  told, removes, reads the stored container, answers the assets its blocks hold (`heldAssets`, a
  stored one's `storedHeldAssets`), says what its kind alone does of itself in the panel beside the
  editor (`describe`, for `EditorService.ContainerPanel`, `container_panel.go`), states its traits, and holds the job rules that differ
  (`admitRetry`, what a claim changed, what follows a settle, the stuck rule). None of it reaches back
  into `EditorService`: what an instance must be told or ended for comes back as a fact (`reloaded`:
  blocks to inspect, a block to tell, the container gone) and `EditorService` acts on it
  (`takeUp`); a settle returns the jobs to dispatch next. The document's functions publish
  `DocumentSaveState`, the chat's `ChatAnswered` for a settle that was saved, and no kind's ends an instance. `notebook.NodeListener.Refresh` is the editor's, and
  is a reload of the instance open on the node.
- A person's `Open` brings the container's jobs up to date whether it opened the instance or joined
  one work holds, and so does every save of settings for each container open then
  (`ServiceProvider.UpdateSettings` → `EditorService.UpdateOpenJobs`): one walk over every block,
  children at any depth (`JobHolder.UpdateJobs`), makes a stuck block PENDING again, arms a block its
  kind reports out of date (`OutOfDate`) unless it is PENDING or DISPATCHED, and dispatches every
  block then PENDING, each run told as the top-level block that holds it. A notebook resets only its
  stuck pages: only a page's job runs there, and a page's transcription is asked for by
  `PageTranscripts`. `Start` (its `domain.Lifecycle`) does nothing; `Stop` refuses every hold after it
  (`ErrStopped`), waits for the calls already in, ends every instance whoever holds it, and waits for
  the jobs it started; a hold let go after ends nothing, and a job settling after finds its hold
  refused and writes nothing.
- `WorkspaceService` (`workspace_service.go`, `workspace_tabs.go`, `search.go`), `NewWorkspaceService(WorkspaceWiring{…})`
  over the `EditorService`: everything the page asks that is not one open container's content: the
  session's tabs and panels, making, renaming, deleting and naming a container by kind, commands,
  mentions, addresses and search (`Search`, `search.go`: what the quick switcher and the sidebar's search
  each ask for), the spelling dictionary, the workspace-wide feature switches, the page's
  settings, and the sidebar's folders, chats and buffers (`sidebar_lists.go`). `PageWorkspace` is the part of it the page may call; it also answers
  `domain.ContainerNamer` and is a `domain.Lifecycle`, whose `Start` takes the person's hold on what
  each restored tab shows. The page paints the session it is given:
  `Session` answers it as a `PageSession` (`page_session.go`: each tab's id, kind, name, filed
  status, intent, mode, presenting, scroll and last viewed; the active tab; the panels and their
  sizes), every `PageWorkspace` method that changes the session answers the session after, and
  `App` sends it whole on `session:updated`. Every session handed out, answered or published, carries
  a `Revision` greater than every one before it, and the page drops one not newer than its own. The
  workspace is the session's one writer of tabs from the editor: it hears a document's mode switched
  (`editor.ModeChanged`) and records it on the tab; it hears a write of a container a tab shows
  (`services.ContainerWritten`) and publishes the session only when what the page paints differs
  from the last it handed out; and it hears a container removed (`services.ContainerRemoved`) and
  closes its tabs as `CloseTabs` does, filing nothing, a session left with no tab given a new buffer. `Activate` is the page stating the tab it shows: it
  makes the tab active (stamping it viewed when it was not) and has the editor `Show` it, which is
  what releases that container's block marks to the page. It holds the editor and calls down to it for what is
  open (`Open`, `Close`, `Remove`, `NewDocument`, `UpdateMetadata`); the editor holds no workspace.
- `Router` + `NotesSource` + `ChatSource` (+ `notebook.Notebooks`, registered by the root) = address → Node. A leaf is answered by `block.ContainerLeaves`, the one lookup of a block id, alias or asset key inside a container. Every node carries its container's `Root`.
- `ChatNamer`: names and describes chats (`docs/how-the-sidebar-works.md`, "Naming a chat"). It is
  here, not in `services/`, because it asks `AIService`; it stores through `ChatService`.
- `IdentitySweeper`: `/migrate-ids`, `DocumentMigrator` over every stored document, counting every
  block re-identified at any depth. Chats and notebooks are migrated when opened.
- `InspectionEngine` + the `Inspector` registry = the text-service lifecycle. `SpellInspector` is
  its first producer; `FindInspector` is find-and-replace, the producer that also writes.

### `sieve/clocktest/`

A clock a test moves by hand (`Clock`: `Now`, `AfterFunc`, `Advance`) and `WaitFor`, for the types
that take a `now` and an `afterFunc` (the namers), and `ModuleTree`, the walk over the module's
source files that a repo-wide test rule reads. Imported by tests alone. Its own test holds the rule
that a test waits on the wall clock (`time.Sleep`, `WaitFor`) only inside a `testing/synctest`
bubble, unless its allowlist names the function with the reason it cannot be bubbled.

### `sieve/notebook/` and `sieve/ink/`

`sieve/notebook/` holds `NotebookService` (an interface embedding `services.ContainerService`) and
everything that turns the tablet into notebooks: replicas, staging, page logs, images, drawings,
transcripts, the namer, the Diary, `LoggedNotebook`, `StrokeBasedNote`, `InkPageKind`, open notes,
the `Notebooks` Router source, the Live view, the sync jobs and the sync policy. These parts are the
service's own: `NewNotebookService(st, notebook.Wiring{…})` builds them over what the root passes in
(the ink service, the drawer, the describer and engine, the transcriber, …), and hands out what is
registered or used outside the package through one accessor each (`Source`, `LiveView`, `PageKind`,
`Namer`, `Transcripts`, `Images`, `Drawings`, `OpenNotes`). `sieve/notebook/notebooktest` stores a notebook
for a test outside the package, since only a tablet's sync makes one. `sieve/ink/` holds
`InkService`, the link to companions, and imports nothing of Sieve's but `ink/link/` and
`ink/radio/`. `docs/how-ink-works.md`.

### `sieve/bound/` — what the page may call

Every Go service the page calls through the Wails bindings, and nothing else. `Services` has one
field per bound service and `All()` hands them to Wails. Each is a one-line struct embedding the
service's **page interface**, the interface listing the methods the page may call, declared beside
the service it belongs to and embedded by that service's own interface: `Editor{editor.PageEditor}`,
`Workspace{editor.PageWorkspace}`, `Notebooks{notebook.PageNotebooks}`,
`Library{PageLibrary; services.PageFolders}`. Wails binds the struct's method set, which is the page
interface's, so a method not in it is neither bound nor generated (`bound_test.go` pins each struct's
methods to the interfaces it embeds). The service that owns the data satisfies it as it stands, so
no method forwards. Two page interfaces are declared in `bound` itself because their implementation is
above it: `PageLibrary` (the `LifecycleOrchestrator`, in the root) and `PageDesktop` (`App`, in
`main`). `LifecycleOrchestrator.Bound()` is the one value, whose embedded fields the orchestrator sets
to each library's services as it opens, under the lock it opens libraries under, and `main.go` passes
`All()` to Wails beside `App`. A library switch is safe without a guard here because the page calls
nothing while one runs: its workspace stops before it asks (`docs/frontend-packages.md`). Only the
root imports it.

`EditorService` and `WorkspaceService` are the page's entry point: the page asks the editor about an
open container's content by uuid, and the workspace about everything else, by uuid or by kind, and
each delegates down. The workspace's `NewContainer(kind)`, `Rename(uuid, name)`, `Delete(uuid)` and
`NameNow(uuid)` each add only what is about a container being open and call down to the service that
owns the kind:

The workspace holds a `services.ContainerService` for each kind, from the services it is built with
(`DocumentService` for a buffer and a note, `ChatService`, `NotebookService`); a kind it holds none
for is `ErrNoService`.

- `NewContainer` makes the kind through its service (`ContainerService.New`) and opens nothing.
- `Rename` reads the kind through `Containers`, renames through its service, gives every session tab
  of the container its new name (the `StateService` it is built with). A chat's blank name is the
  `ChatNamer`'s to hear, as the `.meta` write it is.
- `Delete` asks the editor to `Remove` the uuid: the editor holds the uuid's lifecycle (no instance of
  it opens or ends meanwhile) and deletes through the kind's service inside the open instance's save
  lock (`ContainerFunctions.remove`), so no save runs beside the removal and none after it finds the
  container. A delete that succeeds then drops the instance, whoever holds it, writing nothing; one
  the service refuses leaves it open. Its tabs close when the workspace hears the removal.
- `NameNow` names a document with its own metadata job (the editor's `UpdateMetadata`) and any other
  kind through the `domain.ContainerNamer` it is built with for the kind (`WorkspaceWiring.Namers`: the
  `ChatNamer`, `notebook.NoteNamer`; a namer is not the kind's service, since the chat's namer is the
  editor package's own and the services name nothing);
  a refusal is an error that says itself in words. The `/metadata` command names through it too.

A bound container comes back as its `domain.ContainerReport` (uuid, kind, name, whole `.meta`): the
four container types' `MarshalJSON`, beside the report in `domain/container.go`.

## 3. Containers

A container is blocks in one content file beside a `.meta` that says what it is: its store type, its
facts and its name. Every container has the same parts:

- a **domain type** satisfying `domain.Container` (id, `Kind`, name, summary, `.meta`, blocks,
  assets, version);
- a **codec** in `block/`, and for a document and a chat the **format port** owned by `services/` that it implements;
- a **service**, its one writer, which tells Go every write (`services.ContainerEvents`);
- a **shadow** in `block/` that holds it open, and its **`ContainerFunctions`** in `editor/`;
  `EditorService.open` asks `services.Containers` which container a uuid names and opens it as its
  kind, a `ContainerInstance` over the shadow;
- a **Router source** in `editor/` (or `notebook/`) that answers its addresses, its body
  `Registry.Markdown` of its blocks (a document's, its stored markdown, which is the same reading).

| | Document (`note`, `buffer`) | Chat (`chat`) | Notebook (`digital-note`) |
|---|---|---|---|
| Domain type | `Note`, `Buffer` (`Document`) | `Chat` | `Notebook` |
| Store type, content file | `document`, `{uuid}.md` | `chat`, `{uuid}.chat` | `notebook`, `{uuid}.notebook` |
| Category | Library (`note`), WorkingCopy (`buffer`) | Chats | DigitalInk |
| Format, codec | `DocumentFormat`, `DocumentCodec` | `ChatFormat`, `ChatCodec` | `NotebookCodec` |
| Service | `DocumentService` | `ChatService` | `NotebookService` |
| Shadow, functions | `ShadowDocument`, `documentFunctions` | `ShadowChat`, `chatFunctions` | `ShadowNotebook`, `notebookFunctions` |
| Router source | `NotesSource` | `ChatSource` | `notebook.Notebooks` |

Where they differ, and only there:

- **Who writes while it is open.** A document is edited in the editor and flushed by its functions.
  A chat grows only by an exchange asked while it is open and the answer's job. A notebook is written
  by replication through `NotebookService`; its functions write only what its pages' jobs changed.
- **How its blocks are read.** A chat and a notebook parse their content file at load, and one that
  will not parse does not load. A document loads whatever its body holds, so that a broken body can
  be mended as markdown, and parses it apart (`Document.Parse`).
- **History.** A document keeps versions and snapshots; a chat and a notebook keep none.
- **Naming.** A document is named by the person or by filing (`EditorService`); a chat by its title
  or its first question (`ChatNamer`); a notebook by its tablet's title, a person or its namer.
- **Search.** Each kind's service or source searches its own: `DocumentService`, `ChatService`,
  `NotebookService.searchNotebooks`. Content is each top-level block's text from `Registry.SearchTexts`
  (reached by a service through its format's `Texts`), never the stored file, and a content hit's
  `At` is the first block that holds the terms. `DocumentService` holds each document's texts per
  content hash (`searchTexts`, `search_texts.go`) until its content changes or it is deleted.
  A chat and a notebook are matched from their `.meta` and open their bodies only for a content
  search with terms (an untitled chat also opens its body for the opening words it is named by).
  No source orders or cuts what it offers: `editor.Router.Search` asks every source for every
  hit, orders the lot with `domain.SearchCriteria.Rank` (the best field matched: a name that is
  the terms, starts with them, holds them; then content, summary, tags; newest first within a
  rank), and only then applies `Limit`. The `@` picker asks for durable names with no limit, the
  quick switcher for name, summary and tags with no limit, and MCP `search` for every field,
  capped at 20 by default.

## 4. Outside `sieve/`

| Package | What it is |
|---|---|
| `main` (`main.go`, `app.go`, `handlers.go`, `embeds.go`, `generate.go`) | The Wails v3 application. `main.go` constructs the `App`, the `JobTracker` that tells it the jobs and the `PageDrawRequests` that asks the page to draw, then builds the root `apiHandler` and hands it to `application.New` as the asset handler. `App` is bound to the page beside `sieve/bound`'s services: it holds the Wails application and its main window, builds the menu, opens the dialogs, and emits the typed events the page hears (registered in `app.go`'s `init`): `app:closing`, `app:files-dropped`, and everything the views are told — `container:updated`, `container:deleted`, `session:updated`, `jobs:changed`, `workspace:invalidate` (a `Topic`) and `notebook:draw-page`; its exported methods are what the page's generated bindings call (`generate.go` holds the `go:generate` directive that writes them to `frontend/src/static/generated/bindings/`). `apiHandler` owns the chi router and the index wiring; it stays in package main because it reads live `App` store state, and it passes the index handler and the embedded static FS into `Registry.Mount`. |
| `requesthandlers/` | One struct per HTTP concern. `registry.go` (`Registry.Mount`) is the SOLE route-assembly site, so `chi.Walk` inventories the real surface. |
| `ident/` | All ids: `New` = UUIDv7, `Valid`. A leaf BELOW `store/` and `sieve/`, because `store/` cannot import `sieve/`. |
| `store/` | `interfaces.go` (`store.Store`, the only layer that touches disk; every `ExternalRef`, an asset's included, is a store-root relative path, and `Root` the location enclosing a storable and all that belongs to it: a container's own, an asset's owner's), `owned_assets.go` (`store.OwnedAssets`: asset writes for any MetaStorable), `filestore/` (`FileStore`, and the migrations `LibraryService.Open` runs on it: `MoveFromMachineFolder`, `MoveFolder`, `Retype`, and `RunMigrationIfNeeded`, which runs the numbered `migrationSteps` above the version in the library's `.sieve` marker, whatever files lie in the library; the marker is also what makes a folder a library (`HasMarker`), and an error from `RunMigrationIfNeeded` refuses the library, so it is never read with its notes in a folder this build does not look in). |
| `watcher/` | `NotesWatcher`, `New`; constructed by each library's `ServiceProvider` over its store, it hands each debounced burst's paths to `FileStore.Changes`, then `Containers.Changed` and `ServiceProvider.LibraryChanged` (the folders and assets topics). |
