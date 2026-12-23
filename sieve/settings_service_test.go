package sieve

import (
	"errors"
	"slices"
	"testing"

	"sieve/sieve/ai"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/services"
	"sieve/store/filestore"
)

// fakeSettings is the state, the spelling and the updater a settings service reads and saves
// through, over memory; its update is refused with refuse when that is set.
type fakeSettings struct {
	services.StateService
	stored  domain.Settings
	learned []string
	panel   string
	refuse  error
}

func (f *fakeSettings) LoadSettings() domain.Settings { return f.stored }
func (f *fakeSettings) LoadSession() domain.Session {
	return domain.Session{LastSettingsPanel: f.panel}
}
func (f *fakeSettings) ShowSettingsPanel(tab string) error {
	f.panel = tab
	return nil
}
func (f *fakeSettings) Learned() []string { return slices.Clone(f.learned) }
func (f *fakeSettings) Unlearn(words ...string) {
	f.learned = slices.DeleteFunc(f.learned, func(w string) bool { return slices.Contains(words, w) })
}
func (f *fakeSettings) UpdateSettings(edit func(*domain.Settings)) (domain.Settings, error) {
	if f.refuse != nil {
		return f.stored, f.refuse
	}
	edit(&f.stored)
	return f.stored, nil
}

// service is a settings service over f, listing the AI tasks of a prompt service over t's store.
func (f *fakeSettings) service(t *testing.T) SettingsService {
	t.Helper()
	fs, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatal(err)
	}
	prompts, err := ai.NewPromptService(fs)
	if err != nil {
		t.Fatal(err)
	}
	return newSettingsService(f, prompts, f, f)
}

// The read is the form, the learned words and the panel last shown.
func TestSettingsService_ReadsWhatTheDialogDraws(t *testing.T) {
	f := &fakeSettings{stored: domain.Settings{Theme: "nord"}, learned: []string{"zzquux"}, panel: "spelling"}
	got := f.service(t).Settings()
	if got.Form.Theme != "nord" || got.Panel != "spelling" || !slices.Equal(got.LearnedWords, []string{"zzquux"}) {
		t.Errorf("read %+v", got)
	}
	if got.Form.PromptTimeouts[0].DisplayName != "Smart Filing" {
		t.Errorf("prompts %+v", got.Form.PromptTimeouts)
	}
	if words := (&fakeSettings{}).service(t).Settings().LearnedWords; words == nil {
		t.Error("no learned words read as nil, want empty")
	}
}

// A save stores the form, unlearns the learned words it does not keep without learning any, and
// remembers its panel; a blank panel leaves the one remembered.
func TestSettingsService_SaveUnlearnsTheWordsItDoesNotKeep(t *testing.T) {
	cases := []struct {
		name  string
		kept  []string
		panel string
		want  []string
		shown string
	}{
		{"an omitted word is unlearned", []string{"zzquux"}, "spelling", []string{"zzquux"}, "spelling"},
		{"keeping none unlearns all", nil, "ai", []string{}, "ai"},
		{"an unknown kept word is not learned", []string{"zzblorp", "zzquux", "zznew"}, "", []string{"zzblorp", "zzquux"}, "ink"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeSettings{learned: []string{"zzblorp", "zzquux"}, panel: "ink"}
			form := f.service(t).Settings().Form
			form.Theme = "nord"
			if err := f.service(t).SaveSettings(domain.SettingsSave{Form: form, LearnedWords: tc.kept, Panel: tc.panel}); err != nil {
				t.Fatalf("SaveSettings: %v", err)
			}
			if f.stored.Theme != "nord" {
				t.Errorf("theme %q", f.stored.Theme)
			}
			if !slices.Equal(f.learned, tc.want) {
				t.Errorf("learned %v, want %v", f.learned, tc.want)
			}
			if f.panel != tc.shown {
				t.Errorf("panel %q, want %q", f.panel, tc.shown)
			}
		})
	}
}

