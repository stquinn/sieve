package ai

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"sieve/sieve/domain"
	"sieve/sieve/services"
	"sieve/store/filestore"
)

// timeoutFor reads only settings.PromptTimeouts and settings.CLITimeoutLong, so a
// zero-value AIService is sufficient to exercise the fallback logic.
func TestAIService_timeoutFor(t *testing.T) {
	s := &AIService{}

	settings := domain.Settings{
		CLITimeoutLong: 60,
		PromptTimeouts: map[string]int{
			"file": 120,
			"zero": 0, // explicit zero ⇒ treated as no override
		},
	}

	cases := []struct {
		name   string
		prompt string
		want   int
	}{
		{"override wins", "file", 120},
		{"absent falls back to global", "explain", 60},
		{"zero override falls back to global", "zero", 60},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := s.timeoutFor(settings, c.prompt); got != c.want {
				t.Errorf("timeoutFor(%q) = %d, want %d", c.prompt, got, c.want)
			}
		})
	}

	// Nil map must not panic and always falls back.
	if got := s.timeoutFor(domain.Settings{CLITimeoutLong: 42}, "file"); got != 42 {
		t.Errorf("timeoutFor with nil map = %d, want 42", got)
	}
}

// stubNodeResolver records the address it was asked about and answers with node,
// or with ErrNodeNotFound when node has no Path.
type stubNodeResolver struct {
	asked domain.Address
	node  domain.NodeDescriptor
}

func (s *stubNodeResolver) Resolve(addr domain.Address) (domain.NodeDescriptor, error) {
	s.asked = addr
	if s.node.Path == "" {
		return domain.NodeDescriptor{}, domain.ErrNodeNotFound
	}
	return s.node, nil
}

// DescribeImage finds the image through the resolver alone: the src is resolved
// against the block's own document, the resolver names the file, and the CLI runs
// in that file's directory. A src the resolver cannot find is an error.
func TestAIService_DescribeImage_resolvesTheSrcThroughTheResolver(t *testing.T) {
	const (
		here  = "0197b1f4-5a5a-7000-8000-00000000c001"
		other = "0197b1f4-5a5a-7000-8000-00000000c002"
	)
	cases := []struct {
		name      string
		src       string
		node      domain.NodeDescriptor
		wantAsked domain.Address
		wantErr   bool
	}{
		{"a sieve URI names this document's asset", "sieve://" + here + "/shot.png",
			domain.NodeDescriptor{Kind: "asset", Path: "notes/here/shot.png"}, domain.NewLeafAddress(here, "shot.png"), false},
		{"a sieve URI names another document's asset", "sieve://" + other + "/shot.png",
			domain.NodeDescriptor{Kind: "asset", Path: "notes/other/shot.png"}, domain.NewLeafAddress(other, "shot.png"), false},
		{"a resolver miss is an error", "sieve://" + here + "/gone.png",
			domain.NodeDescriptor{}, domain.NewLeafAddress(here, "gone.png"), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cap := &captureRunner{ret: `{"alt":"Alt","summary":"Summary"}`}
			svc := newSmartTestService(t, cap)
			resolver := &stubNodeResolver{node: tc.node}
			svc.nodes = resolver

			desc, err := svc.DescribeImage(here, tc.src, "blk-1")
			if !resolver.asked.Equal(tc.wantAsked) {
				t.Errorf("resolver asked about %v, want %v", resolver.asked, tc.wantAsked)
			}
			if tc.wantErr {
				if err == nil {
					t.Fatalf("DescribeImage succeeded (%+v), want an error", desc)
				}
				if cap.run.Task.Name != "" {
					t.Errorf("the CLI ran (%q) for an image that was not found", cap.run.Task.Name)
				}
				return
			}
			if err != nil {
				t.Fatalf("DescribeImage: %v", err)
			}
			if desc.Alt != "Alt" || desc.Summary != "Summary" {
				t.Errorf("desc = %+v", desc)
			}
			if want := filepath.Dir(filepath.Join(svc.storePath, tc.node.Path)); cap.run.Cwd != want {
				t.Errorf("cwd = %q, want the resolved file's directory %q", cap.run.Cwd, want)
			}
		})
	}
}

// fakeDocMCPEndpoint issues "tok-doc-{container}" for a scoped run, allowing
// search and, to a run that may write, add_to_answer; it records
// the last exchange it was asked for, whether that run may write, and the runs
// ended, EndJob ending the last run issued when its exchange names the job.
// written is how many answer elements EndRun reports for the last token issued.
type fakeDocMCPEndpoint struct {
	mu         sync.Mutex
	url        string
	lastDoc    string
	lastEx     domain.Exchange
	lastWrites bool
	written    int
	ended      []string
}

