package bound_test

import (
	"reflect"
	"slices"
	"sync"
	"testing"

	"sieve/sieve/bound"
	"sieve/sieve/domain"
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
	s := bound.NewServices(nil, nil)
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

// library is the ports of one library, each answering its own name: what a call reached says
// which library's service it was.
type library struct {
	name string
	bound.EditorPort
	bound.SessionPort
	bound.PromptsPort
	bound.FoldersPort
	bound.NotebooksPort
}

func (l library) LiveNote() string { return l.name }

func (l library) Addendum(string) (string, error) { return l.name, nil }

func (l library) Move(string, string) (domain.Document, error) { return nil, nil }

func (l library) current() bound.Current {
	return bound.Current{Editor: l, Session: l, Prompts: l, Folders: l, Notebooks: l}
}

// A call made while the library changes reaches one library's service, the one open before the
// change or the one after, never a port read half-written: Point stores every port at once, and
// each call reads them once. Run under -race, a port read racing its write fails here.
func TestServices_ACallDuringASwitchReachesOneLibraryWhole(t *testing.T) {
	s := bound.NewServices(nil, nil)
	a, b := library{name: "a"}, library{name: "b"}
	s.Point(a.current())
	var calls sync.WaitGroup
	reached := make(chan string, 2000)
	for range 4 {
		calls.Go(func() {
			for range 250 {
				addendum, _ := s.Prompts.Addendum("p")
				_, _ = s.Library.Move("u", "")
				for _, name := range []string{s.Notebooks.LiveNote(), addendum} {
					reached <- name
				}
			}
		})
	}
	for i := range 500 {
		s.Point([]library{a, b}[i%2].current())
	}
	calls.Wait()
	close(reached)
	for name := range reached {
		if name != "a" && name != "b" {
			t.Fatalf("a call reached %q, which is no library's", name)
		}
	}
}
