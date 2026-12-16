package clocktest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// goAllowance names one non-test file that may start a goroutine, and the owner that starts, stops
// and waits for what it starts.
type goAllowance struct {
	file   string // slash-separated, relative to the module root
	reason string
}

// goAllowances is every non-test file of the module, tools/ apart, that holds a go statement. What
// would be a goroutine anywhere else is an announcement, made on the caller's goroutine before the
// call that caused it returns, or work with an end, made a job on the JobEngine.
var goAllowances = []goAllowance{
	{"app.go", "App: beforeClose's close watchdog and Quit's forced exit, a safety net that sleeps and then acts; nothing stops or waits for it, by design"},
	{"main.go", "main: the loopback listener's http.Serve, which lives as long as the process"},
	{"signal_linux.go", "startSignalFixer: keeps SA_ONSTACK on the SIGSEGV handler for as long as the process lives"},
	{"sieve/editor/editor_service.go", "EditorService.DispatchJobIfNeeded: a block job's run, counted in jobsWG and waited for by WaitForJobs"},
	{"sieve/ink/ink_service.go", "InkService: the link loop, started by Start and stopped and waited for by Stop"},
	{"sieve/ink/link/session.go", "Session.Run: the ack loop, started by Run and stopped as Run returns"},
	{"sieve/ink/radio/bounded.go", "bounded.run: a Bluetooth call that cannot be cancelled, left to finish unwatched once its wait has been given up"},
	{"sieve/ink/radio/memory.go", "Memory.Dial: the companion's end of an in-memory link, served until the link closes or Drop closes it"},
	{"sieve/notebook/notebook_sync.go", "NotebookService's sync: each session's descriptionSender, started as the session begins and ended and waited for as it ends; each listenerFeed's drain, which runs while its queue holds events and ends when it is empty"},
	{"sieve/notebook/page_images.go", "PageImages: one drawing of a page, shared by every request for it and bounded by its PageDrawer; a request that gives up leaves it to finish"},
	{"sieve/services/job_engine.go", "JobEngine: each category's pool of workers, started on its first job and stopped and waited for by Stop"},
	{"watcher/watcher.go", "NotesWatcher: its event loop, started by New and stopped and waited for by Close"},
}

// goStatements is every non-test Go file of the tree, outside tools/, that holds a go statement,
// slash-separated and relative to the root. tools/ is out of the rule: it holds the developer's own
// programs, which are no part of Sieve.
func (m ModuleTree) goStatements(t *testing.T) map[string]bool {
	t.Helper()
	found := map[string]bool{}
	m.GoFiles(t, func(path string) {
		rel := m.Rel(path)
		if strings.HasSuffix(path, "_test.go") || strings.HasPrefix(rel, "tools/") {
			return
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Errorf("parse %s: %v", path, err)
			return
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if _, ok := n.(*ast.GoStmt); ok {
				found[rel] = true
			}
			return !found[rel]
		})
	})
	return found
}

// A non-test file starts a goroutine only when it is named in goAllowances with the owner that
// starts, stops and waits for it, and every file named there still starts one.
func TestGoroutinesAreStartedOnlyWhereAllowed(t *testing.T) {
	found := FindModuleTree(t).goStatements(t)
	allowed := map[string]bool{}
	for _, a := range goAllowances {
		allowed[a.file] = true
		if a.reason == "" {
			t.Errorf("the allowance for %s gives no reason", a.file)
		}
		if !found[a.file] {
			t.Errorf("%s is allowed to start a goroutine but no longer does: remove its allowance", a.file)
		}
	}
	for file := range found {
		if !allowed[file] {
			t.Errorf("%s holds a go statement: an announcement is made on the caller's goroutine, work with an end is a job on the JobEngine, and a loop as long-lived as its owner is named in goAllowances with that owner", file)
		}
	}
}
