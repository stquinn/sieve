package services_test

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/services"
	"sieve/store"
	"sieve/store/filestore"
)

// newTestChats builds the chat service over a temporary store and the real codec.
func newTestChats(t *testing.T) (*services.ChatService, *filestore.FileStore) {
	t.Helper()
	st := newTestStore(t)
	return chatsOver(t, st), st
}

// chatsOver is the chat service over st and the real codec.
func chatsOver(t *testing.T, st *filestore.FileStore) *services.ChatService {
	t.Helper()
	chats, err := services.NewChatService(st, block.NewChatCodec(block.GlobalRegistry()))
	if err != nil {
		t.Fatalf("NewChatService: %v", err)
	}
	return chats
}

// askedChat is an ai-block whose question is one prose element holding question.
func askedChat(question string) domain.SieveBlock {
	b := domain.NewSieveBlock(block.KindAIBlock, "", map[string]interface{}{"status": "pending"})
	b.SetElements(block.QuestionAttr, domain.Elements{domain.NewSieveBlock(block.KindProse, "", map[string]interface{}{"content": question})})
	return b
}

func TestChatService_CreateSaveLoadDelete(t *testing.T) {
	chats, st := newTestChats(t)

	c, err := chats.Create("")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	uuid := c.UUID()
	if len(c.Exchanges()) != 0 || c.Title() != "" {
		t.Fatalf("created = %+v", c.Exchanges())
	}
	first, second := askedChat("What is a chat?"), askedChat("And an exchange?")
	c.SetExchanges([]domain.SieveBlock{first, second})
	saved, err := chats.Save(c)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if _, err := chats.SaveAsset(saved, "page.html", []byte("<p>fetched</p>")); err != nil {
		t.Fatalf("SaveAsset: %v", err)
	}

	dir, _ := st.DocDirByUUID(uuid)
	for _, name := range []string{uuid + ".chat", "page.html"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("expected %s on disk: %v", name, err)
		}
	}
	if saved.Version() != 1 || len(saved.Storable().Versions()) != 0 {
		t.Errorf("saved at version %d with %d versions, want 1 with none", saved.Version(), len(saved.Storable().Versions()))
	}
	c.SetExchanges([]domain.SieveBlock{first})
	if _, err := chats.Save(c); !errors.Is(err, store.ErrStaleStorable) {
		t.Errorf("Save of the stale chat: %v, want ErrStaleStorable", err)
	}
	if rel, _ := filepath.Rel(st.Root(), dir); !strings.HasPrefix(rel, domain.Chats.Key+string(filepath.Separator)) {
		t.Errorf("chat lives at %s, want under %s", rel, domain.Chats.Key)
	}

	reopened := chatsOver(t, reopenedStore(t, st))
	loaded, err := reopened.Load(uuid)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	got := loaded.Exchanges()
	if len(got) != 2 || got[0].ID != first.ID || got[1].ID != second.ID {
		t.Fatalf("exchanges = %+v, want the two in order", got)
	}
	if loaded.Name() != "What is a chat?" {
		t.Errorf("Name = %q, want the first question", loaded.Name())
	}
	if assets := loaded.Assets(); len(assets) != 1 || assets[0].Key() != "page.html" {
		t.Fatalf("assets = %v, want only page.html", assets)
	}
	if asset, err := reopened.LoadAsset(loaded, "page.html"); err != nil || string(asset.Body()) != "<p>fetched</p>" {
		t.Fatalf("LoadAsset = %v, %v", asset, err)
	}
	if err := reopened.DeleteAsset(loaded, "page.html"); err != nil {
		t.Fatalf("DeleteAsset: %v", err)
	}
	loaded.SetExchanges([]domain.SieveBlock{first})
	loaded, err = reopened.Save(loaded)
	if err != nil {
		t.Fatalf("Save through a fresh store: %v", err)
	}
	if loaded.Version() != 2 {
		t.Errorf("version after a save through a fresh store = %d, want 2", loaded.Version())
	}
	if _, err := os.Stat(filepath.Join(dir, ".history")); !os.IsNotExist(err) {
		t.Errorf("a chat has a .history directory: %v", err)
	}

	if err := reopened.Delete(loaded.UUID()); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := reopened.Load(uuid); !errors.Is(err, domain.ErrNotChat) {
		t.Errorf("Load after Delete: %v, want ErrNotChat", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("directory survives Delete: %v", err)
	}
}

// chatTold records what a chat service tells who holds its chats and who names them, one line
// each, in order: "close {uuid} stored" or "close {uuid} gone" by whether the chat was still
// stored when its hold was closed, and "handed back {uuid}".
type chatTold struct {
	chats *services.ChatService
	lines []string
}

