# How to write idiomatic Go in Sieve

NORMATIVE for new Go, and for Go a change touches. Decided by Stephen, 2026-12-15 (#356). The
comment rules are `docs/how-to-idiomatic-js.md` §8, which is language-neutral.

## 1. A business service is an interface

A business service is a collaborator, and every collaborator is wired in and stubbed in unit
tests. So it is published as an interface, with its implementation behind it:

```go
// NotebookService owns every notebook: … (the contract: what each method does, requires, guarantees)
type NotebookService interface {
    Load(uuid string) (*domain.Notebook, error)
    Update(uuid string, edit func(*domain.Notebook)) (*domain.Notebook, error)
    // …every method a consumer may call
}

type notebookService struct { … }   // the implementation

func NewNotebookService(st store.Store, …) (NotebookService, error)
```

- The interface is named for the service and lives in the service's own package. The constructor
  returns it. `services.LibraryService` / `fileLibraryService` is the pattern.
- The interface's godoc is the contract. The implementation carries no second copy of it.
- An interface that has several real implementations is the same thing: `services.ContainerService`
  is implemented by `DocumentService`, `ChatService` and `NotebookService`.
- **A service's interface embeds every shared contract the service fulfils** (`interface X extends
  Y`): `NotebookService` embeds `services.ContainerService`. A consumer holds the interface value,
  which has only the methods its interface declares, so without the embed it could not be handed
  where the shared contract is wanted; listing the shared methods again instead is a mirror.

## 2. Consumers hold the interface; the composition root wires it

- A consumer holds the service's interface, never its implementation.
- `sieve.ServiceProvider` is the wiring context: it builds each implementation and hands it to its
  consumers. It is the only place that knows the implementations.
- **A type cannot be made without its collaborators.** They are constructor arguments held in
  unexported fields, so a literal or zero value of the type outside its package has none; a type
  whose zero value is used (`AIBlockMigrator{}`) becomes a constructed one once it needs a
  collaborator.
- Collaborators are constructor arguments. A setter (`SetEvents`, `SetChangeListener`) is used only
  where the wiring order forces it, and is called before the service is shared.

## 3. Other interfaces

- **A page interface** (`PageEditor`, `PageWorkspace`, `PageNotebooks`, `PagePrompts`, …): the
  narrow set of methods the page may call, declared beside the service and embedded by the service's
  own interface, which adds its Go-only methods. It is a security boundary, narrower than the
  service's interface. `sieve/bound` declares nothing of its own for such a service: each bound
  struct is one line embedding the page interface (`Workspace{editor.PageWorkspace}`), so its method
  set, which Wails binds, is the page interface's. Only a page interface whose implementation sits
  above `bound` (`PageLibrary`, `PageDesktop`) is declared there.
- Nothing else. No wrapper type, no method that only forwards, no interface that mirrors another.

## 4. Tests

- **A service's implementation is tested in its own package**, end to end, through the methods of
  its interface, over a `t.TempDir()` store where it stores.
- **The rule: a test uses the real implementation of its own package's services only. Every other
  service is stubbed, through its interface. The one exception is the composition root's
  end-to-end suite, which runs real flows.** No test outside a package constructs that package's
  implementation. A test that needs a collaborator to be in some state first (stored, described,
  synced) stubs that collaborator's answer instead; a fixture that writes another service's data
  breaks the rule.
- **A stub** embeds the interface and overrides only
  what the test expects to be called; any other call panics on the nil interface, so an unexpected
  collaboration fails the test:

  ```go
  type fakeNotebooks struct {
      notebook.NotebookService            // nil: anything not overridden panics
      loaded []string
  }
  func (f *fakeNotebooks) Load(uuid string) (*domain.Notebook, error) { … }
  ```

  A unit test asserts what its unit does and how it calls its collaborators, never what a
  collaborator does in turn.
- **What is not deterministic is always stubbed**: the AI, the radio, the job engine, timers.
- **A flow across services** (a tablet sync to a transcript stored) is tested in a small end-to-end
  suite at the composition root, not in each package's unit suite.
- The rules in `CLAUDE.md` § Design Principles still hold: extend the area's suite, shared
  scaffolding in its test helper, `synctest` for time.

## 5. Applying it

New services follow this from the start. An existing service held as a concrete type is converted
when a change touches it.
