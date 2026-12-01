package ai

import (
	"path/filepath"
	"strings"
	"testing"

	"sieve/sieve/domain"
	"sieve/sieve/services"
	"sieve/store/filestore"
)

// fakeMCPEndpoint issues url and token to every run, and scratch as the
// scratch directory of a run that writes.
type fakeMCPEndpoint struct{ url, token, scratch string }

func (f fakeMCPEndpoint) EndpointFor(_ domain.Exchange, writes bool) (string, string, []string, string) {
	if !writes {
		return f.url, f.token, nil, ""
	}
	return f.url, f.token, nil, f.scratch
}
func (f fakeMCPEndpoint) EndRun(string) int { return 0 }

// profileOf is the profile a run answering nothing renders.
func profileOf(svc *AIService) domain.ContainmentProfile {
	p, _, _ := svc.profileFor(domain.Exchange{}, false)
	return p
}

func hasName(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

// profileFor MUST render the user's SAVED containment profile (baseline + their
// additions), not a bare DefaultContainmentProfile(). This drives the seam that
// an earlier bug skipped — the renderer ignored settings.ai.containment, so
// user-added tools/dirs/MCP servers silently never reached the AI call. The test
// carries the addition all the way into the claude --mcp-config.
func TestProfile_RendersSavedUserAdditions(t *testing.T) {
	root := t.TempDir()
	fs, err := filestore.NewFileStore(root, "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	state, err := services.NewStateService(fs, "", nil)
	if err != nil {
		t.Fatalf("NewStateService: %v", err)
	}
	settings := domain.DefaultSettings()
	settings.CLI = "claude"
	settings.AI.Containment = domain.LoadContainmentProfile(domain.ContainmentProfile{
		// A user-added write grant: claude's write-family permission rule is Edit
		// (verified live — a Write(...) rule is inert), so the claude name is Edit.
		Tools:       []domain.ToolGrant{{Type: "file", Label: "Write", Names: map[string]string{"claude": "Edit"}}},
		Directories: []domain.DirGrant{{Path: "/scratch"}},
		McpServers:  []domain.McpGrant{{Name: "myserver", Command: "npx", Args: []string{"-y", "pkg"}}},
	})
	if err := state.SaveSettings(settings); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}

	svc := &AIService{state: state, storePath: root}
	p := profileOf(svc)

	if !hasName(p.ToolNames(), "Write") {
		t.Errorf("profile dropped user tool Write; tools=%v", p.ToolNames())
	}
	if !hasName(p.AddDirs(root), "/scratch") {
		t.Errorf("profile dropped user dir /scratch; dirs=%v", p.AddDirs(root))
	}
	foundServer := false
	for _, m := range p.McpServers {
		if m.Name == "myserver" {
			foundServer = true
		}
	}
	if !foundServer {
		t.Fatalf("profile dropped user MCP server my-server; servers=%+v", p.McpServers)
	}

	// End-to-end: the saved stdio server reaches the claude --mcp-config and allow list.
	run := runFor("claude", p)
	run.LibraryDir = root
	args := run.args()
	if cfg := flagValue(args, "--mcp-config"); !strings.Contains(cfg, "myserver") {
		t.Errorf("user stdio server not injected into --mcp-config: %s", cfg)
	}
	if allow := flagValue(args, "--allowedTools"); !strings.Contains(allow, "mcp__myserver__*") {
		t.Errorf("user server allow entry missing from --allowedTools: %s", allow)
	}
}

// Filling the builtin's runtime URL+token must not mutate the cached Settings'
// shared McpServers backing array — otherwise the per-run bearer token leaks
// across calls (and into any later serialisation).
func TestProfile_DoesNotLeakBearerIntoCachedSettings(t *testing.T) {
	root := t.TempDir()
	fs, err := filestore.NewFileStore(root, "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	state, err := services.NewStateService(fs, "", nil)
	if err != nil {
		t.Fatalf("NewStateService: %v", err)
	}
	settings := domain.DefaultSettings()
	settings.CLI = "claude"
	if err := state.SaveSettings(settings); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}

	svc := &AIService{state: state, storePath: root, mcp: fakeMCPEndpoint{url: "http://127.0.0.1:9/mcp", token: "SEKRIT-TOKEN"}}
	got := profileOf(svc)

	// The returned profile carries the token (so the call works)...
	gotToken := false
	for _, m := range got.McpServers {
		if m.Builtin && m.Token == "SEKRIT-TOKEN" {
			gotToken = true
		}
	}
	if !gotToken {
		t.Fatalf("builtin server missing runtime token in returned profile")
	}
	// ...but the cached Settings must stay clean.
	for _, m := range state.LoadSettings().AI.Containment.McpServers {
		if m.Builtin && (m.URL != "" || m.Token != "") {
			t.Errorf("bearer/url leaked into cached settings: %+v", m)
		}
	}
}

// A run that writes gets its scratch directory as a directory grant and exactly
// one write rule, confined to it: claude's write-family rule Edit, never scoped
// to the library or the note's directory. A backend with no name for the grant
// renders no write at all, a run that only reads gets neither, and the saved
// settings never see either grant.
func TestProfile_GrantsTheRunsScratchDirectoryAlone(t *testing.T) {
	root := t.TempDir()
	fs, err := filestore.NewFileStore(root, "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	state, err := services.NewStateService(fs, "", nil)
	if err != nil {
		t.Fatalf("NewStateService: %v", err)
	}
	if err := state.SaveSettings(domain.DefaultSettings()); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	const scratch = "/tmp/sieve/0198c1a0-0001-7000-8000-000000000001/0198c1a0-0001-7000-8000-0000000000aa"
	saved := state.LoadSettings().AI.Containment
	svc := &AIService{state: state, storePath: root, mcp: fakeMCPEndpoint{url: "http://127.0.0.1:9/mcp", token: "t", scratch: scratch}}

	p, _, dir := svc.profileFor(domain.Exchange{Container: "0198c1a0-0001-7000-8000-000000000001"}, true)
	if dir != scratch || !hasName(p.AddDirs(root), scratch) {
		t.Fatalf("scratch = %q, dirs = %v; want %q granted", dir, p.AddDirs(root), scratch)
	}
	run := runFor("claude", p)
	run.LibraryDir, run.Cwd = root, filepath.Join(root, "note")
	var writes []string
	for _, rule := range strings.Split(flagValue(run.args(), "--allowedTools"), ",") {
		if strings.HasPrefix(rule, "Edit") || strings.HasPrefix(rule, "Write") {
			writes = append(writes, rule)
		}
	}
	if want := "Edit(/" + scratch + "/**)"; len(writes) != 1 || writes[0] != want {
		t.Errorf("claude write rules = %v, want exactly [%s]", writes, want)
	}
	copilot := runFor("copilot", p).args()
	if allow := flagValue(copilot, "--allow-tool"); strings.Contains(allow, "Edit") || strings.Contains(strings.ToLower(allow), "write") {
		t.Errorf("copilot allows a write: %q", allow)
	}
	if deny := flagValue(copilot, "--deny-tool"); !strings.Contains(deny, "write") {
		t.Errorf("copilot no longer denies writes: %q", deny)
	}

	if p, _, dir := svc.profileFor(domain.Exchange{Container: "0198c1a0-0001-7000-8000-000000000001"}, false); dir != "" || hasName(p.AddDirs(root), scratch) {
		t.Errorf("a run that only reads was granted the scratch directory %q", dir)
	}
	after := state.LoadSettings().AI.Containment
	if len(after.Tools) != len(saved.Tools) || len(after.Directories) != len(saved.Directories) {
		t.Errorf("the saved profile changed: %+v -> %+v", saved, after)
	}
}

// An AI op runs in its container's root, whatever kind of container it is, as
// the resolver reads it off the container's node: never the parent directory,
// which over-scopes the "note" grant, and the library root only when there is
// no container to run in.
func TestContainerDir_IsTheContainersRoot(t *testing.T) {
	const chat, note = "0197b1f4-5a5a-7000-8000-00000000c001", "0197b1f4-5a5a-7000-8000-00000000d001"
	roots := rootResolver{"sieve://" + chat: "chats/" + chat, "sieve://" + note: "testhost/buffers/" + note, "sieve://rootless": ""}
	for _, tc := range []struct {
		name  string
		nodes domain.NodeResolver
		uuid  string
		want  string
	}{
		{"a chat runs in its own root", roots, chat, filepath.Join("/vault", "chats", chat)},
		{"a note runs in its own root", roots, note, filepath.Join("/vault", "testhost", "buffers", note)},
		{"a container no source holds runs in the library root", roots, "0197b1f4-5a5a-7000-8000-00000000e001", "/vault"},
		{"a node with no root runs in the library root", roots, "rootless", "/vault"},
		{"no container runs in the library root", roots, "", "/vault"},
		{"no resolver runs in the library root", nil, chat, "/vault"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &AIService{nodes: tc.nodes, storePath: "/vault"}
			if got := svc.containerDir(tc.uuid); got != tc.want {
				t.Errorf("containerDir = %q, want %q", got, tc.want)
			}
		})
	}
}

// rootResolver answers each container address with the root it is given for it.
type rootResolver map[string]string

func (r rootResolver) Resolve(addr domain.Address) (domain.NodeDescriptor, error) {
	if root, ok := r[addr.String()]; ok {
		return domain.NodeDescriptor{URI: addr.String(), Root: root}, nil
	}
	return domain.NodeDescriptor{}, domain.ErrNodeNotFound
}

// floorCwd is defence-in-depth in the runner: an empty cwd is a bug (an AI op
// always operates on a note/buffer or, failing that, the library). The runner
// must never let the subprocess inherit the process cwd — on a Finder/Dock-
// launched macOS app that is /. #41.
func TestFloorCwd_NeverEmpty(t *testing.T) {
	if got := floorCwd("", "/vault/library"); got != "/vault/library" {
		t.Errorf("floorCwd(\"\", lib) = %q, want the library floor /vault/library", got)
	}
	if got := floorCwd("/notes/n1", "/vault/library"); got != "/notes/n1" {
		t.Errorf("floorCwd(note, lib) = %q, want the note dir preserved", got)
	}
	// Even the floor can be empty in a degenerate config; then there is nothing to
	// floor to and we must not fabricate a path — return empty and let exec inherit
	// (the caller's fallbacks make this unreachable in practice).
	if got := floorCwd("", ""); got != "" {
		t.Errorf("floorCwd(\"\", \"\") = %q, want empty (no floor available)", got)
	}
}

// captureRunner is a stub CLIRunner: it records the run and returns a canned
// response instead of spawning a real CLI (CI has none installed).
type captureRunner struct {
	run   Run
	ret   string
	err   error
	noted string // what the run's ResponseNote said, asked as the real runner asks it
}

func (c *captureRunner) Run(run Run, note ResponseNote) (string, error) {
	c.run = run
	if c.err == nil && note != nil {
		c.noted = note()
	}
	return c.ret, c.err
}

// RefineLanguage (a representative AI op) must hand the runner the default
// containment profile and the library directory (= storePath) — proving the
// containment floor threads through every AI call without a live CLI.
func TestRefineLanguage_ThreadsProfileAndLibraryDir(t *testing.T) {
	fs, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	state, err := services.NewStateService(fs, "", nil)
	if err != nil {
		t.Fatalf("NewStateService: %v", err)
	}
	prompts, err := NewPromptService(fs)
	if err != nil {
		t.Fatalf("NewPromptService: %v", err)
	}
	settings := domain.DefaultSettings()
	settings.CLI = "claude"
	if err := state.SaveSettings(settings); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}

	cap := &captureRunner{ret: "go"}
	svc := &AIService{state: state, prompts: prompts, storePath: "/vault/library", runner: cap}

	lang, err := svc.RefineLanguage("func main() {}", "", "")
	if err != nil {
		t.Fatalf("RefineLanguage: %v", err)
	}
	if lang != "go" {
		t.Errorf("lang = %q, want go", lang)
	}

	// The library grant resolves to storePath.
	if cap.run.LibraryDir != "/vault/library" {
		t.Errorf("libraryDir = %q, want /vault/library", cap.run.LibraryDir)
	}
	// cwd must NEVER be unset: RefineLanguage has no note context, so it falls
	// back to the library root rather than the process cwd (which on a Finder/
	// Dock-launched macOS app is /). #41.
	if cap.run.Cwd != "/vault/library" {
		t.Errorf("cwd = %q, want the library root /vault/library (never unset)", cap.run.Cwd)
	}
	// The runner receives the default containment floor as CLI-neutral capability
	// labels: Read + Text search + File search + Fetch, no write tools.
	names := cap.run.Profile.ToolNames()
	if len(names) != 4 || names[3] != "Fetch" {
		t.Errorf("profile tools = %v, want [Read Text search File search Fetch]", names)
	}
	for _, tg := range cap.run.Profile.Tools {
		if tg.Label == "Write" || tg.Names["claude"] == "Edit" {
			t.Errorf("default profile must not grant write tool %q", tg.Label)
		}
	}
	if cap.run.CLI.Binary != "claude" || cap.run.CLI.Dialect != "claude" {
		t.Errorf("binary/dialect = %q/%q, want claude/claude", cap.run.CLI.Binary, cap.run.CLI.Dialect)
	}
}

