package radio

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// sleepAllowance names one test-file function that may call time.Sleep outside
// a synctest bubble, and why.
type sleepAllowance struct {
	file     string // slash-separated, relative to the module root
	function string // a function's name, or "Receiver.method" for a method
	reason   string
}

// Reasons shared by several allowances.
const (
	netReason    = "the ink rig's testRadio serves the companion over a loopback TCP socket"
	engineReason = "a JobEngine's workers never end"
	outsideScope = "a package outside the synctest conversion"
)

// sleepAllowances is every function in a test file that may sleep on the wall
// clock.
var sleepAllowances = []sleepAllowance{
	{"ident/ident_test.go", "TestNew_SortsChronologically", outsideScope},
	{"nativedrop/bucket_test.go", "TestBucket_TakeWaitsForPut", outsideScope},
	{"requesthandlers/item_crud_test.go", "TestTabStrip_ATabIsStampedViewedWhenItBecomesActive", "socket suite, #357 step 3"},
	{"requesthandlers/ws_broadcast_test.go", "TestWorkspaceBroadcast_EveryContainerWriteIsToldByItsFrames", "socket suite, #357 step 3"},
	{"requesthandlers/ws_document_frames_test.go", "TestWS_Focus_RaisesTheDocumentsFocusCount", "socket suite, #357 step 3"},
	{"requesthandlers/ws_workspace_test.go", "waitFor", "socket suite, #357 step 3"},
	{"sieve/editor/editor_document_jobs_test.go", "recordingFiler.EvaluateAndFileDoc", engineReason},
	{"sieve/editor/inspection_engine_test.go", "TestInspectionEngine_ADisableDuringADrainStillEndsCleared", "the disable waits on a mutex held across the parked push"},
	{"sieve/ink/ink_service_test.go", "awaitHeard", netReason},
	{"sieve/ink/ink_service_test.go", "inkRig.await", netReason},
	{"sieve/ink/ink_service_test.go", "inkRig.awaitLog", netReason},
	{"sieve/ink/ink_service_test.go", "inkRig.awaitMetas", netReason},
	{"sieve/ink/ink_service_test.go", "TestInkService_ACatchUpIsHeardWhenItIsPublished", netReason},
	{"sieve/ink/ink_service_test.go", "TestInkService_ARadioThatCannotDialIsQuietOrUnsupported", netReason},
	{"sieve/ink/ink_service_test.go", "TestInkService_DisabledNeverDials", netReason},
	{"sieve/ink/ink_service_test.go", "TestInkService_InvalidatesOnChangesAndThrottlesTheCatchUp", netReason},
	{"sieve/ink/ink_service_test.go", "TestInkService_ListenersHearEventsInOrderAndASlowOneStallsNothing", netReason},
	{"sieve/ink/note_namer_test.go", "TestNoteNamer_NameNowNamesANoteAtOnce", engineReason},
	{"sieve/mcp/verbs_test.go", "TestFetchPage_RefusesOn403TimeoutNonHTMLAndEmpty", "an httptest server answers over a real socket"},
	{"sieve/services/job_engine_test.go", "concurrencyProbe", engineReason},
	{"sieve/services/link_preview_service_test.go", "TestFetchReadable_RefusesNonHTMLStatusTimeoutAndEmpty", "an httptest server answers over a real socket"},
	{"sieve/services/link_preview_service_test.go", "TestFetchTitle", "an httptest server answers over a real socket"},
}

// wallClockSleeps returns, as "file function", every function in the tree's
// test files that calls time.Sleep at a point not lexically inside the
// function literal passed to synctest.Test.
func (m moduleTree) wallClockSleeps(t *testing.T) map[string]bool {
	t.Helper()
	found := map[string]bool{}
	m.goFiles(t, func(path string) {
		if !strings.HasSuffix(path, "_test.go") {
			return
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Errorf("parse %s: %v", path, err)
			return
		}
		rel, _ := filepath.Rel(m.root, path)
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil && (testFunc{fn}).sleepsOutsideBubbles() {
				found[filepath.ToSlash(rel)+" "+testFunc{fn}.name()] = true
			}
		}
	})
	return found
}

// testFunc is one function declared in a test file.
type testFunc struct{ decl *ast.FuncDecl }

// name is the function's name, prefixed by its receiver's type name for a
// method.
func (f testFunc) name() string {
	if f.decl.Recv == nil || len(f.decl.Recv.List) == 0 {
		return f.decl.Name.Name
	}
	recv := f.decl.Recv.List[0].Type
	if star, ok := recv.(*ast.StarExpr); ok {
		recv = star.X
	}
	if index, ok := recv.(*ast.IndexExpr); ok {
		recv = index.X
	}
	if ident, ok := recv.(*ast.Ident); ok {
		return ident.Name + "." + f.decl.Name.Name
	}
	return f.decl.Name.Name
}

// sleepsOutsideBubbles reports whether the function's body calls time.Sleep
// anywhere but inside a synctest.Test call.
func (f testFunc) sleepsOutsideBubbles() bool {
	var bubbles []*ast.CallExpr
	sleeps := false
	ast.Inspect(f.decl.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch {
		case f.calls(call, "synctest", "Test"):
			bubbles = append(bubbles, call)
		case f.calls(call, "time", "Sleep"):
			inside := false
			for _, b := range bubbles {
				inside = inside || (b.Pos() <= call.Pos() && call.End() <= b.End())
			}
			sleeps = sleeps || !inside
		}
		return true
	})
	return sleeps
}

// calls reports whether call is a call of pkg.name.
func (testFunc) calls(call *ast.CallExpr, pkg, name string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	ident, ok := sel.X.(*ast.Ident)
	return ok && ident.Name == pkg
}

func TestTestsSleepOnlyInsideSynctestBubbles(t *testing.T) {
	found := findModuleTree(t).wallClockSleeps(t)
	allowed := map[string]bool{}
	for _, a := range sleepAllowances {
		key := a.file + " " + a.function
		allowed[key] = true
		if a.reason == "" {
			t.Errorf("the allowance for %s gives no reason", key)
		}
		if !found[key] {
			t.Errorf("%s is allowed to sleep on the wall clock but no longer does: remove its allowance", key)
		}
	}
	for key := range found {
		if !allowed[key] {
			t.Errorf("%s calls time.Sleep outside a synctest.Test bubble", key)
		}
	}
}
