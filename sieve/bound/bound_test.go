package bound_test

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"testing"

	"sieve/sieve/bound"
	"sieve/sieve/domain"
)

// editorAsked is an EditorPort that records each call, one line each, and answers every call with
// err.
type editorAsked struct {
	calls []string
	err   error
}

func (e *editorAsked) NewContainer(kind domain.ContainerKind) (domain.Container, error) {
	e.calls = append(e.calls, "new "+string(kind))
	return nil, e.err
}

func (e *editorAsked) Rename(uuid, name string) (domain.Container, error) {
	e.calls = append(e.calls, "rename "+uuid+" "+name)
	return nil, e.err
}

func (e *editorAsked) Delete(uuid string) error {
	e.calls = append(e.calls, "delete "+uuid)
	return e.err
}

func (e *editorAsked) NameNow(_ context.Context, uuid string) error {
	e.calls = append(e.calls, "name now "+uuid)
	return e.err
}

// methods is the methods of every service s binds, by service and method name, as the Wails
// runtime finds them: the exported method set of the pointer it is given (application.NewService),
// each called on that pointer.
func methods(s *bound.Services) map[string]map[string]reflect.Value {
	out := map[string]map[string]reflect.Value{}
	for _, service := range s.All() {
		v := reflect.ValueOf(service.Instance())
		named := map[string]reflect.Value{}
		for i := range v.Type().NumMethod() {
			named[v.Type().Method(i).Name] = v.Method(i)
		}
		out[v.Type().Elem().Name()] = named
	}
	return out
}

// call calls method with args, a context first when it takes one, and answers its error.
func call(method reflect.Value, args ...any) error {
	var in []reflect.Value
	if method.Type().NumIn() > len(args) {
		in = append(in, reflect.ValueOf(context.Background()))
	}
	for _, arg := range args {
		in = append(in, reflect.ValueOf(arg))
	}
	out := method.Call(in)
	err, _ := out[len(out)-1].Interface().(error)
	return err
}

// A bound service is its port's methods and no others, whatever the service behind the port has,
// and each call reaches the service the port names when it is made, so a port pointed after
// binding is the one called; what it refuses with reaches the caller.
func TestServices_BindExactlyTheirPortsAndDispatchToWhatThePortNamesNow(t *testing.T) {
	s := &bound.Services{Editor: &bound.Editor{}}
	binds := methods(s)
	if got := slices.Sorted(maps.Keys(binds)); !slices.Equal(got, []string{"Editor"}) {
		t.Fatalf("binds %v, want only the Editor", got)
	}
	if got, want := slices.Sorted(maps.Keys(binds["Editor"])), []string{"Delete", "NameNow", "NewContainer", "Rename"}; !slices.Equal(got, want) {
		t.Errorf("the Editor binds %v, want %v", got, want)
	}

	refused := errors.New("This is not something Sieve can name.")
	editor := &editorAsked{err: refused}
	s.Editor.EditorPort = editor
	for _, c := range []struct {
		method string
		args   []any
	}{
		{"NewContainer", []any{domain.ChatKind}},
		{"Rename", []any{"c1", "Plans"}},
		{"NameNow", []any{"c1"}},
		{"Delete", []any{"c1"}},
	} {
		if err := call(binds["Editor"][c.method], c.args...); !errors.Is(err, refused) {
			t.Errorf("%s: %v, want the port's refusal", c.method, err)
		}
	}
	if wantCalls := []string{"new chat", "rename c1 Plans", "name now c1", "delete c1"}; !slices.Equal(editor.calls, wantCalls) {
		t.Errorf("the port was asked %v, want %v", editor.calls, wantCalls)
	}
}
