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

	"sieve/sieve/block"
	"sieve/sieve/bound"
	"sieve/sieve/command"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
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

func (e *editorAsked) SetActiveTab(uuid string) { _ = e.called("set active tab " + uuid) }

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

func (e *editorAsked) Load(uuid string) (editor.Content, error) {
	return editor.Content{}, e.called("load " + uuid)
}

func (e *editorAsked) Restore(uuid string, version int) (editor.Content, error) {
	return editor.Content{}, e.called(fmt.Sprint("restore ", uuid, " ", version))
}

func (e *editorAsked) ApplyOp(uuid string, op block.BlockOp) (editor.Changes, error) {
	return nil, e.called("op " + uuid + " " + op.Type)
}

func (e *editorAsked) Extract(uuid, kind string, _ []block.ContentEntry, _ block.Action, sourceID string) (editor.Changes, error) {
	return nil, e.called("extract " + uuid + " " + kind + " " + sourceID)
}

func (e *editorAsked) PasteSlice(uuid string, _ block.Anchor, slice [][]block.ContentEntry) (editor.Changes, error) {
	return nil, e.called(fmt.Sprintf("paste slice %s %d", uuid, len(slice)))
}

func (e *editorAsked) Paste(uuid string, _ block.Anchor, views []block.ContentEntry) editor.Pasted {
	_ = e.called(fmt.Sprintf("paste %s %d", uuid, len(views)))
	return editor.Pasted{}
}

func (e *editorAsked) Drop(uuid string, _ block.Anchor, views []block.ContentEntry) editor.Pasted {
	_ = e.called(fmt.Sprintf("drop %s %d", uuid, len(views)))
	return editor.Pasted{}
}

func (e *editorAsked) Place(uuid string, _ block.Anchor, views []block.ContentEntry) editor.Pasted {
	_ = e.called(fmt.Sprintf("place %s %d", uuid, len(views)))
	return editor.Pasted{}
}

func (e *editorAsked) DetectExtractions(uuid, sourceKind string, _ []block.ContentEntry) []block.SupportedActions {
	_ = e.called("detect " + uuid + " " + sourceKind)
	return nil
}

func (e *editorAsked) ReplaceText(uuid string, edit domain.TextEdit) (editor.Change, error) {
	return editor.Change{}, e.called("replace " + uuid + " " + edit.BlockID)
}

func (e *editorAsked) ReplaceTextBatch(uuid, blockID string, edits []domain.TextEdit) (editor.Change, error) {
	return editor.Change{}, e.called(fmt.Sprintf("replace batch %s %s %d", uuid, blockID, len(edits)))
}

func (e *editorAsked) UpdateMarkdown(uuid, markdown string) error {
	return e.called("markdown " + uuid + " " + markdown)
}

func (e *editorAsked) Flush(uuid string) error { return e.called("flush " + uuid) }

func (e *editorAsked) EnterMarkdown(uuid string) (string, error) {
	return "", e.called("enter markdown " + uuid)
}

func (e *editorAsked) EnterWysiwyg(uuid string) (editor.Content, error) {
	return editor.Content{}, e.called("enter wysiwyg " + uuid)
}

func (e *editorAsked) ExportAs(uuid, format string) (string, error) {
	return "", e.called("export " + uuid + " " + format)
}

func (e *editorAsked) Focus(uuid string) { _ = e.called("focus " + uuid) }

func (e *editorAsked) SetPresenting(uuid string, presenting bool) {
	_ = e.called(fmt.Sprintf("presenting %s %t", uuid, presenting))
}

func (e *editorAsked) SetFeature(uuid, feature string, enabled bool, _ map[string]any) (editor.Changes, error) {
	return nil, e.called(fmt.Sprintf("feature %s %s %t", uuid, feature, enabled))
}

func (e *editorAsked) RetryBlockJob(uuid, id string) error {
	return e.called("retry " + uuid + " " + id)
}