// A configured CLIPath makes the runner spawn the wrapper script while the arg
// dialect keeps following the provider dropdown — the whole point of the setting.
func TestRefineLanguage_CLIPathOverridesBinaryNotDialect(t *testing.T) {
	fs, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	state, err := services.NewStateService(fs, "", nil)
	if err != nil {
		t.Fatalf("NewStateService: %v", err)
	}
	prompts, err := NewPromptService(fs)
	if err != nil {
		t.Fatalf("NewPromptService: %v", err)
	}
	settings := domain.DefaultSettings()
	settings.CLI = "claude"
	settings.CLIPath = "/opt/bin/claude-query.sh"
	if err := state.SaveSettings(settings); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}

	cap := &captureRunner{ret: "go"}
	svc := &AIService{state: state, prompts: prompts, storePath: "/vault/library", runner: cap}

	if _, err := svc.RefineLanguage("func main() {}", "", ""); err != nil {
		t.Fatalf("RefineLanguage: %v", err)
	}
	if cap.run.CLI.Binary != "/opt/bin/claude-query.sh" {
		t.Errorf("binary = %q, want the wrapper path", cap.run.CLI.Binary)
	}
	if cap.run.CLI.Dialect != "claude" {
		t.Errorf("dialect = %q, want claude (dropdown drives the dialect)", cap.run.CLI.Dialect)
	}
}
