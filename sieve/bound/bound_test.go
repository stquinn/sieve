package bound_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"sieve/sieve/bound"
	"sieve/sieve/domain"
	"sieve/sieve/notebook"
)

// asked records each call a port is asked, one line each, and answers every call that can fail
// with err. Each port's methods are its own, below.
type asked struct {
	calls []string
	err   error
}

// called records line and answers err.
func (a *asked) called(line string) error {
	a.calls = append(a.calls, line)
	return a.err
}

// editorAsked is an EditorPort that records each call.
type editorAsked struct{ asked }

func (e *editorAsked) NewContainer(kind domain.ContainerKind) (domain.Container, error) {
	return nil, e.called("new " + string(kind))
}

func (e *editorAsked) Rename(uuid, name string) (domain.Container, error) {
	return nil, e.called("rename " + uuid + " " + name)
}

func (e *editorAsked) Delete(uuid string) error { return e.called("delete " + uuid) }

func (e *editorAsked) NameNow(_ context.Context, uuid string) error {
	return e.called("name now " + uuid)
}

func (e *editorAsked) ActiveContainer() string {
	_ = e.called("active")
	return ""
}

func (e *editorAsked) OpenTab(id string) (domain.Tab, error) {
	return domain.Tab{}, e.called("open tab " + id)
}

func (e *editorAsked) CloseTabs(ids []string) (domain.Tab, error) {
	return domain.Tab{}, e.called("close tabs " + strings.Join(ids, ","))
}

func (e *editorAsked) MoveTab(from, to int) error {
	return e.called(fmt.Sprintf("move tab %d %d", from, to))
}

func (e *editorAsked) SetUserIntent(uuid, intent string) (domain.Container, error) {
	return nil, e.called("intent " + uuid + " " + intent)
}

// sessionAsked is a SessionPort that records each call.
type sessionAsked struct{ asked }

func (s *sessionAsked) TogglePanel(panel domain.Panel) error {
	return s.called("toggle " + string(panel))
}
func (s *sessionAsked) Resize(sizes domain.PanelSizes) error {
	return s.called(fmt.Sprintf("resize %d", sizes.SidebarWidth))
}
func (s *sessionAsked) ShowSettingsPanel(tab string) error {
	return s.called("settings panel " + tab)
}

// promptsAsked is a PromptsPort that records each call.
type promptsAsked struct{ asked }

func (p *promptsAsked) RemoveAddendum(id string) error { return p.called("remove addendum " + id) }

// libraryAsked is a LibraryPort that records each call.
type libraryAsked struct{ asked }

func (l *libraryAsked) OpenLibrary(path string) error   { return l.called("open " + path) }
func (l *libraryAsked) CreateLibrary(path string) error { return l.called("create " + path) }
func (l *libraryAsked) Move(uuid, folder string) (domain.Document, error) {
	return nil, l.called("move " + uuid + " " + folder)
}

// notebooksAsked is a NotebooksPort that records each call.
type notebooksAsked struct{ asked }

func (n *notebooksAsked) LiveNote() string {
	_ = n.called("live")
	return ""
}
func (n *notebooksAsked) OpenOnTablet(uuid, pageID string) (notebook.Opening, error) {
	return notebook.Opening{}, n.called("open on tablet " + uuid + " " + pageID)
}
func (n *notebooksAsked) DiaryToday(deviceID string) (string, error) {
	return "", n.called("diary " + deviceID)
}
func (n *notebooksAsked) Resync(uuid string) error { return n.called("resync " + uuid) }

// desktopAsked is a DesktopPort that records each call.
type desktopAsked struct{ asked }

func (d *desktopAsked) OpenURL(url string) error   { return d.called("url " + url) }
func (d *desktopAsked) CopyText(text string) error { return d.called("copy " + text) }
func (d *desktopAsked) ChooseDirectory(title string) (string, error) {
	return "", d.called("choose " + title)
}
func (d *desktopAsked) ShowInFiles(id string) error      { return d.called("show " + id) }
func (d *desktopAsked) OpenAsset(address string) error   { return d.called("open " + address) }
func (d *desktopAsked) RevealAsset(address string) error { return d.called("reveal " + address) }
func (d *desktopAsked) ExportAsset(address string) error { return d.called("export " + address) }
func (d *desktopAsked) ClosingAck()                      { _ = d.called("ack") }
func (d *desktopAsked) Quit()                            { _ = d.called("quit") }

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

// call calls method with args, a context first when it takes one, and answers its error; nil for
// a method that answers nothing.
func call(method reflect.Value, args ...any) error {
	var in []reflect.Value
	if method.Type().NumIn() > len(args) {
		in = append(in, reflect.ValueOf(context.Background()))
	}
	for _, arg := range args {
		in = append(in, reflect.ValueOf(arg))
	}
	out := method.Call(in)
	if len(out) == 0 {
		return nil
	}
	err, _ := out[len(out)-1].Interface().(error)
	return err
}

