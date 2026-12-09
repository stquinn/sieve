package clocktest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// waitAllowance names one test-file function that may wait on the wall clock, and why.
type waitAllowance struct {
	file     string // slash-separated, relative to the module root
	function string // a function's name, or "Receiver.method" for a method
	reason   string
}

// Reasons shared by several allowances.
const (
	netReason     = "the ink rig's testRadio serves the companion over a loopback TCP socket"
	httpReason    = "an httptest server answers over a real socket"
	socketsReason = "socket suite, #357 step 3"
)

// waitAllowances is every function in a test file that may wait on the wall clock.
var waitAllowances = []waitAllowance{
	{"requesthandlers/item_crud_test.go", "TestChatRenameAndDescribe_NameTheChatWhereverItIsShown", socketsReason},
	{"requesthandlers/item_crud_test.go", "TestTabStrip_ATabIsStampedViewedWhenItBecomesActive", socketsReason},
	{"requesthandlers/ws_broadcast_test.go", "TestWorkspaceBroadcast_EveryContainerWriteIsToldByItsFrames", socketsReason},
	{"requesthandlers/ws_document_frames_test.go", "TestWS_Focus_RaisesTheDocumentsFocusCount", socketsReason},
	{"requesthandlers/ws_takeover_test.go", "awaitReading", "waits for the server to finish connecting a real socket"},
	{"requesthandlers/ws_workspace_test.go", "waitFor", socketsReason},
	{"sieve/editor/inspection_engine_test.go", "TestInspectionEngine_ADisableDuringADrainStillEndsCleared", "the disable waits on a mutex held across the parked push"},
	{"sieve/ink/ink_service_test.go", "awaitHeard", netReason},
	{"sieve/ink/ink_service_test.go", "inkRig.await", netReason},
	{"sieve/ink/ink_service_test.go", "inkRig.awaitLog", netReason},
	{"sieve/ink/ink_service_test.go", "inkRig.awaitMetas", netReason},
	{"sieve/ink/ink_service_test.go", "TestInkService_ACatchUpIsHeardWhenItIsPublished", netReason},
	{"sieve/ink/ink_service_test.go", "TestInkService_ALinkEndingMidCatchUpFinishesEveryJob", netReason},
	{"sieve/ink/ink_service_test.go", "TestInkService_ANoteHoldingAnUnknownOpIsParkedAndTheNextReplicates", netReason},
	{"sieve/ink/ink_service_test.go", "TestInkService_ARadioThatCannotDialIsQuietOrUnsupported", netReason},
	{"sieve/ink/ink_service_test.go", "TestInkService_ATitleSyncedFromTheTabletNamesTheNote", netReason},
	{"sieve/ink/ink_service_test.go", "TestInkService_DisabledNeverDials", netReason},
	{"sieve/ink/ink_service_test.go", "TestInkService_InvalidatesOnChangesAndThrottlesTheCatchUp", netReason},
	{"sieve/ink/ink_service_test.go", "TestInkService_ListenersHearEventsInOrderAndASlowOneStallsNothing", netReason},
	{"sieve/mcp/verbs_test.go", "TestFetchPage_RefusesOn403TimeoutNonHTMLAndEmpty", httpReason},
	{"sieve/services/link_preview_service_test.go", "TestFetchReadable_RefusesNonHTMLStatusTimeoutAndEmpty", httpReason},
	{"sieve/services/link_preview_service_test.go", "TestFetchTitle", httpReason},
}

// wallClockWaits returns, as "file function", every function in the tree's test files that calls
// time.Sleep or clocktest.WaitFor at a point not lexically inside the function literal passed to
// synctest.Test.
func (m ModuleTree) wallClockWaits(t *testing.T) map[string]bool {
	t.Helper()
	found := map[string]bool{}
	m.GoFiles(t, func(path string) {
		if !strings.HasSuffix(path, "_test.go") {
			return
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Errorf("parse %s: %v", path, err)
			return
		}
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil && (testFunc{fn}).waitsOutsideBubbles() {
				found[m.Rel(path)+" "+testFunc{fn}.name()] = true
			}
		}
	})
	return found
}

// testFunc is one function declared in a test file.
type testFunc struct{ decl *ast.FuncDecl }

// name is the function's name, prefixed by its receiver's type name for a method.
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

// waitsOutsideBubbles reports whether the function's body calls time.Sleep or clocktest.WaitFor
// anywhere but inside a synctest.Test call.
func (f testFunc) waitsOutsideBubbles() bool {
	var bubbles []*ast.CallExpr
	waits := false
	ast.Inspect(f.decl.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch {
		case f.calls(call, "synctest", "Test"):
			bubbles = append(bubbles, call)
		case f.calls(call, "time", "Sleep"), f.calls(call, "clocktest", "WaitFor"):
			inside := false
			for _, b := range bubbles {
				inside = inside || (b.Pos() <= call.Pos() && call.End() <= b.End())
			}
			waits = waits || !inside
		}
		return true
	})
	return waits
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

// A test waits on the wall clock, by time.Sleep or WaitFor, only inside a synctest bubble, unless
// it is named in waitAllowances with its reason.
func TestTestsWaitOnTheWallClockOnlyWhereAllowed(t *testing.T) {
	found := FindModuleTree(t).wallClockWaits(t)
	allowed := map[string]bool{}
	for _, a := range waitAllowances {
		key := a.file + " " + a.function
		allowed[key] = true
		if a.reason == "" {
			t.Errorf("the allowance for %s gives no reason", key)
		}
		if !found[key] {
			t.Errorf("%s is allowed to wait on the wall clock but no longer does: remove its allowance", key)
		}
	}
	for key := range found {
		if !allowed[key] {
			t.Errorf("%s calls time.Sleep or clocktest.WaitFor outside a synctest.Test bubble", key)
		}
	}
}
