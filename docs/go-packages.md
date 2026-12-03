# The Go packages

What each Go package holds and what it may import. The rules a change must respect are in
`CLAUDE.md` § Go package layout; this file is the fuller map. The original split is
`docs/design/archive/specs/2026-06-20-flat-package-decomposition-design.md` (its DAG predates the
removal of `AIPort`).

## 1. The DAG under `sieve/`

```
domain ← services ← ai ← block ← block/processors
                    ↑       ↑
        command, mcp        editor, ink, protocol
```

`block/processors` also imports `protocol`, for the route an asset is served at.

The root package `sieve` (`service_provider.go`) is the composition root and imports all of them.

| Package | Imports (within `sieve/`) |
|---|---|
| `domain` | nothing |
| `services` | `domain` |
| `command` | `domain`, `services` |
| `mcp` | `domain`, `services` |
| `ai` | `command`, `domain`, `lang`, `services` |
| `block` | `ai`, `domain`, `fencedblock` |
| `block/processors` | `ai`, `block`, `domain`, `lang`, `protocol` |
| `editor` | `ai`, `block`, `domain`, `fencedblock`, `services` |
| `ink` | `block`, `domain`, `services`, `ink/link`, `ink/radio` |
| `ink/link`, `ink/radio`, `lang`, `fencedblock` | nothing |
| `protocol` | `block`, `domain` |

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
  `processor_registry.go`).
- **Owned by `services/`**: `ContainableKinds` — what `BlockContainerService` needs of the kinds a
  container can hold, expressed in `domain` types and implemented by `block.Registry`. This is what
  lets a service use kinds without importing `block/`. Among its questions is `ContainerCategory`,
  the category a kind's containers are born in: a kind declares one by implementing the optional
  `block.CategoryNamer` capability (as `ink.DigitalNoteKind` names `domain.DigitalInk`), and any
  other kind is born in `domain.Blocks`. The categories a container can be born in are the
  service's `containerCategories`, each prepared when the service is built; `Create` refuses a kind
  naming any other.
- **Optional kind capabilities read by the editor** (`block/processor_registry.go`, asked through
  `block.Registry`): a container whose root kind is a `BlockParent` is held open as the root's
  children (`Registry.ContainerBlocks`); `SteadyAttrs` names the keys a child always carries on
  the wire; `OwnAttrsHolder` the root's attrs that are the container's own (the load answer's
  `attrs`); `OwnJobRunner` a kind that runs its own job on a retry; `AIAbilities` the ability words
  a kind's containers gain while an AI is configured. `ink.DigitalNoteKind` and `ink.InkPageKind`
  are the kinds that implement them (`docs/how-ink-works.md` §9).
- **Owned by `ink/`**: `ContainerNodes`, behind which `Notebooks` resolves a note through
  `editor.BlockSource`.

## 2. What each package holds

### `sieve/domain/` — persistent leaf types

`SieveBlock` (with its `Elements`) and `BlockContainer`, beside `Document`, hold a block's own data
and every operation on it. Also `Address`, `Buffer`, `Note`, `Session`, `Settings`, `Categories`,
`ImageAsset`, `AssetName` (the name-only half of minting an asset key: what survives of a name and which suffix is its extension), `FilingRecommendation`, `ImageDesc`, `LinkPreviewResult`, `Candidate`.

`AssetName.MediaType` is Sieve's one rule for what a file is: its own extension table first (the same
on every host, never the host's `mime.types`), then the bytes with SVG read as SVG; the result is a bare
`MediaType`, which answers `IsImage`, `IsText` and `Family` (a reference chip's noun).
`AssetName.Viewable` is whether a file may be handed to the desktop's handler (`App.OpenAsset`,
beside `App.RevealAsset` and `App.ExportAsset`),
decided by the name alone. `AssetRoutes` reads an asset written as the route the app serves it at
(`/ui/assets/…`, legacy `/sieve/…`); `ResolveAssetReference` and the load-time migrators go through it.

`ContainerTraits` is what a container is to a text service (`HoldsText`, `ReadOnly`), stated by the
session type holding it open; an `Ability` (`find`, `replace`, `spell-check`) names what it needs of
those traits, and `ContainerTraits.Offers` decides it. `BlockMarks` is one feature's marks for one block.

### `sieve/services/` — persistence

`DocumentService`, `AssetService`, `StateService`, `JobTracker`, `JobEngine`, `LinkPreviewService`,
`LibraryService`, `PlantumlService`, `BlockContainerService`.

`AssetService.Mint` is the one place a new asset's key is chosen: the name cleaned by `domain.AssetName`,
made unique in its container with a `-2`, `-3` suffix, and always given an extension (the store sniffs one,
`.bin` at worst), so an asset leaf never looks like a block id. `block.AssetsPort.Mint` exposes it to the
processors.

A **block container** is one block written directly to a file: a `kind:` line, then its YAML map;
a sibling of `Document`. `BlockContainerService` parses and renders a `domain.BlockContainer`.

### `sieve/block/` — the kinds and machinery around `domain.SieveBlock`

