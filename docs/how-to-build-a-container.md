# How to build a container, or add a feature to one

A **container** is a stored thing a person opens in a tab: a document, a chat, a notebook. This is the path a new
container kind takes from disk to the screen, and the shorter path a new feature on an existing kind takes. The
layers are listed in the order a change touches them. Each names its files; the package maps are
`docs/go-packages.md` and `docs/frontend-packages.md`.

The shape in one sentence: **a business service owns the stored thing and knows nothing of pages; `EditorService`
is the one thing the page calls, holds what is open, and tells the page what happened; the page paints what Go
tells it and decides nothing Go owns.**

## 1. A new container kind, Go side

### 1.1 The domain type

`sieve/domain/` holds the type and every operation on its own data. It satisfies `domain.Container`
(`container.go`): `UUID`, `Kind`, `Name`, `Summary`, `Meta`, `Blocks`, `Assets`, `Version`. Its kind is one
`domain.ContainerKind` constant; a typed constant reaches the generated bindings, so the page never spells it.

A container holds blocks. If the new kind needs a new block kind, that is a separate job
(`docs/how-to-intelligent-fenced-blocks.md`); a container has no processor.

### 1.2 The business service

The kind's service owns persistence, naming, search and deletion. It is an exported interface with its
implementation behind it, built by a constructor that returns the interface (`docs/how-to-idiomatic-go.md`).
Where it lives follows the import direction: `sieve/services/` if it needs nothing from `block/`
(`DocumentService`, `ChatService`), or its own package above `block/` if it does (`notebook.NotebookService`).

- **File format.** A service in `services/` cannot import `block/`, so it declares its format as a port in
  `domain` types (`DocumentFormat`, `ChatFormat`) and `block/` implements it with a codec. A service above
  `block/` holds its codec directly.
- **`services.ContainerService`.** `New`, `Rename`, `Delete`, `OpenStored`, `StoreChanged`. Registering the
  service against its store type in `ServiceProvider` (`services.NewContainers`, `sieve/service_provider.go`)
  is what lets `services.Containers` answer "which container does this uuid name" for the new kind, and what
  gives it create, rename and delete through `WorkspaceService` with no code there.
- **It tells Go alone that it wrote.** The service holds a `services.ContainerEvents` and calls `Created`,
  `ContentWritten`, `MetaChanged`, `Moved` or `Deleted` **inside its write lock**, so two writes are told in
  the order they happened. These publish `services.ContainerWritten` and `services.ContainerRemoved`, which
  carry no page name. The service never names, shapes or publishes a page event.

### 1.3 The shadow

What is held in memory while the container is open is a shadow in `sieve/block/` (`ShadowDocument`,
`ShadowChat`, `ShadowNotebook`). It owns the block operations and their snapshots. `EditorService` needs only
`containerShadow` of it (`sieve/editor/container_instance.go`): `SnapshotBlocks`, `SnapshotHolder`,
`TextPlaces`, and a `block.JobHolder` if its blocks run jobs.

### 1.4 Its `ContainerFunctions`

`sieve/editor/container_functions.go` holds one `ContainerFunctions` per kind: how the business services are
used to do what every open container must do. `EditorService` holds an open container as a `ContainerInstance`
(uuid, shadow, the named holders keeping it open, its functions) and asks the functions for everything that
differs by kind:

| Method | What the kind answers |
| --- | --- |
| `kind`, `container`, `traits` | what it is, as stored now, and what a lens may do with it |
| `save`, `close`, `remove` | how it is written, let go of, and deleted |
| `reload`, `adopt` | how it takes up what the store now holds, after another writer |
| `admitRetry`, `claimed`, `settled`, `stuckAfter` | what a block job needs of it |
| `heldAssets`, `storedHeldAssets` | the assets it holds, open or stored |

A kind with nothing to do for a method answers nothing: the Live view's `nodeFunctions` is nearly all of that.
The functions are built once in `NewEditorService` with the kind's service, and chosen where a uuid is opened
(`editorService.open`), which is the one place the editor tells kinds apart. They hold no `EditorService`:
where the editor must act, a method returns the fact (`reloaded`) and the editor acts on it.

**Only a document is dirty.** A kind that writes as it goes (a chat, a notebook) has no dirty state and
publishes none; `document:save-state` belongs to `documentFunctions` alone.

### 1.5 An address for it

If the kind's content can be reached by `sieve://{container}/{leaf}`, it offers a `NodeSource`
(`sieve/editor/router.go`: `Name`, `Search`, `Resolve`) registered with the `Router`. A stored container is
found by uuid through `services.Containers` without one.

### 1.6 What it gets with no code

Tabs, the session, open, close, rename, delete, the events below and the Ask panel are `WorkspaceService` and
`EditorService` working through the contracts above. A new kind adds no tab type, no session field and no event.

## 2. A new feature on a kind

### 2.1 Where the logic goes