func (f *fakeDocMCPEndpoint) EndpointFor(ex domain.Exchange, writes bool) (string, string, []string, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastDoc, f.lastEx, f.lastWrites = ex.Container, ex, writes
	verbs := []string{"search"}
	if writes {
		verbs = append(verbs, "add_to_answer")
	}
	return f.url, "tok-doc-" + ex.Container, verbs, ""
}

func (f *fakeDocMCPEndpoint) EndRun(token string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ended = append(f.ended, token)
	if token != "tok-doc-"+f.lastDoc {
		return 0
	}
	return f.written
}

func (f *fakeDocMCPEndpoint) EndJob(job string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if job != "" && f.lastEx.Job == job {
		f.ended = append(f.ended, "tok-doc-"+f.lastDoc)
	}
}

// endedRuns is the tokens of the runs ended so far, in order.
func (f *fakeDocMCPEndpoint) endedRuns() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.ended)
}

// RunAsk, RunExplain, RunChat and RunBtw run in the root of the container they
// answer in, bind the run's MCP token to the exchange they answer, end the run
// once the CLI has exited however it ended, and report whether the
// model wrote the answer through it; the final message is returned either way,
// and the response log is told it was discarded when the answer was written.
func TestAIService_AnsweringRuns_BindTheExchangeAndReportAWrittenAnswer(t *testing.T) {
	ex := domain.Exchange{Container: "0197b1f4-5a5a-7000-8000-00000000e001", Block: "0197b1f4-5a5a-7000-8000-00000000e002"}
	held := domain.Exchange{Container: ex.Container, Block: "0197b1f4-5a5a-7000-8000-00000000e003", Holder: domain.HeldByCommand}
	for _, tc := range []struct {
		name    string
		run     func(*AIService) (Answer, error)
		written int
		fails   error
		noted   string
		ex      domain.Exchange
	}{
		{"ask, never written", func(s *AIService) (Answer, error) { return s.RunAsk("c", "", "q", ex) }, 0, nil, "", ex},
		{"ask, written", func(s *AIService) (Answer, error) { return s.RunAsk("c", "", "q", ex) }, 2, nil,
			"discarded: the answer was written with add_to_answer (2 blocks)", ex},
		{"explain, written", func(s *AIService) (Answer, error) { return s.RunExplain("c", "", "q", ex) }, 1, nil,
			"discarded: the answer was written with add_to_answer (1 block)", ex},
		{"chat, written", func(s *AIService) (Answer, error) { return s.RunChat(ChatData{Question: "q"}, ex) }, 2, nil,
			"discarded: the answer was written with add_to_answer (2 blocks)", ex},
		{"chat, never written", func(s *AIService) (Answer, error) { return s.RunChat(ChatData{Question: "q"}, ex) }, 0, nil, "", ex},
		{"ask, the CLI fails", func(s *AIService) (Answer, error) { return s.RunAsk("c", "", "q", ex) }, 1, errors.New("cli timeout after 60 seconds"), "", ex},
		{"a popup command, never written", func(s *AIService) (Answer, error) { return s.RunBtw("q", "", "", "", "", held) }, 0, nil, "", held},
		{"a popup command, written", func(s *AIService) (Answer, error) { return s.RunBtw("q", "", "", "", "", held) }, 3, nil,
			"discarded: the answer was written with add_to_answer (3 blocks)", held},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cap := &captureRunner{ret: "the final message", err: tc.fails}
			svc := newSmartTestService(t, cap)
			mcpEp := &fakeDocMCPEndpoint{url: "http://127.0.0.1:41234/mcp", written: tc.written}
			svc.SetMCPEndpoint(mcpEp)
			svc.nodes = rootResolver{"sieve://" + ex.Container: "chats/" + ex.Container}

			got, err := tc.run(svc)
			if want := filepath.Join(svc.storePath, "chats", ex.Container); cap.run.Cwd != want {
				t.Errorf("cwd = %q, want the container's root %q", cap.run.Cwd, want)
			}
			if fmt.Sprint(mcpEp.ended) != fmt.Sprint([]string{"tok-doc-" + ex.Container}) {
				t.Errorf("runs ended = %q, want the run's own token, once", mcpEp.ended)
			}
			if cap.noted != tc.noted {
				t.Errorf("the response log was told %q, want %q", cap.noted, tc.noted)
			}
			if tc.fails != nil {
				if err == nil {
					t.Fatalf("run succeeded, want %v", tc.fails)
				}
				return
			}
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			if want := (Answer{Text: "the final message", Written: tc.written > 0}); got != want {
				t.Errorf("answer = %+v, want %+v", got, want)
			}
			if mcpEp.lastEx != tc.ex {
				t.Errorf("token bound to %+v, want %+v", mcpEp.lastEx, tc.ex)
			}
			args := cap.run.args()
			if cfg := flagValue(args, "--mcp-config"); !strings.Contains(cfg, "Bearer tok-doc-"+ex.Container) {
				t.Errorf("--mcp-config missing the exchange's bearer token: %s", cfg)
			}
		})
	}
}

