package bound_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"testing"

	"sieve/sieve/block"
	"sieve/sieve/bound"
	"sieve/sieve/services"
	"sieve/store/filestore"
)

// namingRefused is a ChatNamingPort that refuses every chat in words.
type namingRefused struct{ asked []string }

func (n *namingRefused) NameNow(_ context.Context, uuid string) error {
	n.asked = append(n.asked, uuid)
	return errors.New("No AI is configured in Settings, so nothing can name this chat.")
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

// call calls method with args and answers its results, the last of them an error.
func call(method reflect.Value, args ...any) (any, error) {
	var in []reflect.Value
	if method.Type().NumIn() > len(args) {
		in = append(in, reflect.ValueOf(context.Background()))
	}
	for _, arg := range args {
		in = append(in, reflect.ValueOf(arg))
	}
	out := method.Call(in)
	err, _ := out[len(out)-1].Interface().(error)
	if len(out) == 1 {
		return nil, err
	}
	return out[0].Interface(), err
}

// A bound service is its port's methods and no others, whatever the service behind the port has,
// and each call reaches the service the port names when it is made, so a port pointed after
// binding is the one called.
func TestServices_BindExactlyTheirPortsAndDispatchToWhatThePortNamesNow(t *testing.T) {
	s := &bound.Services{Chats: &bound.Chats{}, ChatNaming: &bound.ChatNaming{}}
	binds := methods(s)
	for service, want := range map[string][]string{
		"Chats":      {"Create", "Delete", "Rename"},
		"ChatNaming": {"NameNow"},
	} {
		if got := slices.Sorted(maps.Keys(binds[service])); !slices.Equal(got, want) {
			t.Errorf("%s binds %v, want %v", service, got, want)
		}
	}

	st, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatal(err)
	}
	chats, err := services.NewChatService(st, block.NewChatCodec(block.GlobalRegistry()))
	if err != nil {
		t.Fatal(err)
	}
	naming := &namingRefused{}
	s.Chats.ChatsPort, s.ChatNaming.ChatNamingPort = chats, naming

	made, err := call(binds["Chats"]["Create"], "  Plans  ")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	var chat struct{ UUID, Kind, Name string }
	if b, err := json.Marshal(made); err != nil || json.Unmarshal(b, &chat) != nil || chat.Kind != "chat" || chat.Name != "Plans" {
		t.Fatalf("Create answered %s (%v)", b, err)
	}
	if _, err := call(binds["Chats"]["Rename"], chat.UUID, "Trips"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if got, err := chats.Load(chat.UUID); err != nil || got.Name() != "Trips" {
		t.Fatalf("the chat after Rename: %v, %v", got, err)
	}
	if _, err := call(binds["ChatNaming"]["NameNow"], chat.UUID); err == nil || err.Error() != "No AI is configured in Settings, so nothing can name this chat." {
		t.Errorf("NameNow: %v, want the refusal in words", err)
	}
	if _, err := call(binds["Chats"]["Delete"], chat.UUID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if listed, err := chats.List(); err != nil || len(listed) != 0 || !slices.Equal(naming.asked, []string{chat.UUID}) {
		t.Errorf("after Delete %d chats are listed (%v), and naming was asked of %v", len(listed), err, naming.asked)
	}
}
