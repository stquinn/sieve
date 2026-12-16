package clocktest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// waitAllowance names one test-file function that may use the wall clock, and why.
type waitAllowance struct {
	file     string // slash-separated, relative to the module root
	function string // a function's name, or "Receiver.method" for a method
	reason   string
}

// Reasons shared by several allowances.
const (
	httpReason = "an httptest server answers over a real socket"

	bubbledCallerReason = "runs only inside the bubble its caller opens, which a lexical check cannot see"
)

// waitAllowances is every function in a test file that may wait on the wall clock or read an elapsed
// time from it.
var waitAllowances = []waitAllowance{
	{"requesthandlers/item_crud_test.go", "TestSession_ATabIsStampedViewedWhenItBecomesActive", "orders the LastViewed stamps WorkspaceService takes from the wall clock, across the session read through a running ServiceProvider"},
	{"requesthandlers/testhelpers_test.go", "waitFor", "waits for what a job's goroutine or the store's watcher tells, which no bubble holds"},
	{"sieve/editor/inspection_engine_test.go", "TestInspectionEngine_ADisableDuringADrainStillEndsCleared", "the disable waits on a mutex held across the parked push"},
	{"sieve/ink/helpers_test.go", "inkRig.stop", bubbledCallerReason},
	{"sieve/ink/radio/radio_test.go", "TestBlockingStream", bubbledCallerReason},
	{"sieve/mcp/verbs_test.go", "TestFetchPage_RefusesOn403TimeoutNonHTMLAndEmpty", httpReason},
	{"sieve/notebook/notebook_sync_test.go", "inkRig.stop", bubbledCallerReason},
	{"sieve/services/link_preview_service_test.go", "TestFetchReadable_RefusesNonHTMLStatusTimeoutAndEmpty", httpReason},
}

// wallClockUses returns, as "file function", every function in the tree's test files that calls
// time.Sleep, clocktest.WaitFor or time.Since at a point not lexically inside the function literal
// passed to synctest.Test.
func (m ModuleTree) wallClockUses(t *testing.T) map[string]bool {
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
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil && (testFunc{fn}).usesWallClockOutsideBubbles() {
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

// usesWallClockOutsideBubbles reports whether the function's body calls time.Sleep,
// clocktest.WaitFor or time.Since anywhere but inside a synctest.Test call.
func (f testFunc) usesWallClockOutsideBubbles() bool {
	var bubbles []*ast.CallExpr
	uses := false
	ast.Inspect(f.decl.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch {
		case f.calls(call, "synctest", "Test"):
			bubbles = append(bubbles, call)
		case f.calls(call, "time", "Sleep"), f.calls(call, "clocktest", "WaitFor"), f.calls(call, "time", "Since"):
			inside := false
			for _, b := range bubbles {
				inside = inside || (b.Pos() <= call.Pos() && call.End() <= b.End())
			}
			uses = uses || !inside
		}
		return true
	})
	return uses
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

// A test waits on the wall clock, by time.Sleep or WaitFor, or reads an elapsed time from it, by
// time.Since, only inside a synctest bubble, unless it is named in waitAllowances with its reason.
func TestTestsUseTheWallClockOnlyWhereAllowed(t *testing.T) {
	found := FindModuleTree(t).wallClockUses(t)
	allowed := map[string]bool{}
	for _, a := range waitAllowances {
		key := a.file + " " + a.function
		allowed[key] = true
		if a.reason == "" {
			t.Errorf("the allowance for %s gives no reason", key)
		}
		if !found[key] {
			t.Errorf("%s is allowed to use the wall clock but no longer does: remove its allowance", key)
		}
	}
	for key := range found {
		if !allowed[key] {
			t.Errorf("%s calls time.Sleep, clocktest.WaitFor or time.Since outside a synctest.Test bubble", key)
		}
	}
}
