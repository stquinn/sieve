package sieve

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/services"
)

// stubLibraries is the LibraryService the orchestrator's tests open libraries with: BestOnStartup
// answers choices for the command line's argument, Open opens any path refused does not name, and
// Validate refuses what invalid names. Anything else panics.
type stubLibraries struct {
	services.LibraryService
	choices map[string]string
	refused map[string]bool
	invalid map[string]bool
	opened  []string
}

func (l *stubLibraries) BestOnStartup(cliArg, _ string) string { return l.choices[cliArg] }

func (l *stubLibraries) Open(path string) (services.Library, error) {
	l.opened = append(l.opened, path)
	if l.refused[path] {
		return services.Library{}, errOpen
	}
	return services.Library{Ref: path, Name: path}, nil
}

func (l *stubLibraries) Validate(path string) error {
	if l.invalid[path] {
		return errOpen
	}
	return nil
}

var (
	errOpen  = errors.New("the library does not open")
	errBuild = errors.New("the provider does not build")
)

// stubProviders builds, over a library, a provider of one recordedLifecycle named for the
// library's Ref, which records in told, and a registry of its own holding the library's
// libraryProcessor; a provider whose library unbuilt names fails to build, and one whose library
// unstartable names fails to start.
type stubProviders struct {
	told        *[]string
	unbuilt     map[string]bool
	unstartable map[string]bool
}

func (f stubProviders) NewServiceProvider(lib services.Library) (*ServiceProvider, error) {
	if f.unbuilt[lib.Ref] {
		return nil, errBuild
	}
	var startErr error
	if f.unstartable[lib.Ref] {
		startErr = errOpen
	}
	registry := block.NewRegistry()
	registry.Register(libraryProcessor{ref: lib.Ref})
	return &ServiceProvider{Library: lib, Registry: registry,
		lifecycles: []domain.Lifecycle{&recordedLifecycle{name: lib.Ref, told: f.told, startErr: startErr}},
	}, nil
}

// libraryProcessor is the processor of the kind stubKind over the library ref names. Anything but
// Kind and Shapes panics.
type libraryProcessor struct {
	block.BlockProcessor
	ref string
}

const stubKind = "orchestrator-stub"

func (libraryProcessor) Kind() string                { return stubKind }
func (libraryProcessor) Shapes() []block.RegionShape { return nil }

// registeredLibrary is the library whose processor of stubKind sp's registry holds; "" for none.
func registeredLibrary(sp *ServiceProvider) string {
	if p, ok := sp.Registry.Get(stubKind).(libraryProcessor); ok {
		return p.ref
	}
	return ""
}

// orchestratorRig is an orchestrator over stubLibraries and stubProviders started with cliArg
// "old", which opens the library "old"; announced records each provider announced.
type orchestratorRig struct {
	orch      LifecycleOrchestrator
	libraries *stubLibraries
	providers stubProviders
	told      []string
	announced []*ServiceProvider
}

func newOrchestratorRig(t *testing.T) *orchestratorRig {
	t.Helper()
	rig := &orchestratorRig{libraries: &stubLibraries{
		choices: map[string]string{"old": "old"}, refused: map[string]bool{}, invalid: map[string]bool{},
	}}
	rig.providers = stubProviders{told: &rig.told, unbuilt: map[string]bool{}, unstartable: map[string]bool{}}
	rig.orch = NewLifecycleOrchestrator(rig.libraries, rig.providers,
		func(current *ServiceProvider) { rig.announced = append(rig.announced, current) }, nil, "old", "")
	return rig
}

