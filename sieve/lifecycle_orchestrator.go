package sieve

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"sieve/logger"
	"sieve/sieve/bound"
	"sieve/sieve/services"
)

// LifecycleOrchestrator decides when the open library changes, and is the one thing that does: it
// opens a library, builds and starts its ServiceProvider, and closes the one it replaces. Whatever
// must reach the open library reads it through Current, or is rebuilt with each provider
// LibraryListener is told of.
//
// A library is opened in full before anything open is touched: the library is opened, its
// provider built and started, and only then is the open provider closed and the new one made
// current, and the LibraryListener told once. A failure before that leaves the open library as it
// was, running, and is returned. Start, OpenLibrary, CreateLibrary and Close run one at a time.
type LifecycleOrchestrator interface {
	// Start opens the best library to start with (services.LibraryService.BestOnStartup over the
	// command line's argument and the environment's choice, then over neither when that one fails
	// to open). With none to open the app is in its no-library state, where Current is nil; the
	// error of a library that failed to open is returned with it.
	Start() error
	// OpenLibrary opens the existing library at path; a folder that is not one is refused.
	OpenLibrary(path string) error
	// CreateLibrary opens the library at path, made in it when the folder is empty or not there.
	CreateLibrary(path string) error
	// Current is the provider of the library open now; nil in the no-library state. After Close
	// it is the closed provider, whose services refuse what would reach the library.
	Current() *ServiceProvider
	// Bound is every service the page calls. It is one value for the run, as Wails binds it once.
	// Its Library is the orchestrator itself and its Desktop the one it was made with; its Editor
	// is pointed at the current provider's editor as each is made current, and is nil in the
	// no-library state.
	Bound() *bound.Services
	// Close closes the current provider, as the app quits.
	Close()
}

// LibraryListener hears that a library was opened and current is now its provider: the
// orchestrator's one announcement of each change of library.
type LibraryListener func(current *ServiceProvider)

// NewLifecycleOrchestrator is the orchestrator of the libraries library opens, whose providers are
// built by providers, each announced to listener. desktop is what the page asks of the desktop.
// cliArg and envVar are the command line's and the environment's choice of the library Start
// opens; either may be "".
func NewLifecycleOrchestrator(library services.LibraryService, providers ProviderFactory, listener LibraryListener, desktop bound.DesktopPort, cliArg, envVar string) LifecycleOrchestrator {
	o := &lifecycleOrchestrator{
		library: library, providers: providers, listener: listener, cliArg: cliArg, envVar: envVar,
	}
	o.bound = &bound.Services{Editor: &bound.Editor{}, Library: &bound.Library{LibraryPort: o}, Desktop: &bound.Desktop{DesktopPort: desktop}}
	return o
}

type lifecycleOrchestrator struct {
	library        services.LibraryService
	providers      ProviderFactory
	listener       LibraryListener
	cliArg, envVar string
	bound          *bound.Services

	mu      sync.Mutex
	current atomic.Pointer[ServiceProvider]
}

func (o *lifecycleOrchestrator) Start() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	best := o.library.BestOnStartup(o.cliArg, o.envVar)
	if best == "" {
		logger.Info("startup: no library to open")
		return nil
	}
	err := o.open(best)
	if err == nil {
		return nil
	}
	logger.Warn("startup: the library did not open", "path", best, "err", err)
	fallback := o.library.BestOnStartup("", "")
	if fallback == "" || fallback == best {
		return err
	}
	if fallbackErr := o.open(fallback); fallbackErr != nil {
		return errors.Join(err, fallbackErr)
	}
	return nil
}

func (o *lifecycleOrchestrator) OpenLibrary(path string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.library.Validate(path); err != nil {
		return fmt.Errorf("%s is not a Sieve library: %w", path, err)
	}
	return o.open(path)
}

func (o *lifecycleOrchestrator) CreateLibrary(path string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.open(path)
}

func (o *lifecycleOrchestrator) Current() *ServiceProvider { return o.current.Load() }

func (o *lifecycleOrchestrator) Bound() *bound.Services { return o.bound }

func (o *lifecycleOrchestrator) Close() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if current := o.current.Load(); current != nil {
		current.Close()
	}
}

// open opens the library at path, builds and starts its provider, then closes the current one and
// makes the new one current; the library open now is left as it is. o.mu must be held.
func (o *lifecycleOrchestrator) open(path string) error {
	lib, err := o.library.Open(path)
	if err != nil {
		return err
	}
	if current := o.current.Load(); current != nil && current.Library.Ref == lib.Ref {
		lib.Close()
		return nil
	}
	next, err := o.providers.NewServiceProvider(lib)
	if err != nil {
		lib.Close()
		return err
	}
	previous := o.current.Load()
	if err := next.Start(); err != nil {
		next.Close()
		if previous != nil {
			previous.RegisterProcessors()
		}
		return err
	}
	if previous != nil {
		previous.Close()
	}
	o.current.Store(next)
	o.bound.Editor.EditorPort = next.Editor
	logger.Info("library open", "root", lib.Ref)
	o.listener(next)
	return nil
}