// Every CLI run is issued a token of its own, bound to what it works on, and
// ends it once the CLI has exited, whether or not the run answers anything. It
// sends its task's own brief, never a stored override. The run is allowed the
// Sieve verbs the endpoint names for its task's output, each by name: the
// answer verbs to a CONTENT task alone.
func TestAIService_EveryRunEndsItsToken(t *testing.T) {
	const doc = "0197b1f4-5a5a-7000-8000-00000000f001"
	page := domain.NewLeafAddress(doc, "page-1.png")
	ex := domain.Exchange{Container: doc, Block: "0197b1f4-5a5a-7000-8000-00000000f002"}
	for _, tc := range []struct {
		op    string
		run   func(*AIService) error
		bound domain.Exchange
	}{
		{"ask", func(s *AIService) error { _, err := s.RunAsk("c", "", "q", ex); return err }, ex},
		{"chat", func(s *AIService) error { _, err := s.RunChat(ChatData{Question: "q"}, ex); return err }, ex},
		{"btw", func(s *AIService) error { _, err := s.RunBtw("q", "", "", "", "", ex); return err }, ex},
		{"image", func(s *AIService) error { _, err := s.DescribeImage(doc, page.String(), "b"); return err }, domain.Exchange{Container: doc}},
		{"note-meta", func(s *AIService) error { _, err := s.DescribeNote(doc, []domain.Address{page}); return err }, domain.Exchange{Container: doc}},
		{"chat-meta", func(s *AIService) error { _, err := s.DescribeChat(doc, []string{"q\n\n**ANSWER:** a"}); return err }, domain.Exchange{Container: doc}},
		{"page-transcript", func(s *AIService) error { _, err := s.TranscribePage(doc, page); return err }, domain.Exchange{Container: doc}},
		{"refine", func(s *AIService) error { _, err := s.RefineLanguage("x := 1", "", ""); return err }, domain.Exchange{}},
		{"file", func(s *AIService) error {
			note, err := s.documents.New(domain.KindBuffer)
			if err != nil {
				return err
			}
			_, err = s.EvaluateBuffer(note.Meta(), []byte("body"))
			return err
		}, domain.Exchange{}},
		{"web-clip-fetch", func(s *AIService) error {
			_, _, err := s.RunWebClip(doc, "w", "https://example.com", "fetch", "")
			return err
		}, domain.Exchange{Container: doc}},
	} {
		t.Run(tc.op, func(t *testing.T) {
			cap := &captureRunner{ret: "{}"}
			svc := newSmartTestService(t, cap)
			svc.nodes = pathResolver{page.String(): "blocks/" + doc + "/page-1.png"}
			ds, err := services.NewDocumentService(svc.state.Store(), unparsedFormat{}, nil)
			if err != nil {
				t.Fatalf("NewDocumentService: %v", err)
			}
			svc.documents = ds
			mcpEp := &fakeDocMCPEndpoint{url: "http://127.0.0.1:41234/mcp"}
			svc.SetMCPEndpoint(mcpEp)
			if err := svc.prompts.SaveAddendum("prompt:"+tc.op, "an addendum"); err != nil {
				t.Fatal(err)
			}

			if err := tc.run(svc); err != nil {
				t.Fatalf("%s: %v", tc.op, err)
			}
			if task, _ := svc.prompts.Task(tc.op); cap.run.Prompt.Brief != task.Brief {
				t.Errorf("%s sent the brief %q, want its task's", tc.op, cap.run.Prompt.Brief.Text)
			}
			if got := cap.run.Prompt.Addendum.Text; got != "an addendum" {
				t.Errorf("%s sent the addendum %q, want the one stored", tc.op, got)
			}
			if cap.run.Task.Name != tc.op || mcpEp.lastEx != tc.bound {
				t.Errorf("ran %q bound to %+v, want %q bound to %+v", cap.run.Task.Name, mcpEp.lastEx, tc.op, tc.bound)
			}
			if got, want := strings.HasPrefix(cap.run.Prompt.Data.Text, "Container: "+domain.NewContainerAddress(tc.bound.Container).String()+"\n\n"), tc.bound.Container != ""; got != want || strings.Contains(cap.run.Prompt.Data.Text, "Container:") != want {
				t.Errorf("%s sent the data %q, want the Container line exactly when it has a container (%v)", tc.op, cap.run.Prompt.Data.Text, want)
			}
			if want := []string{"tok-doc-" + tc.bound.Container}; fmt.Sprint(mcpEp.ended) != fmt.Sprint(want) {
				t.Errorf("runs ended = %q, want the run's own token, once", mcpEp.ended)
			}
			if mcpEp.lastWrites != cap.run.Task.Writes() {
				t.Errorf("the endpoint was told the run writes: %v, want %v", mcpEp.lastWrites, cap.run.Task.Writes())
			}
			want := "mcp__sieve__search"
			if cap.run.Task.Writes() {
				want += ",mcp__sieve__add_to_answer"
			}
			if allow := flagValue(cap.run.args(), "--allowedTools"); !strings.HasSuffix(allow, ","+want) || strings.Contains(allow, "mcp__sieve__*") {
				t.Errorf("--allowedTools = %s, want it to end with %s and no wildcard", allow, want)
			}
		})
	}
}