// A bound service is its port's methods and no others, whatever the service behind the port has,
// and each call reaches the service the port names when it is made, so a port pointed after
// binding is the one called; what it refuses with reaches the caller.
func TestServices_BindExactlyTheirPortsAndDispatchToWhatThePortNamesNow(t *testing.T) {
	s := &bound.Services{Editor: &bound.Editor{}, Session: &bound.Session{}, Prompts: &bound.Prompts{}, Library: &bound.Library{}, Notebooks: &bound.Notebooks{}, Desktop: &bound.Desktop{}}
	binds := methods(s)
	if got := slices.Sorted(maps.Keys(binds)); !slices.Equal(got, []string{"Desktop", "Editor", "Library", "Notebooks", "Prompts", "Session"}) {
		t.Fatalf("binds %v, want the Desktop, the Editor, the Library, the Notebooks, the Prompts and the Session", got)
	}

	refused := errors.New("This is not something Sieve can name.")
	editor, library, desktop := &editorAsked{asked{err: refused}}, &libraryAsked{asked{err: refused}}, &desktopAsked{asked{err: refused}}
	session, prompts, notebooks := &sessionAsked{asked{err: refused}}, &promptsAsked{asked{err: refused}}, &notebooksAsked{asked{err: refused}}
	s.Editor.EditorPort, s.Library.LibraryPort, s.Library.FoldersPort, s.Desktop.DesktopPort = editor, library, library, desktop
	s.Session.SessionPort, s.Prompts.PromptsPort, s.Notebooks.NotebooksPort = session, prompts, notebooks
	type ask struct {
		method string
		args   []any
		answer error
	}
	for _, c := range []struct {
		service string
		port    *asked
		asks    []ask
		want    []string
	}{
		{"Editor", &editor.asked, []ask{
			{"NewContainer", []any{domain.ChatKind}, refused},
			{"Rename", []any{"c1", "Plans"}, refused},
			{"NameNow", []any{"c1"}, refused},
			{"Delete", []any{"c1"}, refused},
			{"ActiveContainer", nil, nil},
			{"OpenTab", []any{"c1"}, refused},
			{"CloseTabs", []any{[]string{"c1", "c2"}}, refused},
			{"MoveTab", []any{2, 0}, refused},
			{"SetUserIntent", []any{"c1", "keep"}, refused},
		}, []string{"new chat", "rename c1 Plans", "name now c1", "delete c1", "active", "open tab c1", "close tabs c1,c2", "move tab 2 0", "intent c1 keep"}},
		{"Session", &session.asked, []ask{
			{"TogglePanel", []any{domain.PanelAskPanel}, refused},
			{"Resize", []any{domain.PanelSizes{SidebarWidth: 321}}, refused},
			{"ShowSettingsPanel", []any{"ink"}, refused},
		}, []string{"toggle askpanel", "resize 321", "settings panel ink"}},
		{"Prompts", &prompts.asked, []ask{
			{"RemoveAddendum", []any{"prompt:file"}, refused},
		}, []string{"remove addendum prompt:file"}},
		{"Library", &library.asked, []ask{
			{"OpenLibrary", []any{"/notes"}, refused},
			{"CreateLibrary", []any{"/fresh"}, refused},
			{"Move", []any{"c1", "Ideas"}, refused},
		}, []string{"open /notes", "create /fresh", "move c1 Ideas"}},
		{"Notebooks", &notebooks.asked, []ask{
			{"LiveNote", nil, nil},
			{"OpenOnTablet", []any{"n1", ""}, refused},
			{"DiaryToday", []any{"air"}, refused},
			{"Resync", []any{"n1"}, refused},
		}, []string{"live", "open on tablet n1 ", "diary air", "resync n1"}},
		{"Desktop", &desktop.asked, []ask{
			{"OpenURL", []any{"https://example.com"}, refused},
			{"CopyText", []any{"text"}, refused},
			{"ChooseDirectory", []any{"Pick"}, refused},
			{"ShowInFiles", []any{"c1"}, refused},
			{"OpenAsset", []any{"a1"}, refused},
			{"RevealAsset", []any{"a1"}, refused},
			{"ExportAsset", []any{"a1"}, refused},
			{"ClosingAck", nil, nil},
			{"Quit", nil, nil},
		}, []string{"url https://example.com", "copy text", "choose Pick", "show c1", "open a1", "reveal a1", "export a1", "ack", "quit"}},
	} {
		t.Run(c.service, func(t *testing.T) {
			var want []string
			for _, a := range c.asks {
				want = append(want, a.method)
			}
			if got := slices.Sorted(maps.Keys(binds[c.service])); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
				t.Errorf("binds %v, want %v", got, slices.Sorted(slices.Values(want)))
			}
			for _, a := range c.asks {
				if err := call(binds[c.service][a.method], a.args...); !errors.Is(err, a.answer) {
					t.Errorf("%s: %v, want %v", a.method, err, a.answer)
				}
			}
			if !slices.Equal(c.port.calls, c.want) {
				t.Errorf("the port was asked %v, want %v", c.port.calls, c.want)
			}
		})
	}
}