func (c *chatTold) Close(uuid string) {
	state := "stored"
	if _, err := c.chats.Load(uuid); err != nil {
		state = "gone"
	}
	c.lines = append(c.lines, "close "+uuid+" "+state)
}

func (c *chatTold) NamingHandedBack(uuid string) {
	c.lines = append(c.lines, "handed back "+uuid)
}

// A chat's hold is closed while the chat is still stored, before it is deleted; a blank name
// hands its naming back and a name given by hand does not. What names no chat is ErrNotChat, and
// nobody is told anything of it.
func TestChatService_TellsWhoHoldsAndNamesAChat(t *testing.T) {
	chats, _ := newTestChats(t)
	told, events := &chatTold{chats: chats}, &heardEvents{}
	chats.SetHolder(told)
	chats.SetNamingListener(told)
	chats.SetEvents(events)
	c, err := chats.Create("")
	if err != nil {
		t.Fatal(err)
	}
	uuid := c.UUID()
	events.take()
	rename := func(uuid, name string) func() error {
		return func() error { _, err := chats.Rename(uuid, name); return err }
	}
	remove := func(uuid string) func() error { return func() error { return chats.Delete(uuid) } }
	for _, step := range []struct {
		name         string
		do           func() error
		want         error
		told, events []string
	}{
		{"named by hand", rename(uuid, "Mine"), nil, nil, []string{"meta"}},
		{"named blank", rename(uuid, "  "), nil, []string{"handed back " + uuid}, []string{"meta"}},
		{"no chat named blank", rename(missingUUID, ""), domain.ErrNotChat, nil, nil},
		{"no chat deleted", remove(missingUUID), domain.ErrNotChat, nil, nil},
		{"deleted", remove(uuid), nil, []string{"close " + uuid + " stored"}, []string{"deleted chat"}},
	} {
		told.lines = nil
		if err := step.do(); !errors.Is(err, step.want) || (step.want == nil && err != nil) {
			t.Errorf("%s: %v, want %v", step.name, err, step.want)
		}
		if heard := events.take(); !slices.Equal(told.lines, step.told) || !slices.Equal(heard, step.events) {
			t.Errorf("%s: told %v and heard %v, want %v and %v", step.name, told.lines, heard, step.told, step.events)
		}
	}
	if _, err := chats.Load(uuid); !errors.Is(err, domain.ErrNotChat) {
		t.Errorf("Load after Delete: %v, want ErrNotChat", err)
	}
}

func TestChatService_SaveRefusesAnExchangeThatIsNotAnAIBlock(t *testing.T) {
	chats, _ := newTestChats(t)
	c, err := chats.Create("")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	c.SetExchanges([]domain.SieveBlock{domain.NewSieveBlock(block.KindProse, "", map[string]interface{}{"content": "prose"})})
	if _, err := chats.Save(c); err == nil {
		t.Fatal("Save accepted a prose exchange")
	}
	loaded, err := chats.Load(c.UUID())
	if err != nil || len(loaded.Exchanges()) != 0 || loaded.Version() != c.Version() {
		t.Errorf("a refused save wrote: %v, %v", loaded, err)
	}
}