// A refused save says why and changes nothing else: no word is unlearned and the panel is not
// remembered.
func TestSettingsService_RefusedSaveChangesNothing(t *testing.T) {
	refusal := errors.New("settings.json is read-only")
	f := &fakeSettings{learned: []string{"zzquux"}, panel: "ink", refuse: refusal}
	err := f.service(t).SaveSettings(domain.SettingsSave{LearnedWords: nil, Panel: "ai"})
	if !errors.Is(err, refusal) {
		t.Fatalf("SaveSettings = %v, want the refusal", err)
	}
	if !slices.Equal(f.learned, []string{"zzquux"}) || f.panel != "ink" {
		t.Errorf("a refused save changed learned %v panel %q", f.learned, f.panel)
	}
}

// settingsReader is a kind whose result is made for a reading of the settings in force
// (block.OutOfDate): a block is out of date when its madeFor attr is not the reading, and its job
// makes it for the reading.
type settingsReader struct {
	block.FencedSerializer
	block.FencedDeserializer
	state services.StateService
}

// reading is what a settingsReader block's result is made for under settings.
func (settingsReader) reading(settings domain.Settings) string {
	return settings.Theme + " at " + settings.LookAndFeel.EditorScale
}

func (k settingsReader) OutOfDate(b domain.SieveBlock) bool {
	return b.StringAttr("madeFor") != k.reading(k.state.LoadSettings())
}

func (k settingsReader) DescribeJob(block.JobContext) *block.ProcessorJob {
	made := k.reading(k.state.LoadSettings())
	return &block.ProcessorJob{Label: "Reading the settings…", Apply: func(_ any, b *domain.SieveBlock) {
		b.Attrs["madeFor"], b.Attrs["status"] = made, string(domain.BlockStatusComplete)
	}}
}

func (k settingsReader) Kind() string { return k.FencedDeserializer.Kind }
func (settingsReader) InitAttrs(id string, o map[string]interface{}) map[string]interface{} {
	o["id"] = id
	return o
}
func (settingsReader) IsSupportedContent([]block.ContentEntry) block.SupportedActions {
	return block.SupportedActions{}
}
func (settingsReader) Transform([]block.ContentEntry, string, string, block.Action) map[string]any {
	return nil
}
func (settingsReader) OnChange(*domain.SieveBlock) {}
func (settingsReader) Mode() block.BlockMode       { return block.BlockModeBlock }
func (settingsReader) BuildContext(domain.SieveBlock, block.ContainerView, map[string]bool) block.AIContext {
	return block.AIContext{}
}
func (settingsReader) MarkdownRepresentation(domain.SieveBlock, string) string { return "" }

// A save brings the jobs of every open container up to date, so a block whose result the save put
// out of date is run again under the settings saved.
func TestSettingsService_SaveBringsOpenJobsUpToDate(t *testing.T) {
	sp := newProvider(t, newLibrary(t, nil), &Wiring{Jobs: services.NewJobTracker(nil)})
	reader := settingsReader{FencedDeserializer: block.FencedDeserializer{Kind: "settings-reader"}, state: sp.State}
	sp.Registry.Register(reader)
	if err := sp.Start(); err != nil {
		t.Fatal(err)
	}
	made, err := sp.Documents.New(domain.KindBuffer)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sp.Documents.Save(made.(domain.Document))
	if err != nil {
		t.Fatalf("storing a document: %v", err)
	}
	if err := sp.Editor.Open(doc.UUID()); err != nil {
		t.Fatalf("Open: %v", err)
	}
	before := reader.reading(sp.State.LoadSettings())
	created, err := sp.Editor.ApplyOp(doc.UUID(), block.BlockOp{Type: block.OpCreateBlock, Kind: reader.Kind(),
		Attrs: map[string]interface{}{"status": string(domain.BlockStatusComplete), "madeFor": before}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	id := created.Changes[0].Block.ID

	form := sp.Settings.Settings().Form
	form.Theme = "another-theme"
	if err := sp.Settings.SaveSettings(domain.SettingsSave{Form: form}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	sp.Editor.WaitForJobs()

	after := reader.reading(sp.State.LoadSettings())
	if after == before {
		t.Fatalf("the save left the reading %q as it was", after)
	}
	blocks, err := sp.Editor.Blocks(doc.UUID())
	if err != nil {
		t.Fatalf("Blocks: %v", err)
	}
	if blk, _ := sp.Registry.Find(blocks, id); blk == nil || blk.StringAttr("madeFor") != after {
		t.Errorf("the block holds %v, want it made for %q", blk, after)
	}
}
