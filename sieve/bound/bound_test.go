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

// Services binds each of its fields once, and a bound service is the methods of the page
// interfaces it embeds and no others: the Wails runtime binds the exported method set of the
// pointer it is given, so a method declared on a bound struct here would be bound beside them.
func TestServices_BindEachFieldItsPageInterfacesAlone(t *testing.T) {
	s := &bound.Services{Editor: &bound.Editor{}, Workspace: &bound.Workspace{}, Prompts: &bound.Prompts{},
		Library: &bound.Library{}, Notebooks: &bound.Notebooks{}, Desktop: &bound.Desktop{}}
	fields := reflect.ValueOf(s).Elem()
	all := s.All()
	if len(all) != fields.NumField() {
		t.Fatalf("binds %d services, want one for each of the %d fields", len(all), fields.NumField())
	}
	for i, service := range all {
		if service.Instance() != fields.Field(i).Interface() {
			t.Errorf("binds %T in the place of %s", service.Instance(), fields.Type().Field(i).Name)
			continue
		}
		typ := reflect.TypeOf(service.Instance())
		var want []string
		for j := range typ.Elem().NumField() {
			field := typ.Elem().Field(j)
			if !field.Anonymous || field.Type.Kind() != reflect.Interface {
				t.Errorf("%v holds %s, which is no page interface it embeds", typ, field.Name)
				continue
			}
			want = append(want, methodNames(field.Type)...)
		}
		slices.Sort(want)
		if got := methodNames(typ); !slices.Equal(got, want) {
			t.Errorf("%v binds %v, want its page interfaces' %v", typ, got, want)
		}
	}
}
