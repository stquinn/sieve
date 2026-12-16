package bound_test

import (
	"reflect"
	"slices"
	"testing"

	"sieve/sieve/bound"
)

// methodNames is the exported method set of t, sorted.
func methodNames(t reflect.Type) []string {
	var names []string
	for i := range t.NumMethod() {
		names = append(names, t.Method(i).Name)
	}
	slices.Sort(names)
	return names
}

// Services binds each service once, and a bound service is its ports' methods and no others: the
// Wails runtime binds the exported method set of the pointer it is given, so the port interfaces
// are the allow-list.
func TestServices_BindExactlyTheirPorts(t *testing.T) {
	s := &bound.Services{Editor: &bound.Editor{}, Session: &bound.Session{}, Prompts: &bound.Prompts{}, Library: &bound.Library{}, Notebooks: &bound.Notebooks{}, Desktop: &bound.Desktop{}}
	ports := map[reflect.Type][]reflect.Type{
		reflect.TypeFor[*bound.Editor]():    {reflect.TypeFor[bound.EditorPort]()},
		reflect.TypeFor[*bound.Session]():   {reflect.TypeFor[bound.SessionPort]()},
		reflect.TypeFor[*bound.Prompts]():   {reflect.TypeFor[bound.PromptsPort]()},
		reflect.TypeFor[*bound.Library]():   {reflect.TypeFor[bound.LibraryPort](), reflect.TypeFor[bound.FoldersPort]()},
		reflect.TypeFor[*bound.Notebooks](): {reflect.TypeFor[bound.NotebooksPort]()},
		reflect.TypeFor[*bound.Desktop]():   {reflect.TypeFor[bound.DesktopPort]()},
	}
	all := s.All()
	if len(all) != len(ports) {
		t.Fatalf("binds %d services, want %d", len(all), len(ports))
	}
	for _, service := range all {
		typ := reflect.TypeOf(service.Instance())
		allowed, ok := ports[typ]
		if !ok {
			t.Errorf("binds %v, which is no service with ports", typ)
			continue
		}
		delete(ports, typ)
		var want []string
		for _, port := range allowed {
			want = append(want, methodNames(port)...)
		}
		slices.Sort(want)
		if got := methodNames(typ); !slices.Equal(got, want) {
			t.Errorf("%v binds %v, want its ports' %v", typ, got, want)
		}
	}
	for missing := range ports {
		t.Errorf("%v is not bound", missing)
	}
}