func TestChatService_LoadNamesOnlyChats(t *testing.T) {
	chats, st := newTestChats(t)
	notebook, err := notebooksOver(t, st).Create(notebookFacts("Ideas", "", nil))
	if err != nil {
		t.Fatalf("Create notebook: %v", err)
	}
	for name, uuid := range map[string]string{"nothing": missingUUID, "a notebook": notebook.UUID()} {
		if _, err := chats.Load(uuid); !errors.Is(err, domain.ErrNotChat) {
			t.Errorf("%s: err = %v, want ErrNotChat", name, err)
		}
	}

	broken, err := chats.Create("")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	dir, _ := st.DocDirByUUID(broken.UUID())
	if err := os.WriteFile(filepath.Join(dir, broken.UUID()+".chat"), []byte("kind: block\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	reopened := chatsOver(t, reopenedStore(t, st))
	if _, err := reopened.Load(broken.UUID()); err == nil || errors.Is(err, domain.ErrNotChat) {
		t.Errorf("a broken body: err = %v, want a parse error and not ErrNotChat", err)
	}
}

func TestChatService_Name(t *testing.T) {
	chats, _ := newTestChats(t)
	for _, tc := range []struct {
		name, title string
		questions   []string
		want        string
	}{
		{"a title wins", "Planning", []string{"What next?"}, "Planning"},
		{"the first question", "", []string{"What next?", "And after?"}, "What next?"},
		{"its opening words", "", []string{"one two three four five six seven eight nine ten"}, "one two three four five six seven eight…"},
		{"no exchange", "", nil, "Untitled chat"},
		{"a question with no words", "", []string{"  "}, "Untitled chat"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := chats.Create(tc.title)
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			var asked []domain.SieveBlock
			for _, q := range tc.questions {
				asked = append(asked, askedChat(q))
			}
			c.SetExchanges(asked)
			if got := c.Name(); got != tc.want {
				t.Errorf("Name = %q, want %q", got, tc.want)
			}
		})
	}
}

// A description and a name given by hand are written to the chat's .meta alone: neither moves the
// chat's version nor writes a snapshot, and a later save of its exchanges keeps them. A
// description names the chat unless a person did, and keeps its summary, keywords, categories and
// how many answered exchanges it was of; a name given by hand survives a description, and a blank
// one hands naming back, the chat counting as never described.
func TestChatService_DescribeAndRenameWriteTheMetaAlone(t *testing.T) {
	chats, st := newTestChats(t)
	c, err := chats.Create("")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	c.SetExchanges([]domain.SieveBlock{askedChat("What errors can a parser raise?"), askedChat("Which is worst?")})
	saved, err := chats.Save(c)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	uuid, version := saved.UUID(), saved.Version()
	dir, _ := st.DocDirByUUID(uuid)
	snapshots := func() int {
		entries, _ := os.ReadDir(filepath.Join(dir, ".history"))
		return len(entries)
	}
	history := snapshots()
	described := func(want string, wantSummary string, wantAnswered int, wantHand bool) {
		t.Helper()
		got, err := chats.Load(uuid)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		d, answered := got.Description()
		if got.Name() != want || d.Summary != wantSummary || answered != wantAnswered || got.NamedByHand() != wantHand {
			t.Errorf("named %q (by hand %v), summary %q, of %d answered; want %q (%v), %q, %d", got.Name(), got.NamedByHand(), d.Summary, answered, want, wantHand, wantSummary, wantAnswered)
		}
		if got.Version() != version || snapshots() != history {
			t.Errorf("version %d with %d snapshots, want %d with %d", got.Version(), snapshots(), version, history)
		}
	}

	parser := domain.NoteMetadata{Title: " Parser error taxonomy ", Keywords: []string{"parser", "errors, kinds"}, Categories: []string{"Work"}, Summary: "Kinds of parse error.", CLI: "agy"}
	if cli, at := saved.DescribedBy(); cli != "" || at != "" {
		t.Errorf("an undescribed chat is described by %q at %q", cli, at)
	}
	if _, err := chats.Describe(uuid, parser, 2); err != nil {
		t.Fatalf("Describe: %v", err)
	}
	described("Parser error taxonomy", "Kinds of parse error.", 2, false)
	got, _ := chats.Load(uuid)
	cli, at := got.DescribedBy()
	if _, err := time.Parse(domain.MetaAiTimeLayout, at); cli != "agy" || err != nil {
		t.Errorf("described by %q at %q (%v), want agy and a time", cli, at, err)
	}
	if got, _ := chats.Load(uuid); fmt.Sprint(got.Storable().Meta()["tags"]) != "[parser, errors; kinds]" {
		t.Errorf("tags = %q", got.Storable().Meta()["tags"])
	}
	resaved, err := chats.Save(saved)
	if err != nil {
		t.Fatalf("Save after Describe: %v", err)
	}
	version, history = resaved.Version(), snapshots()
	described("Parser error taxonomy", "Kinds of parse error.", 2, false)

	if _, err := chats.Rename(uuid, "  Mine  "); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	described("Mine", "Kinds of parse error.", 2, true)
	if _, err := chats.Describe(uuid, domain.NoteMetadata{Title: "Another title", Summary: "Revised."}, 3); err != nil {
		t.Fatalf("Describe: %v", err)
	}
	described("Mine", "Revised.", 3, true)

	if _, err := chats.Rename(uuid, " "); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	described("What errors can a parser raise?", "Revised.", 0, false)
	if _, err := chats.Describe(uuid, domain.NoteMetadata{Title: "Named again"}, 2); err != nil {
		t.Fatalf("Describe: %v", err)
	}
	described("Named again", "", 2, false)
	got, _ = chats.Load(uuid)
	if cli, _ := got.DescribedBy(); cli != "agy" {
		t.Errorf("a description naming no CLI left the chat described by %q, want agy kept", cli)
	}

	for name, write := range map[string]func() error{
		"Describe": func() error { _, err := chats.Describe(missingUUID, parser, 1); return err },
		"Rename":   func() error { _, err := chats.Rename(missingUUID, "x"); return err },
	} {
		if err := write(); !errors.Is(err, domain.ErrNotChat) {
			t.Errorf("%s of no chat: %v, want ErrNotChat", name, err)
		}
	}
}

func TestChatService_Search(t *testing.T) {
	for _, p := range []block.BlockProcessor{processors.NewAIBlockProcessor(block.BlockServices{}), &processors.ProseProcessor{}} {
		block.RegisterProcessor(p)
		t.Cleanup(func() { block.UnregisterProcessor(p.Kind()) })
	}
	chats, _ := newTestChats(t)
	var exchanges []string
	var uuids []string
	for _, q := range []string{"Alpha question", "Beta question"} {
		c, err := chats.Create("")
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		exchange := askedChat(q)
		c.SetExchanges([]domain.SieveBlock{exchange})
		if c, err = chats.Save(c); err != nil {
			t.Fatalf("Save: %v", err)
		}
		uuids = append(uuids, c.UUID())
		exchanges = append(exchanges, exchange.ID)
	}
	if _, err := chats.Describe(uuids[0], domain.NoteMetadata{Title: "Alpha question", Keywords: []string{"tokenizer"},
		Categories: []string{"Work"}, Summary: "How a lexer splits its input."}, 1); err != nil {
		t.Fatalf("Describe: %v", err)
	}

	for _, tc := range []struct {
		name     string
		criteria domain.SearchCriteria
		want     []string
	}{
		{"everything", domain.SearchCriteria{}, []string{uuids[0], uuids[1]}},
		{"by name", domain.SearchCriteria{Terms: "alpha", Fields: domain.SearchFields{domain.SearchName}}, []string{uuids[0]}},
		{"not by content unless asked", domain.SearchCriteria{Terms: "status", Fields: domain.SearchFields{domain.SearchName}}, nil},
		{"by content", domain.SearchCriteria{Terms: "beta", Fields: domain.SearchFields{domain.SearchContent}}, []string{uuids[1]}},
		{"not by a key of its file", domain.SearchCriteria{Terms: "status", Fields: domain.SearchFields{domain.SearchContent}}, nil},
		{"by a keyword", domain.SearchCriteria{Terms: "tokenizer", Fields: domain.SearchFields{domain.SearchTags}}, []string{uuids[0]}},
		{"by a category", domain.SearchCriteria{Terms: "work", Fields: domain.SearchFields{domain.SearchTags}}, []string{uuids[0]}},
		{"by a word of its summary", domain.SearchCriteria{Terms: "lexer", Fields: domain.SearchFields{domain.SearchSummary}}, []string{uuids[0]}},
		{"not by its summary unless asked", domain.SearchCriteria{Terms: "lexer", Fields: domain.SearchFields{domain.SearchName}}, nil},
		{"the chat kind", domain.SearchCriteria{Kinds: []string{string(domain.ChatKind)}, DurableOnly: true}, []string{uuids[0], uuids[1]}},
		{"another kind", domain.SearchCriteria{Kinds: []string{string(domain.KindNote)}}, nil},
		{"a folder", domain.SearchCriteria{Folder: "work"}, nil},
		{"a source ignores the limit", domain.SearchCriteria{Limit: 1}, []string{uuids[0], uuids[1]}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hits, err := chats.Search(tc.criteria)
			if err != nil {
				t.Fatalf("Search: %v", err)
			}
			var got []string
			for _, h := range hits {
				got = append(got, h.Container())
				if h.Kind != string(domain.ChatKind) || h.Title == "" || h.Modified == "" {
					t.Errorf("hit = %+v", h)
				}
			}
			want := slices.Clone(tc.want)
			slices.Sort(got)
			slices.Sort(want)
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Errorf("hits = %v, want %v", got, want)
			}
		})
	}

	hits, err := chats.Search(domain.SearchCriteria{Terms: "beta", Fields: domain.SearchFields{domain.SearchContent}})
	if err != nil || len(hits) != 1 {
		t.Fatalf("Search = %+v, %v", hits, err)
	}
	if want := domain.NewLeafAddress(uuids[1], exchanges[1]).String(); hits[0].At != want || hits[0].Detail != "Beta question" {
		t.Errorf("content hit At %q Detail %q, want At %q and the exchange's text", hits[0].At, hits[0].Detail, want)
	}
}