// heldRunner is a CLIRunner whose CLI runs until release is closed, whatever is stopped, as a CLI
// slow to die does, and then answers. It records each run, and the jobs stopped and forgotten.
type heldRunner struct {
	release   chan struct{}
	mu        sync.Mutex
	runs      []Run
	stops     []string
	forgotten []string
}

func (r *heldRunner) Run(run Run, _ ResponseNote) (string, error) {
	r.mu.Lock()
	r.runs = append(r.runs, run)
	r.mu.Unlock()
	<-r.release
	return "an answer", nil
}

func (r *heldRunner) Stop(job string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stops = append(r.stops, job)
	return nil
}

func (r *heldRunner) Forget(job string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.forgotten = append(r.forgotten, job)
}

// seen is the jobs of the runs made, stopped and forgotten so far.
func (r *heldRunner) seen() (ran, stopped, forgotten []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, run := range r.runs {
		ran = append(ran, run.Job)
	}
	return ran, slices.Clone(r.stops), slices.Clone(r.forgotten)
}

// A call for an exchange naming a job runs the CLI for that job. StopRun of the job ends the call's
// MCP token at once, before the CLI has returned, and stops the job's CLI through the runner;
// ForgetRun forgets it through the runner.
func TestAIService_StopRunEndsItsTokenAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ex := domain.Exchange{Container: "0197b1f4-5a5a-7000-8000-00000000f101", Block: "0197b1f4-5a5a-7000-8000-00000000f102", Job: "job-1"}
		svc := newSmartTestService(t, &captureRunner{})
		runner := &heldRunner{release: make(chan struct{})}
		svc.SetRunner(runner)
		mcpEp := &fakeDocMCPEndpoint{url: "http://127.0.0.1:41234/mcp"}
		svc.SetMCPEndpoint(mcpEp)
		done := make(chan error, 1)
		go func() {
			_, err := svc.RunChat(ChatData{Question: "q"}, ex)
			done <- err
		}()
		synctest.Wait()
		if ended := mcpEp.endedRuns(); len(ended) != 0 {
			t.Fatalf("runs ended before the stop: %q", ended)
		}
		if err := svc.StopRun("job-1"); err != nil {
			t.Fatalf("StopRun = %v", err)
		}
		ran, stopped, _ := runner.seen()
		if ended, want := mcpEp.endedRuns(), []string{"tok-doc-" + ex.Container}; !slices.Equal(ended, want) {
			t.Errorf("runs ended while the CLI still ran = %q, want %q", ended, want)
		}
		if !slices.Equal(ran, []string{"job-1"}) || !slices.Equal(stopped, []string{"job-1"}) {
			t.Errorf("the runner ran %q and stopped %q, want job-1 each", ran, stopped)
		}
		close(runner.release)
		<-done
		svc.ForgetRun("job-1")
		if _, _, forgotten := runner.seen(); !slices.Equal(forgotten, []string{"job-1"}) {
			t.Errorf("the runner forgot %q, want job-1", forgotten)
		}
	})
}