func (e *editorAsked) AppendExchange(uuid string, question []domain.SieveBlock) (editor.Changes, error) {
	return nil, e.called(fmt.Sprintf("append exchange %s %d", uuid, len(question)))
}

func (e *editorAsked) NewDocumentFromTranscript(uuid, pageID string) (string, error) {
	return "", e.called("from transcript " + uuid + " " + pageID)
}

func (e *editorAsked) DraftPaste(container string, items [][]block.ContentEntry, native bool) []block.FrontendBlock {
	_ = e.called(fmt.Sprintf("draft paste %s %d %t", container, len(items), native))
	return nil
}

func (e *editorAsked) Mentions(q string) []domain.Candidate {
	_ = e.called("mentions " + q)
	return nil
}

func (e *editorAsked) Resolve(uri string) (domain.OpenTarget, error) {
	return domain.OpenTarget{}, e.called("resolve " + uri)
}

func (e *editorAsked) SetScroll(uuid string, offset int) {
	_ = e.called(fmt.Sprintf("scroll %s %d", uuid, offset))
}

func (e *editorAsked) IgnoreWord(word string) { _ = e.called("ignore " + word) }

func (e *editorAsked) LearnWord(word string) { _ = e.called("learn " + word) }

func (e *editorAsked) SetWorkspaceFeature(feature string, enabled bool, _ map[string]any) error {
	return e.called(fmt.Sprintf("workspace feature %s %t", feature, enabled))
}

func (e *editorAsked) RunCommand(id string, inv command.Invocation) (editor.CommandResult, error) {
	return editor.CommandResult{}, e.called("run " + id + " " + inv.Cmd)
}

func (e *editorAsked) CancelCommand(id string) { _ = e.called("cancel " + id) }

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