// decodeCounter is the real chat codec, counting the chat bodies it is asked to
// read.
type decodeCounter struct {
	services.ChatFormat
	decoded int
}

func (d *decodeCounter) Decode(body []byte) ([]domain.SieveBlock, error) {
	d.decoded++
	return d.ChatFormat.Decode(body)
}

// A chat with a title is matched from its .meta: its body is opened only when
// the search asks for content and has terms. A chat with no title opens its
// body for the opening words it is named by.
func TestChatService_SearchOpensABodyOnlyForContent(t *testing.T) {
	for _, p := range []block.BlockProcessor{processors.NewAIBlockProcessor(block.BlockServices{}), &processors.ProseProcessor{}} {
		block.RegisterProcessor(p)
		t.Cleanup(func() { block.UnregisterProcessor(p.Kind()) })
	}
	format := &decodeCounter{ChatFormat: block.NewChatCodec(block.GlobalRegistry())}
	chats, err := services.NewChatService(newTestStore(t), format)
	if err != nil {
		t.Fatalf("NewChatService: %v", err)
	}
	titled, err := chats.Create("Plum harvest")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	titled.SetExchanges([]domain.SieveBlock{askedChat("When do plums ripen?")})
	if _, err := chats.Save(titled); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if _, err := chats.Describe(titled.UUID(), domain.NoteMetadata{Title: "Plum harvest", Keywords: []string{"orchard"}, Summary: "Ripening times."}, 1); err != nil {
		t.Fatalf("Describe: %v", err)
	}
	untitled, err := chats.Create("")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	untitled.SetExchanges([]domain.SieveBlock{askedChat("Pruning plum trees")})
	if _, err := chats.Save(untitled); err != nil {
		t.Fatalf("Save: %v", err)
	}

	metaOnly := domain.SearchFields{domain.SearchName, domain.SearchSummary, domain.SearchTags}
	for _, tc := range []struct {
		name     string
		criteria domain.SearchCriteria
		hits     int
		decoded  int
	}{
		{"name, summary and tags open only the untitled chat", domain.SearchCriteria{Terms: "plum", Fields: metaOnly}, 2, 1},
		{"content without terms opens only the untitled chat", domain.SearchCriteria{Fields: domain.SearchFields{domain.SearchContent}}, 2, 1},
		{"content with terms opens every chat", domain.SearchCriteria{Terms: "ripen", Fields: domain.SearchFields{domain.SearchContent}}, 1, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			format.decoded = 0
			hits, err := chats.Search(tc.criteria)
			if err != nil {
				t.Fatalf("Search: %v", err)
			}
			if len(hits) != tc.hits || format.decoded != tc.decoded {
				t.Errorf("Search gave %d hits and read %d bodies, want %d hits and %d bodies", len(hits), format.decoded, tc.hits, tc.decoded)
			}
		})
	}
}