// newFilingTestService is a Smart-tier AIService whose documents are a real
// DocumentService over the service's own store, so a filing run can be
// observed on disk.
func newFilingTestService(t *testing.T, cap *captureRunner) (*AIService, *services.DocumentService) {
	t.Helper()
	svc := newSmartTestService(t, cap)
	fs, err := filestore.NewFileStore(svc.storePath, "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	ds, err := services.NewDocumentService(fs, unparsedFormat{}, nil)
	if err != nil {
		t.Fatalf("NewDocumentService: %v", err)
	}
	svc.documents = ds
	svc.SetMCPEndpoint(&fakeDocMCPEndpoint{url: "http://127.0.0.1:41234/mcp"})
	return svc, ds
}

// Filing a stored document runs on that document, so its prompt names the
// container.
func TestAIService_EvaluateAndFileDoc_RunsOnItsDocument(t *testing.T) {
	cap := &captureRunner{ret: `{"keep": true, "title": "Worth a look"}`}
	svc, ds := newFilingTestService(t, cap)
	mcpEp := &fakeDocMCPEndpoint{url: "http://127.0.0.1:41234/mcp"}
	svc.SetMCPEndpoint(mcpEp)
	doc := newBuffer(t, ds)
	var err error
	doc.SetBody([]byte("# Worth a look"))
	if doc, err = ds.Save(doc); err != nil {
		t.Fatalf("Save doc: %v", err)
	}
	if _, err := svc.EvaluateAndFileDoc(doc.UUID(), false, false); err != nil {
		t.Fatalf("EvaluateAndFileDoc: %v", err)
	}
	if cap.run.Task.Name != "file" || mcpEp.lastEx != (domain.Exchange{Container: doc.UUID()}) {
		t.Errorf("ran %q bound to %+v, want file bound to the document", cap.run.Task.Name, mcpEp.lastEx)
	}
	if want := "Container: sieve://" + doc.UUID() + "\n\n"; !strings.HasPrefix(cap.run.Prompt.Data.Text, want) {
		t.Errorf("data = %q, want it to open with %q", cap.run.Prompt.Data.Text, want)
	}
}

// The AI's keep verdict decides what a filing run does with a buffer: on close a
// discard deletes it, on an explicit file it stays an unfiled buffer, and
// user_intent "keep" beats a discard. No verdict (the runner failed) leaves the
// buffer untouched.
func TestAIService_EvaluateAndFileDoc_HonoursKeepVerdict(t *testing.T) {
	type path struct{ fileAfter, allowDiscard bool }
	var (
		closing  = path{true, true}
		explicit = path{true, false}
		metadata = path{false, false}
	)
	const (
		deleted  = "deleted"
		filed    = "filed"
		buffer   = "buffer"
		keepJSON = `{"keep": true, "title": "Plans"}`
		dropJSON = `{"keep": false, "title": "Gibberish keyboard typing"}`
	)
	cases := []struct {
		name       string
		ret        string
		runErr     error
		userIntent domain.UserIntent
		path       path
		want       string
		wantErr    bool
		wantAiKeep string // "" when the run records no verdict
	}{
		{name: "close, AI keeps", ret: keepJSON, path: closing, want: filed, wantAiKeep: "true"},
		{name: "close, AI discards", ret: dropJSON, path: closing, want: deleted},
		{name: "close, AI discards, user keeps", ret: dropJSON, userIntent: "keep", path: closing, want: filed, wantAiKeep: "false"},
		{name: "close, runner fails", runErr: errors.New("timeout"), path: closing, want: buffer, wantErr: true},
		{name: "explicit file, AI keeps", ret: keepJSON, path: explicit, want: filed, wantAiKeep: "true"},
		{name: "explicit file, AI discards", ret: dropJSON, path: explicit, want: buffer, wantAiKeep: "false"},
		{name: "explicit file, AI discards, user keeps", ret: dropJSON, userIntent: "keep", path: explicit, want: filed, wantAiKeep: "false"},
		{name: "metadata, AI keeps", ret: keepJSON, path: metadata, want: buffer, wantAiKeep: "true"},
		{name: "metadata, AI discards", ret: dropJSON, path: metadata, want: buffer, wantAiKeep: "false"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, ds := newFilingTestService(t, &captureRunner{ret: tc.ret, err: tc.runErr})
			doc := newBuffer(t, ds)
			var err error
			doc.SetBody([]byte("asdf jkl; qwer uiop"))
			if doc, err = ds.Save(doc); err != nil {
				t.Fatalf("Save doc: %v", err)
			}
			if tc.userIntent != "" {
				if doc, err = ds.SetUserIntent(doc.UUID(), tc.userIntent); err != nil {
					t.Fatalf("SetUserIntent: %v", err)
				}
			}
			version := doc.Meta().Version()

			out, err := svc.EvaluateAndFileDoc(doc.UUID(), tc.path.fileAfter, tc.path.allowDiscard)
			if (err != nil) != tc.wantErr {
				t.Fatalf("EvaluateAndFileDoc err = %v, want error: %v", err, tc.wantErr)
			}

			got, loadErr := ds.LoadByUUID(doc.UUID())
			switch {
			case loadErr != nil:
				if tc.want != deleted {
					t.Fatalf("document is gone (%v), want %s", loadErr, tc.want)
				}
				if !out.Discarded {
					t.Errorf("outcome %+v, want Discarded", out)
				}
				return
			case tc.want == deleted:
				t.Fatalf("document survives as %s, want it deleted", got.Kind())
			case tc.want == filed && got.Kind() != domain.KindNote:
				t.Errorf("kind = %s, want filed as a note", got.Kind())
			case tc.want == buffer && got.Kind() != domain.KindBuffer:
				t.Errorf("kind = %s, want left a buffer", got.Kind())
			}
			if tc.path == explicit && tc.want == buffer {
				if !out.Rejected {
					t.Errorf("outcome %+v, want Rejected", out)
				}
				if v := got.Meta().Version(); v != version {
					t.Errorf("version = %d, want %d: recording a verdict is not an edit", v, version)
				}
			}
			gotKeep := ""
			if k := got.Meta().AiKeep(); k != nil {
				gotKeep = fmt.Sprint(*k)
			}
			if gotKeep != tc.wantAiKeep {
				t.Errorf("ai_keep = %q, want %q", gotKeep, tc.wantAiKeep)
			}
		})
	}
}