// Start opens the best library, starts its provider, makes it current and announces it once. With no library to open the app is in its no-library state: nothing
// is current, opened or announced.
func TestLifecycleOrchestrator_Start(t *testing.T) {
	rig := newOrchestratorRig(t)
	if err := rig.orch.Start(); err != nil {
		t.Fatal(err)
	}
	current := rig.orch.Current()
	if current == nil || current.Library.Ref != "old" || !slices.Equal(rig.told, []string{"start old"}) {
		t.Fatalf("current %+v, told %q; want old, started", current, rig.told)
	}
	if len(rig.announced) != 1 || rig.announced[0] != current {
		t.Errorf("announced %v, want the current provider once", rig.announced)
	}
	if err := rig.orch.StartError(); err != nil {
		t.Errorf("StartError = %v after a library opened", err)
	}
	if name := rig.orch.Bound().Library.LibraryName(); name != "old" {
		t.Errorf("the bound library is called %q, want the open library's name", name)
	}

	none := newOrchestratorRig(t)
	none.libraries.choices = map[string]string{}
	if err := none.orch.Start(); err != nil {
		t.Fatal(err)
	}
	if none.orch.Current() != nil || len(none.libraries.opened) != 0 || len(none.announced) != 0 || none.orch.StartError() != nil {
		t.Errorf("with no library: current %v, opened %q, announced %v, StartError %v", none.orch.Current(), none.libraries.opened, none.announced, none.orch.StartError())
	}
	if name := none.orch.Bound().Library.LibraryName(); name != "Library" {
		t.Errorf("with no library the bound library is called %q, want Library", name)
	}
}

// A library chosen on the command line that does not open gives way to the best library chosen
// without it; when that is the same, or none, the app is in its no-library state and the error,
// naming each library that did not open, is returned and kept as StartError.
func TestLifecycleOrchestrator_StartFallsBackWhenTheChoiceDoesNotOpen(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fallback string
		refused  []string
		want     string
	}{
		{"another library", "recent", nil, "recent"},
		{"no other library", "", nil, ""},
		{"the same library", "old", nil, ""},
		{"another library that does not open either", "recent", []string{"recent"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newOrchestratorRig(t)
			rig.libraries.refused["old"] = true
			for _, path := range tc.refused {
				rig.libraries.refused[path] = true
			}
			rig.libraries.choices[""] = tc.fallback
			err := rig.orch.Start()
			current := rig.orch.Current()
			if tc.want == "" {
				if !errors.Is(err, errOpen) || current != nil || rig.orch.StartError() != err {
					t.Errorf("Start = %v, current %v, StartError %v; want errOpen, kept, and no library", err, current, rig.orch.StartError())
				}
				for _, path := range append([]string{"old"}, tc.refused...) {
					if !strings.Contains(err.Error(), "the library at "+path+" did not open: "+errOpen.Error()) {
						t.Errorf("Start = %q, which does not say %s did not open and why", err, path)
					}
				}
				return
			}
			if err != nil || current == nil || current.Library.Ref != tc.want || rig.orch.StartError() != nil {
				t.Errorf("Start = %v, current %v, StartError %v; want %s open", err, current, rig.orch.StartError(), tc.want)
			}
		})
	}
}

// A switch, asked of the bound library as the page asks it, starts the new library's provider
// before it closes the old one, closes the old one once, makes the new one current and announces
// it once.
func TestLifecycleOrchestrator_ASwitchStartsTheNewBeforeItClosesTheOld(t *testing.T) {
	for _, tc := range []struct {
		name string
		open func(o LifecycleOrchestrator, path string) error
	}{
		{"OpenLibrary", func(o LifecycleOrchestrator, path string) error { return o.Bound().Library.OpenLibrary(path) }},
		{"CreateLibrary", func(o LifecycleOrchestrator, path string) error { return o.Bound().Library.CreateLibrary(path) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newOrchestratorRig(t)
			if err := rig.orch.Start(); err != nil {
				t.Fatal(err)
			}
			old := rig.orch.Current()
			if err := tc.open(rig.orch, "new"); err != nil {
				t.Fatal(err)
			}
			current := rig.orch.Current()
			if want := []string{"start old", "start new", "stop old"}; !slices.Equal(rig.told, want) {
				t.Errorf("told %q, want %q", rig.told, want)
			}
			if current == old || current.Library.Ref != "new" || registeredLibrary(current) != "new" || registeredLibrary(old) != "old" {
				t.Errorf("current %+v, processors of %q, the old provider's of %q; want new, each over its own",
					current, registeredLibrary(current), registeredLibrary(old))
			}
			if len(rig.announced) != 2 || rig.announced[1] != current {
				t.Errorf("announced %v, want the new provider once after the old", rig.announced)
			}
		})
	}
}