// Recent lists every chat most recently modified first, whatever order their
// uuids were minted in: a tie on the modified time falls to the greater uuid,
// and a chat with no modified time is last.
func TestChatService_RecentIsNewestModifiedFirst(t *testing.T) {
	const early, mid, late = "2026-01-01T09:00:00", "2026-01-01T10:00:00", "2026-01-01T11:00:00"
	for _, tc := range []struct {
		name     string
		modified []string // the modified time given to each chat, in the order their uuids were minted
		want     []int
	}{
		{"modified disagrees with minted", []string{late, mid, early}, []int{0, 1, 2}},
		{"a tie falls to the greater uuid", []string{mid, late, mid}, []int{1, 2, 0}},
		{"no modified time is last", []string{early, "", late}, []int{2, 0, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chats, st := newTestChats(t)
			var uuids []string
			for i, modified := range tc.modified {
				c, err := chats.Create(fmt.Sprintf("Chat %d", i))
				if err != nil {
					t.Fatalf("Create: %v", err)
				}
				uuids = append(uuids, c.UUID())
				ms := c.Storable()
				meta := maps.Clone(ms.Meta())
				meta["modified"] = modified
				ms.SetMeta(meta)
				if _, err := st.SaveMeta(ms); err != nil {
					t.Fatalf("SaveMeta: %v", err)
				}
			}
			if !slices.IsSorted(uuids) {
				t.Fatalf("uuids minted out of order: %v", uuids)
			}
			recent, err := chats.Recent()
			if err != nil {
				t.Fatalf("Recent: %v", err)
			}
			var got, want []string
			for _, c := range recent {
				got = append(got, c.UUID())
			}
			for _, i := range tc.want {
				want = append(want, uuids[i])
			}
			if !slices.Equal(got, want) {
				t.Errorf("Recent = %v, want %v", got, want)
			}
		})
	}
}