func TestAIService_RunWebClip_PromptAssemblyAndDocScopedProfile(t *testing.T) {
	cap := &captureRunner{ret: "# Suzuka Schedule\n\nGates open at 08:00."}
	svc := newSmartTestService(t, cap)
	fs, err := filestore.NewFileStore(svc.storePath, "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	ds, err := services.NewDocumentService(fs, unparsedFormat{}, nil)
	if err != nil {
		t.Fatalf("NewDocumentService: %v", err)
	}
	svc.documents = ds
	mcpEp := &fakeDocMCPEndpoint{url: "http://127.0.0.1:41234/mcp"}
	svc.SetMCPEndpoint(mcpEp)

	doc := newBuffer(t, ds)
	doc.SetBody([]byte("# My Trip Notes"))
	doc, err = ds.Save(doc)
	if err != nil {
		t.Fatalf("Save doc: %v", err)
	}
	uuid := doc.UUID()
	sourceURL := "https://example.com/suzuka"

	for _, mode := range []string{"fetch", "summarise"} {
		t.Run(mode, func(t *testing.T) {
			title, content, err := svc.RunWebClip(uuid, "wc-1", sourceURL, mode, "# My Trip Notes")
			if err != nil {
				t.Fatalf("RunWebClip(%s): %v", mode, err)
			}
			if title != "Suzuka Schedule" || !strings.Contains(content, "Gates open at 08:00.") {
				t.Errorf("got title=%q content=%q", title, content)
			}
			if mcpEp.lastDoc != uuid {
				t.Errorf("EndpointFor called with %q, want %q", mcpEp.lastDoc, uuid)
			}
			if mode == "fetch" {
				cap.assertRan(t, svc.prompts, "web-clip-fetch", uuid, WebClipFetchData{Source: sourceURL})
			} else {
				cap.assertRan(t, svc.prompts, "web-clip-summarise", uuid, WebClipSummariseData{Source: sourceURL, Document: "# My Trip Notes"})
			}
			args := cap.run.args()
			if cfg := flagValue(args, "--mcp-config"); !strings.Contains(cfg, "Bearer tok-doc-"+uuid) {
				t.Errorf("--mcp-config missing document-scoped bearer token: %s", cfg)
			}
			if allow := flagValue(args, "--allowedTools"); !strings.HasSuffix(allow, ",mcp__sieve__search") {
				t.Errorf("--allowedTools = %s, want the web clip's one Sieve verb last", allow)
			}
		})
	}
}

// pathResolver names each asset address's file by the path it is given for it.
type pathResolver map[string]string

func (r pathResolver) Resolve(addr domain.Address) (domain.NodeDescriptor, error) {
	if path, ok := r[addr.String()]; ok {
		return domain.NodeDescriptor{Kind: "asset", Path: path}, nil
	}
	return domain.NodeDescriptor{}, domain.ErrNodeNotFound
}

// DescribeNote runs in the directory of the note's page images, names them in page order, offers
// the library's top-level folders as the categories, uses the note's own containment profile, and
// reads the model's JSON bare or fenced. Images in two directories, none at all, or a dumb tier
// are errors, and the CLI does not run.
func TestAIService_DescribeNote_ShowsThePagesAndReadsTheAnswer(t *testing.T) {
	const note = "0197b1f4-5a5a-7000-8000-00000000d001"
	answer := `{"title": "Kitchen extension planning", "keywords": ["extension", "budget, rough"], "categories": ["Home"], "summary": "Plans."}`
	first, second := domain.NewLeafAddress(note, "page-b-2.png"), domain.NewLeafAddress(note, "page-a-1.png")
	resolver := pathResolver{
		first.String():  "blocks/" + note + "/page-b-2.png",
		second.String(): "blocks/" + note + "/page-a-1.png",
		domain.NewLeafAddress(note, "stray.png").String(): "elsewhere/stray.png",
	}
	for _, tc := range []struct {
		name    string
		reply   string
		pages   []domain.Address
		dumb    bool
		wantErr bool
	}{
		{"a bare answer", answer, []domain.Address{first, second}, false, false},
		{"a fenced answer", "```json\n" + answer + "\n```", []domain.Address{first, second}, false, false},
		{"pages in two directories", answer, []domain.Address{first, domain.NewLeafAddress(note, "stray.png")}, false, true},
		{"no pages", answer, nil, false, true},
		{"a dumb tier", answer, []domain.Address{first, second}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cap := &captureRunner{ret: tc.reply}
			svc := newSmartTestService(t, cap)
			svc.nodes = resolver
			ds, err := services.NewDocumentService(svc.state.Store(), unparsedFormat{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			svc.documents = ds
			for _, folder := range []string{"Home", "Work"} {
				if _, err := svc.state.Store().CreateOrLoadFolder(domain.LibraryCategory, folder); err != nil {
					t.Fatal(err)
				}
			}
			if tc.dumb {
				if _, err := svc.state.UpdateSettings(func(settings *domain.Settings) {
					settings.CLI, settings.CLIPath = "", ""
				}); err != nil {
					t.Fatal(err)
				}
			}
			mcpEp := &fakeDocMCPEndpoint{url: "http://127.0.0.1:41234/mcp"}
			svc.SetMCPEndpoint(mcpEp)

			got, err := svc.DescribeNote(note, tc.pages)
			if tc.wantErr {
				if err == nil || cap.run.Task.Name != "" {
					t.Fatalf("DescribeNote = %+v, %v; the CLI ran %q", got, err, cap.run.Task.Name)
				}
				return
			}
			if err != nil {
				t.Fatalf("DescribeNote: %v", err)
			}
			want := domain.NoteMetadata{Title: "Kitchen extension planning", Keywords: []string{"extension", "budget, rough"},
				Categories: []string{"Home"}, Summary: "Plans.", CLI: svc.state.LoadSettings().CLI}
			if want.CLI == "" || fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("DescribeNote = %+v", got)
			}
			if cap.run.Task.Name != "note-meta" || cap.run.Cwd != filepath.Join(svc.storePath, "blocks", note) || mcpEp.lastDoc != note {
				t.Errorf("op %q, cwd %q, profile for %q", cap.run.Task.Name, cap.run.Cwd, mcpEp.lastDoc)
			}
			cap.assertRan(t, svc.prompts, "note-meta", note, NoteMetaData{Pages: []string{"page-b-2.png", "page-a-1.png"}, Categories: []string{"Home", "Work"}})
		})
	}
}

// DescribeChat runs in the chat's own root, shows the chat's turns oldest first, offers the
// library's top-level folders as the categories, uses the chat's own containment profile, which may
// not write an answer, and reads the model's JSON bare or fenced. A chat with no turns, or a dumb
// tier, is an error, and the CLI does not run.
func TestAIService_DescribeChat_ShowsTheThreadAndReadsTheAnswer(t *testing.T) {
	const chat = "0197b1f4-5a5a-7000-8000-00000000c001"
	answer := `{"title": "Parser error taxonomy", "keywords": ["parser", "errors"], "categories": ["Work"], "summary": "Kinds of parse error."}`
	turns := []string{"What errors can a parser raise?\n\n**ANSWER:** Three kinds.", "Which is worst?\n\n**ANSWER:** The silent one."}
	for _, tc := range []struct {
		name    string
		reply   string
		turns   []string
		dumb    bool
		wantErr bool
	}{
		{"a bare answer", answer, turns, false, false},
		{"a fenced answer", "```json\n" + answer + "\n```", turns, false, false},
		{"no turns", answer, nil, false, true},
		{"a dumb tier", answer, turns, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cap := &captureRunner{ret: tc.reply}
			svc := newSmartTestService(t, cap)
			ds, err := services.NewDocumentService(svc.state.Store(), unparsedFormat{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			svc.documents = ds
			for _, folder := range []string{"Home", "Work"} {
				if _, err := svc.state.Store().CreateOrLoadFolder(domain.LibraryCategory, folder); err != nil {
					t.Fatal(err)
				}
			}
			if tc.dumb {
				if _, err := svc.state.UpdateSettings(func(settings *domain.Settings) {
					settings.CLI, settings.CLIPath = "", ""
				}); err != nil {
					t.Fatal(err)
				}
			}
			mcpEp := &fakeDocMCPEndpoint{url: "http://127.0.0.1:41234/mcp"}
			svc.SetMCPEndpoint(mcpEp)
			svc.nodes = rootResolver{"sieve://" + chat: "chats/" + chat}

			got, err := svc.DescribeChat(chat, tc.turns)
			if tc.wantErr {
				if err == nil || cap.run.Task.Name != "" {
					t.Fatalf("DescribeChat = %+v, %v; the CLI ran %q", got, err, cap.run.Task.Name)
				}
				return
			}
			if err != nil {
				t.Fatalf("DescribeChat: %v", err)
			}
			want := domain.NoteMetadata{Title: "Parser error taxonomy", Keywords: []string{"parser", "errors"}, Categories: []string{"Work"}, Summary: "Kinds of parse error.", CLI: "claude"}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("DescribeChat = %+v", got)
			}
			if cap.run.Task.Name != "chat-meta" || cap.run.Task.Writes() || cap.run.Cwd != filepath.Join(svc.storePath, "chats", chat) || mcpEp.lastDoc != chat || mcpEp.lastWrites {
				t.Errorf("op %q (writes %v), cwd %q, profile for %q (writes %v)", cap.run.Task.Name, cap.run.Task.Writes(), cap.run.Cwd, mcpEp.lastDoc, mcpEp.lastWrites)
			}
			cap.assertRan(t, svc.prompts, "chat-meta", chat, ChatMetaData{Turns: turns, Categories: []string{"Home", "Work"}})
		})
	}
}

// TranscribePage runs in the directory of the page's image, names it to the model, uses the note's own
// containment profile, and parses the model's parts bare or fenced, text and both diagram
// languages alike. A page image that is no asset, or a dumb tier, is an error, and the CLI does
// not run.
func TestAIService_TranscribePage_ShowsThePageAndParsesItsParts(t *testing.T) {
	const note = "0197b1f4-5a5a-7000-8000-00000000d002"
	answer := `{"parts": [{"type": "text", "markdown": "# Kitchen\n\n- tiles [?]"},` +
		`{"type": "diagram", "language": "mermaid", "source": "flowchart TD\n  A --> B"},` +
		`{"type": "diagram", "language": "plantuml", "source": "Alice -> Bob: hi"}], "tags": ["kitchen", "renovation"]}`
	image := domain.NewLeafAddress(note, "page-p1-k1.png")
	resolver := pathResolver{image.String(): "blocks/" + note + "/page-p1-k1.png"}
	want := domain.PageTranscript{Parts: []domain.TranscriptPart{
		{Type: domain.TranscriptPartText, Markdown: "# Kitchen\n\n- tiles [?]"},
		{Type: domain.TranscriptPartDiagram, Language: "mermaid", Source: "flowchart TD\n  A --> B"},
		{Type: domain.TranscriptPartDiagram, Language: "plantuml", Source: "Alice -> Bob: hi"},
	}, Tags: []string{"kitchen", "renovation"}}
	for _, tc := range []struct {
		name    string
		reply   string
		page    domain.Address
		dumb    bool
		wantErr bool
	}{
		{"a bare answer", answer, image, false, false},
		{"a fenced answer", "```json\n" + answer + "\n```", image, false, false},
		{"a page that is no asset", answer, domain.NewLeafAddress(note, "missing.png"), false, true},
		{"a dumb tier", answer, image, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cap := &captureRunner{ret: tc.reply}
			svc := newSmartTestService(t, cap)
			svc.nodes = resolver
			if tc.dumb {
				if _, err := svc.state.UpdateSettings(func(settings *domain.Settings) {
					settings.CLI, settings.CLIPath = "", ""
				}); err != nil {
					t.Fatal(err)
				}
			}
			mcpEp := &fakeDocMCPEndpoint{url: "http://127.0.0.1:41234/mcp"}
			svc.SetMCPEndpoint(mcpEp)

			got, err := svc.TranscribePage(note, tc.page)
			if tc.wantErr {
				if err == nil || cap.run.Task.Name != "" {
					t.Fatalf("TranscribePage = %+v, %v; the CLI ran %q", got, err, cap.run.Task.Name)
				}
				return
			}
			if err != nil {
				t.Fatalf("TranscribePage: %v", err)
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("TranscribePage = %+v", got)
			}
			if cap.run.Task.Name != "page-transcript" || cap.run.Cwd != filepath.Join(svc.storePath, "blocks", note) || mcpEp.lastDoc != note {
				t.Errorf("op %q, cwd %q, profile for %q", cap.run.Task.Name, cap.run.Cwd, mcpEp.lastDoc)
			}
			cap.assertRan(t, svc.prompts, "page-transcript", note, PageTranscriptData{File: "page-p1-k1.png"})
		})
	}
}

// unparsedFormat is the document format of a test that reads no document's
// blocks: it parses nothing, so a document read for its blocks holds none.
type unparsedFormat struct{}

func (unparsedFormat) Deserialize(string) ([]domain.SieveBlock, error) {
	return nil, errors.New("unparsedFormat: this test reads no document's blocks")
}

func (unparsedFormat) Texts([]domain.SieveBlock) []domain.BlockText { return nil }

// newBuffer is a new, empty buffer made through ds.
func newBuffer(t testing.TB, ds *services.DocumentService) domain.Document {
	t.Helper()
	made, err := ds.New(domain.KindBuffer)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return made.(domain.Document)
}