// A library that does not open, a provider that does not build and one that does not start each
// leave the open library as it was, running and current, announce nothing, and are returned. A
// folder OpenLibrary is given that is not a library is refused before anything is opened.
func TestLifecycleOrchestrator_AFailedSwitchLeavesTheOpenLibraryAsItWas(t *testing.T) {
	for _, tc := range []struct {
		name     string
		prepare  func(rig *orchestratorRig)
		open     func(o LifecycleOrchestrator, path string) error
		want     error
		wantTold []string
	}{
		{"the library does not open", func(rig *orchestratorRig) { rig.libraries.refused["new"] = true },
			LifecycleOrchestrator.CreateLibrary, errOpen, []string{"start old"}},
		{"the provider does not build", func(rig *orchestratorRig) { rig.providers.unbuilt["new"] = true },
			LifecycleOrchestrator.CreateLibrary, errBuild, []string{"start old"}},
		{"the provider does not start", func(rig *orchestratorRig) { rig.providers.unstartable["new"] = true },
			LifecycleOrchestrator.CreateLibrary, errOpen, []string{"start old", "start new"}},
		{"the folder is not a library", func(rig *orchestratorRig) { rig.libraries.invalid["new"] = true },
			LifecycleOrchestrator.OpenLibrary, errOpen, []string{"start old"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newOrchestratorRig(t)
			if err := rig.orch.Start(); err != nil {
				t.Fatal(err)
			}
			old := rig.orch.Current()
			tc.prepare(rig)
			if err := tc.open(rig.orch, "new"); !errors.Is(err, tc.want) {
				t.Errorf("the switch = %v, want %v", err, tc.want)
			}
			if !slices.Equal(rig.told, tc.wantTold) {
				t.Errorf("told %q, want %q", rig.told, tc.wantTold)
			}
			if rig.orch.Current() != old || len(rig.announced) != 1 {
				t.Errorf("current %v, announced %v; want the old library current and nothing more announced", rig.orch.Current(), rig.announced)
			}
		})
	}
}

// Opening the library open now leaves it as it is: no second provider is built or started over
// the same folder, nothing is closed and nothing announced.
func TestLifecycleOrchestrator_OpeningTheOpenLibraryLeavesItAsItIs(t *testing.T) {
	rig := newOrchestratorRig(t)
	if err := rig.orch.Start(); err != nil {
		t.Fatal(err)
	}
	old := rig.orch.Current()
	if err := rig.orch.OpenLibrary("old"); err != nil {
		t.Fatal(err)
	}
	if rig.orch.Current() != old || !slices.Equal(rig.told, []string{"start old"}) || len(rig.announced) != 1 {
		t.Errorf("current %v, told %q, announced %v; want the open library untouched", rig.orch.Current(), rig.told, rig.announced)
	}
}

// Close, as the app quits, closes the current provider; with no library open it closes nothing.
func TestLifecycleOrchestrator_CloseClosesTheCurrentProvider(t *testing.T) {
	rig := newOrchestratorRig(t)
	if err := rig.orch.Start(); err != nil {
		t.Fatal(err)
	}
	rig.orch.Close()
	if want := []string{"start old", "stop old"}; !slices.Equal(rig.told, want) {
		t.Errorf("told %q, want %q", rig.told, want)
	}

	none := newOrchestratorRig(t)
	none.libraries.choices = map[string]string{}
	if err := none.orch.Start(); err != nil {
		t.Fatal(err)
	}
	none.orch.Close()
	if len(none.told) != 0 {
		t.Errorf("told %q with no library open", none.told)
	}
}