Below the facade, in the type that owns the data: an operation on blocks is a shadow method; a rule about the
stored thing is its business service's; a reading of a block that depends on its kind is `block.Registry`'s.

### 2.2 The verb the page calls

The page calls `EditorService` (a container's content, by uuid) or `WorkspaceService` (tabs, the session,
create, rename, delete, commands), never a business service. Add the method to the **page interface** the
service declares: `editor.PageEditor` or `editor.PageWorkspace` (`sieve/editor/editor_service.go`,
`workspace_service.go`). `sieve/bound/bound.go` embeds those interfaces, so the method is bound with no edit
there. A specialist surface with its own page interface (`notebook.PageNotebooks`, `bound.PageDesktop`) is the
exception, for what is not a container's content.

The verb takes a uuid, finds the instance, and works through its functions and shadow. A word the page must
send or read is a Go typed constant in the signature, so it is generated and never typed by hand on either side.

A block job is started as the call's last act (`defer es.DispatchJobIfNeeded(...)`), so the page has its
answer before the job's first event.

### 2.3 Telling the page

Most features need nothing here. A write through the kind's service is heard by `EditorService`
(`containerWritten`), which has the open instance adopt it and publishes `container:updated` with the container
whole and a `change` of `content`, `meta` or `location`; `WorkspaceService` hears the same write and publishes
`session:updated` if a tab now paints differently. A change to one block is `editor:block-changed`.

A new page event is for a fact none of those carry. It is a type with `EventName()` beside its author in
`sieve/editor/changes.go`, published through `domain.EventPublisher`, and registered in `app.go`
(`application.RegisterEvent`), the only Wails-aware code. Its author is `EditorService` or `WorkspaceService`.

**Go code that wants to know** subscribes by type on the bus (`events.Subscribe(domain.Hears[E](fn))`). An
event whose `EventName()` is empty stays in Go. A subscriber is called synchronously in the publisher's call:
it is quick, and it never writes the container it is being told of.

### 2.4 The crossing

```bash
nix develop -c go generate .
```

regenerates `frontend/src/static/generated/bindings/`: the bound methods (`sieve/sieve/bound/`), the models
(the types on both sides of the lens wall) and the event names (`events/index.js`). Commit it with the Go change.

## 3. The page

### 3.1 The provider

A lens never calls Go. It is handed a **provider** (`frontend/src/static/container/`), built by the host for
one uuid, whose methods are the verbs that lens may use: `BlockProviderAdapter` for a document,
`ChatProviderAdapter`, `InkProviderAdapter`, and the read-only `ProviderAdapter` beneath them. A new verb is
one method there that calls the generated binding; a new kind with verbs of its own is one adapter extending
`ProviderAdapter`, and its contract typedef in `frontend/src/static/contract/`.

What the provider holds of the container is `ContainerModel` (`container-model.js`), fed by `container:updated`
and `editor:block-changed`. The lens reads the model and repaints on `onChanged`, so it cannot tell its own
write from anyone else's and needs no code for either.

### 3.2 The lens

A lens is a class in `frontend/src/static/lens/{kind}/` (`docs/frontend-packages.md` §4). It imports generated
**types** only, takes what it needs from its provider and its host (`contract/lens-host.js`), and draws blocks
with the shared renderers (`renderers/`), which draw from a block's attrs alone. Toolbar content is closures the
lens gives the host; the chrome is the host's.

### 3.3 Mounting it

One row in the lens table (`SieveWorkspace.#LENSES`, `frontend/src/static/shell/workspace.js`): the kind, its
lens class and its provider class. A block kind with no row opens read-only in `BlockLens`.

### 3.4 Hearing an event

Module code hears Go on the typed channel, `services.events.on(AppEvent.X, fn)`, with names from the generated
`events/index.js`. An HTMX view refetches on the DOM re-dispatch (`sieve:{name}` on `document`), which
`InvalidationService.REPUBLISHED` lists (`docs/how-the-sidebar-works.md`). The page holds the last session Go
gave it and never writes or re-reads it.

## 4. Tests

- A business service: its own package, against a real store in a temp dir, asserting the `ContainerWritten` /
  `ContainerRemoved` it tells.
- A kind's functions and a new verb: `sieve/editor/`, extending `container_instance_test.go`,
  `editor_service_test.go` or `workspace_service_test.go` with the shared rig in `testhelpers_test.go`;
  collaborators stubbed by embedding their interface. Timers and jobs in a `synctest` bubble
  (`docs/how-to-test-concurrent-code.md`).
- A provider verb and a lens: `frontend/test/`, with the service rig in `test/helpers/`; Go's events driven
  through `services.events.emit`.

## 5. What one verb and one event cost

For a verb: the method on the owning type, the method on the page interface with its implementation, and the
provider method. For an event nothing already carries: the type with its name, the `Publish`, the
`RegisterEvent` line, and the listener. Everything between is generated or already there.