func (p *promptsAsked) Addendum(id string) (string, error) { return "", p.called("addendum " + id) }
func (p *promptsAsked) SaveAddendum(id, body string) error {
	return p.called("save addendum " + id + " " + body)
}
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
func (n *notebooksAsked) InkPage(uuid, pageID, renderer string) (notebook.InkPageAnswer, error) {
	return notebook.InkPageAnswer{}, n.called("ink page " + uuid + " " + pageID + " " + renderer)
}
func (n *notebooksAsked) KeepDrawing(uuid, pageID, key, _ string) {
	_ = n.called("keep drawing " + uuid + " " + pageID + " " + key)
}
func (n *notebooksAsked) PageViewed(uuid, pageID string) {
	_ = n.called("viewed " + uuid + " " + pageID)
}
func (n *notebooksAsked) PageDrawn(request string, drawing notebook.DrawnPage) error {
	return n.called(fmt.Sprintf("drawn %s %d", request, len(drawing.PNG)))
}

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
func (d *desktopAsked) Listening()                       { _ = d.called("listening") }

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
			{"SetActiveTab", []any{"c1"}, nil},
			{"OpenTab", []any{"c1"}, refused},
			{"CloseTabs", []any{[]string{"c1", "c2"}}, refused},
			{"MoveTab", []any{2, 0}, refused},
			{"SetUserIntent", []any{"c1", "keep"}, refused},
			{"Load", []any{"c1"}, refused},
			{"Restore", []any{"c1", 3}, refused},
			{"ApplyOp", []any{"c1", block.BlockOp{Type: "delete-block"}}, refused},
			{"Extract", []any{"c1", "todo", []block.ContentEntry(nil), block.Action(""), "b1"}, refused},
			{"PasteSlice", []any{"c1", block.Anchor{}, [][]block.ContentEntry{{}}}, refused},
			{"Paste", []any{"c1", block.Anchor{}, []block.ContentEntry(nil)}, nil},
			{"Drop", []any{"c1", block.Anchor{}, []block.ContentEntry{{}}}, nil},
			{"Place", []any{"c1", block.Anchor{}, []block.ContentEntry{{}}}, nil},
			{"DetectExtractions", []any{"c1", "prose", []block.ContentEntry(nil)}, nil},
			{"ReplaceText", []any{"c1", domain.TextEdit{BlockID: "b1"}}, refused},
			{"ReplaceTextBatch", []any{"c1", "b1", []domain.TextEdit{{}}}, refused},
			{"UpdateMarkdown", []any{"c1", "# x"}, refused},
			{"Flush", []any{"c1"}, refused},
			{"EnterMarkdown", []any{"c1"}, refused},
			{"EnterWysiwyg", []any{"c1"}, refused},
			{"ExportAs", []any{"c1", "html"}, refused},
			{"Focus", []any{"c1"}, nil},
			{"SetPresenting", []any{"c1", true}, nil},
			{"SetFeature", []any{"c1", "find", true, map[string]any(nil)}, refused},
			{"RetryBlockJob", []any{"c1", "b1"}, refused},
			{"AppendExchange", []any{"c1", []domain.SieveBlock(nil)}, refused},
			{"NewDocumentFromTranscript", []any{"n1", "p1"}, refused},
			{"DraftPaste", []any{"c1", [][]block.ContentEntry{{}}, true}, nil},
			{"Mentions", []any{"auth"}, nil},
			{"Resolve", []any{"sieve://c1"}, refused},
			{"SetScroll", []any{"c1", 240}, nil},
			{"IgnoreWord", []any{"teh"}, nil},
			{"LearnWord", []any{"Sieve"}, nil},
			{"SetWorkspaceFeature", []any{domain.FeatureSpellCheck, false, map[string]any(nil)}, refused},
			{"RunCommand", []any{"x1", command.Invocation{Cmd: "btw"}}, refused},
			{"CancelCommand", []any{"x1"}, nil},
		}, []string{"new chat", "rename c1 Plans", "name now c1", "delete c1", "set active tab c1", "open tab c1", "close tabs c1,c2", "move tab 2 0", "intent c1 keep",
			"load c1", "restore c1 3", "op c1 delete-block", "extract c1 todo b1", "paste slice c1 1", "paste c1 0", "drop c1 1", "place c1 1", "detect c1 prose",
			"replace c1 b1", "replace batch c1 b1 1", "markdown c1 # x", "flush c1", "enter markdown c1", "enter wysiwyg c1", "export c1 html",
			"focus c1", "presenting c1 true", "feature c1 find true", "retry c1 b1", "append exchange c1 0", "from transcript n1 p1",
			"draft paste c1 1 true", "mentions auth", "resolve sieve://c1", "scroll c1 240", "ignore teh", "learn Sieve",
			"workspace feature spell-check false", "run x1 btw", "cancel x1"}},
		{"Session", &session.asked, []ask{
			{"TogglePanel", []any{domain.PanelAskPanel}, refused},
			{"Resize", []any{domain.PanelSizes{SidebarWidth: 321}}, refused},
			{"ShowSettingsPanel", []any{"ink"}, refused},
		}, []string{"toggle askpanel", "resize 321", "settings panel ink"}},
		{"Prompts", &prompts.asked, []ask{
			{"Addendum", []any{"prompt:file"}, refused},
			{"SaveAddendum", []any{"prompt:file", "be brief"}, refused},
			{"RemoveAddendum", []any{"prompt:file"}, refused},
		}, []string{"addendum prompt:file", "save addendum prompt:file be brief", "remove addendum prompt:file"}},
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
			{"InkPage", []any{"n1", "p1", "2"}, refused},
			{"KeepDrawing", []any{"n1", "p1", "k1", "<svg/>"}, nil},
			{"PageViewed", []any{"n1", "p1"}, nil},
			{"PageDrawn", []any{"r1", notebook.DrawnPage{PNG: []byte("png")}}, refused},
		}, []string{"live", "open on tablet n1 ", "diary air", "resync n1", "ink page n1 p1 2", "keep drawing n1 p1 k1", "viewed n1 p1", "drawn r1 3"}},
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
			{"Listening", nil, nil},
		}, []string{"url https://example.com", "copy text", "choose Pick", "show c1", "open a1", "reveal a1", "export a1", "ack", "quit", "listening"}},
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