`DocumentCodec`, `RegionScanner`, `ShadowDocument`, `Registry` (which owns any reading of a block
that depends on what its kind can do), `ports.go`, `processor_registry.go`.
`Registry.TextBearers` is the one walk of every block that bears text at any depth, each with its
reading and whether it can be written (its kind and every parent above it are `TextUpdater`s); the
inspection engine reads the blocks it inspects through it. `Registry.TextPlaces` is the same walk
from the kinds alone (id, root, writability, no text read and no block copied): reading order for a
whole result, and the lookup `ReplaceTextBatch` and replace-all make. `Registry.Holds` says whether
a top-level block is or holds an id.
`ShadowChat` answers one run at a time: an exchange asked while another is DISPATCHED waits PENDING,
and when the run settles (`EditorService.applyJobUpdate`, or a reopen) every exchange waiting goes as
one batch (`TryDispatch`): all but the last settle `FOLDED` with `answeredBy` holding the last's
absolute address, and the last runs, stamped `dispatchedAt`. `ChatView.Batch` reads a batch back from
those pointers; the ai-block prompt puts the batch's questions in QUESTION and a settled batch in
THREAD as one turn, and retrying the last re-runs the batch. A batch that folds an exchange other
exchanges were folded into takes those too. Because one stranded DISPATCHED exchange would hold the
whole queue, a chat's user open resets every DISPATCHED block this process is not running
(`EditorService` keeps the runs it claimed and has not seen settle), whatever its age; a document
still waits `dispatchedStuckThreshold`.

### `sieve/block/processors/` — one processor per kind

code, diagram, log, prose, smart-image, smart-card, web-clip, ai-block, reference.

### `sieve/ai/`

`AIService`; `cli.go` = the CLI runner (`execCLIRunner.Run`) and the per-backend argument
renderers, the point at which an API backend would be swapped in, and `Run`, one call to it;
`task.go` = `Task` (one kind of AI job, declared by `PromptService` in `prompts.go`), `Prompt`
(its layers) and each task's typed data; every run executes in the `Root` of the container it is for, read off the container's node through the Router, so a file the container keeps is a path relative to the CLI's cwd; `PromptService` also stores each task's addendum (`{task}.addendum.md` in the Prompts category), the one text the Prompts dialog edits and layer 4 of the task's prompt; eval helpers; `image_localise`.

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

- `EditorService`.
- `Router` + `NotesSource` + `ChatSource` + `BlockSource` = address → Node. Every node carries its container's `Root`.
- `ChatNamer`: names and describes chats (`docs/how-the-sidebar-works.md`, "Naming a chat"). It is
  here, not in `services/`, because it asks `AIService`; it stores through `ChatService`.
- `IdentitySweeper`.
- `InspectionEngine` + the `Inspector` registry = the text-service lifecycle. `SpellInspector` is
  its first producer; `FindInspector` is find-and-replace, the producer that also writes.

### `sieve/clocktest/`

A clock a test moves by hand (`Clock`: `Now`, `AfterFunc`, `Advance`) and `WaitFor`, for the types
that take a `now` and an `afterFunc` (the namers). Imported by tests alone.

### `sieve/ink/`

`docs/how-ink-works.md`.

### `sieve/protocol/` — the wire contract

The single source of truth for every WS frame and typed JSON endpoint: the frame and endpoint
structs and the `Registry` (channel, direction, type, payload, method/path, response kind). The
two WS wires are `GET /api/ws/document/{uuid}` and `GET /api/ws/workspace`.

`AssetURLPrefix` and `NewAssetURL` are the route the app serves an asset at
(`/ui/assets/{container}/{key}`); the store knows no route, and an asset's `ExternalRef` is its
file's store-root relative path. `block/processors` renders asset routes through it.

The generator is `sieve/protocol/gen/` + `tools/protocolgen/`. `go generate ./sieve/protocol`
rebuilds `docs/API.md`, `docs/openapi.yaml`, `docs/asyncapi.yaml` and
`frontend/src/static/generated/protocol.js`.

## 3. Outside `sieve/`

| Package | What it is |
|---|---|
| `main` (`main.go`, `app.go`, `handlers.go`, `embeds.go`) | `main.go` constructs the `JobTracker`, the `WorkspaceBroadcast` (the workspace wire's fan-out primitive) and the `App`, then builds the root `apiHandler`. `apiHandler` owns the chi router and the index wiring; it stays in package main because it reads live `App` store state, and it passes the index handler and the embedded static FS into `Registry.Mount`. |
| `requesthandlers/` | One struct per HTTP concern. `registry.go` (`Registry.Mount`) is the SOLE route-assembly site, so `chi.Walk` inventories the real surface. |
| `ident/` | All ids: `New` = UUIDv7, `Valid`. A leaf BELOW `store/` and `sieve/`, because `store/` cannot import `sieve/`. |
| `store/` | `interfaces.go` (`store.Store`, the only layer that touches disk; every `ExternalRef`, an asset's included, is a store-root relative path, and `Root` the location enclosing a storable and all that belongs to it: a container's own, an asset's owner's), `owned_assets.go` (`store.OwnedAssets`: asset writes for any MetaStorable), `filestore/` (`FileStore`). |
| `watcher/` | `NotesWatcher`, `New`; constructed by `App` at startup. |
