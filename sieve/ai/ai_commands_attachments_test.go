package ai

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"sieve/sieve/command"
	"sieve/sieve/domain"
)

// The AI family is treated UNIFORMLY: /btw, /summary and /todo all send their
// question through the same backend, so all three consume a turn's attachments
// the same way. Every assertion below runs against the whole family rather than
// pinning /btw and hoping.
type aiFamilyCase struct {
	name string
	text string
	make func(*AIService) command.Command
}

func aiFamily() []aiFamilyCase {
	return []aiFamilyCase{
		{"btw", "how do tokens rotate?", func(s *AIService) command.Command { return NewBtwCommand(s, nil) }},
		{"summary", "", func(s *AIService) command.Command { return NewSummaryCommand(s, nil) }},
		{"todo", "", func(s *AIService) command.Command { return NewTodoCommand(s, nil) }},
	}
}

const (
	authURI  = "sieve://aaaaaaaa-1a2b-4c5d-8e9f-a1b2c3d4e5f6"
	retryURI = "sieve://bbbbbbbb-1a2b-4c5d-8e9f-a1b2c3d4e5f6"
)

// attachedPair is what the composer sends and the envelope carries: addresses
// and the titles they were attached under. Nothing more is needed to render the
// manifest, and nothing more is ever fetched.
func attachedPair() []domain.Attachment {
	return []domain.Attachment{
		{URI: authURI, Title: "Auth Design"},
		{URI: retryURI, Title: "Retry RFC"},
	}
}

// runFamilyCommand builds and runs one command to completion against a stubbed
// runner (CI has no AI CLI to exec), returning the pending attrs, the completed
// attrs and the prompt the backend was handed.
func runFamilyCommand(t *testing.T, c command.Command, text string, ctx command.Context, cap *captureRunner) (pending, done map[string]interface{}, prompt string) {
	t.Helper()
	job, err := c.Build(text, ctx)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	blk, err := job.Work()
	if err != nil {
		t.Fatalf("Work: %v", err)
	}
	return job.Pending.Attrs, blk.Attrs, cap.run.Prompt.String()
}

// familyManifestEntries pulls the JSON array out of the section a command
// rendered, so assertions are about the DATA rather than surrounding whitespace.
func familyManifestEntries(t *testing.T, prompt string) []map[string]any {
	t.Helper()
	at := strings.Index(prompt, "ATTACHED DOCUMENTS")
	if at < 0 {
		t.Fatalf("prompt carries no attachments section:\n%s", prompt)
	}
	section := prompt[at:]
	open := strings.Index(section, "[")
	closing := strings.Index(section, "\n]")
	if open < 0 || closing < open {
		t.Fatalf("section carries no JSON array:\n%s", section)
	}
	var entries []map[string]any
	if err := json.Unmarshal([]byte(section[open:closing+2]), &entries); err != nil {
		t.Fatalf("section JSON is not parseable (%v):\n%s", err, section)
	}
	return entries
}

// Every AI-family command renders ONE ATTACHED DOCUMENTS section naming this
// turn's documents by the coordinate get_by_uri takes — the same string the block
// persisted, so nothing anywhere translates. There is one renderer
// (domain.Attachments.PromptSection), asserted here through a real command so the
// ai-block path and the command path cannot drift into two wordings.
func TestAIFamily_RendersOneManifestSectionForItsAttachments(t *testing.T) {
	for _, tc := range aiFamily() {
		t.Run(tc.name, func(t *testing.T) {
			cap := &captureRunner{ret: "answer"}
			svc := newSmartTestService(t, cap)

			_, _, prompt := runFamilyCommand(t, tc.make(svc), tc.text,
				command.NewContext(nil, attachedPair(), nil), cap)

			if n := strings.Count(prompt, "ATTACHED DOCUMENTS"); n != 1 {
				t.Fatalf("rendered %d sections, want exactly 1:\n%s", n, prompt)
			}
			if !strings.Contains(prompt, "get_by_uri") {
				t.Errorf("the manifest must name the retrieval verb:\n%s", prompt)
			}

			// Attachments are a property of the QUESTION, so the section sits with
			// it — the same seam and the same order the ai-block path renders
			// (question, then its attached documents).
			if tc.text != "" && !strings.Contains(prompt, tc.text+"\n\nATTACHED DOCUMENTS") {
				t.Errorf("the section must follow the question it belongs to:\n%s", prompt)
			}

			entries := familyManifestEntries(t, prompt)
			if len(entries) != 2 {
				t.Fatalf("entries = %+v, want both attachments", entries)
			}
			// The entry's uri is the persisted coordinate, byte-for-byte — the
			// same string the result block stores and the model passes back.
			if entries[0]["title"] != "Auth Design" || entries[0]["uri"] != authURI {
				t.Errorf("entry[0] = %+v", entries[0])
			}
			if entries[1]["title"] != "Retry RFC" || entries[1]["uri"] != retryURI {
				t.Errorf("entry[1] = %+v", entries[1])
			}
		})
	}
}

// The result ai-block PERSISTS what it was given, in the {uri,title} shape the
// attr is stored as — that is what renders the chip row (in the document and in
// the command popup, which hosts the same renderer) and what a later read of the
// block shows. The PENDING envelope carries it too, so the chips are there while
// the answer is still in flight.
func TestAIFamily_ResultBlockCarriesThePersistedAttachments(t *testing.T) {
	for _, tc := range aiFamily() {
		t.Run(tc.name, func(t *testing.T) {
			cap := &captureRunner{ret: "answer"}
			svc := newSmartTestService(t, cap)

			pending, done, _ := runFamilyCommand(t, tc.make(svc), tc.text,
				command.NewContext(nil, attachedPair(), nil), cap)

			for _, attrs := range []map[string]interface{}{pending, done} {
				list, ok := attrs[domain.AttachmentsAttr].([]interface{})
				if !ok || len(list) != 2 {
					t.Fatalf("attachments attr = %#v, want the canonical 2-entry form", attrs[domain.AttachmentsAttr])
				}
				first, ok := list[0].(map[string]interface{})
				if !ok || first["uri"] != authURI || first["title"] != "Auth Design" {
					t.Fatalf("entry[0] = %#v, want the attached {uri,title}", list[0])
				}
			}
		})
	}
}

// An attachment no verb can dereference degrades: the entry renders as
// unavailable, labelled by its title, and the command still runs.
func TestAIFamily_UndereferenceableAttachmentDegradesRatherThanFailing(t *testing.T) {
	for _, tc := range aiFamily() {
		t.Run(tc.name, func(t *testing.T) {
			cap := &captureRunner{ret: "answer"}
			svc := newSmartTestService(t, cap)

			_, done, prompt := runFamilyCommand(t, tc.make(svc), tc.text,
				command.NewContext(nil, []domain.Attachment{{URI: "sieve://gone", Title: "Deleted Doc"}}, nil), cap)

			if done["status"] != "COMPLETE" || popupAnswerOf(t, done) != "answer" {
				t.Fatalf("a bad attachment failed the command: %+v", done)
			}
			entries := familyManifestEntries(t, prompt)
			if len(entries) != 1 || entries[0]["unavailable"] != true || entries[0]["title"] != "Deleted Doc" {
				t.Fatalf("degraded entry = %+v", entries)
			}
			if _, hasURI := entries[0]["uri"]; hasURI {
				t.Errorf("an unavailable entry has nothing to fetch: %+v", entries[0])
			}
		})
	}
}

// A command invoked with NO attachments adds nothing to the prompt — not even a
// separator — and writes no attr on the block.
func TestAIFamily_NoAttachmentsIsUnchanged(t *testing.T) {
	for _, tc := range aiFamily() {
		t.Run(tc.name, func(t *testing.T) {
			bareCap := &captureRunner{ret: "answer"}
			bare := newSmartTestService(t, bareCap)
			ctxRaw := []byte(`{"selectedText":"selection content"}`)
			pending, done, barePrompt := runFamilyCommand(t, tc.make(bare), tc.text, command.NewContext(ctxRaw, nil, nil), bareCap)

			if strings.Contains(barePrompt, "ATTACHED") {
				t.Fatalf("an attachment-less turn grew a section:\n%s", barePrompt)
			}
			for _, attrs := range []map[string]interface{}{pending, done} {
				if _, present := attrs[domain.AttachmentsAttr]; present {
					t.Fatalf("an attachment-less turn wrote the attr: %#v", attrs[domain.AttachmentsAttr])
				}
			}

			attCap := &captureRunner{ret: "answer"}
			att := newSmartTestService(t, attCap)
			_, _, withPrompt := runFamilyCommand(t, tc.make(att), tc.text,
				command.NewContext(ctxRaw, attachedPair(), nil), attCap)

			// Removing the one inserted section must give back the bare prompt
			// byte-for-byte: the section is the ONLY difference between them.
			section := domain.Attachments(attachedPair()).PromptSection()
			if got := strings.Replace(withPrompt, "\n\n"+section, "", 1); got != barePrompt {
				t.Fatalf("the section is not the ONLY difference:\ngot:\n%s\nwant:\n%s", got, barePrompt)
			}
		})
	}
}

// /btw without attachments sends the btw brief and the bare question as its
// data, and nothing else.
func TestBtw_NoAttachments_PromptIsTheBriefAndTheQuestion(t *testing.T) {
	cap := &captureRunner{ret: "answer"}
	svc := newSmartTestService(t, cap)

	runFamilyCommand(t, NewBtwCommand(svc, nil), "what is SRP", command.NewContext(nil, nil, nil), cap)
	cap.assertRan(t, svc.prompts, "btw", "", BtwData{Question: "what is SRP"})
}

// Every AI-family command answers into its OWN block: the run's MCP token is
// bound to the command's exchange, the run ends once its CLI exits, and when the
// model wrote the answer with the tool the completion carries none of its own
// and the response log says the final message was discarded.
func TestAIFamily_AnswersIntoTheCommandsOwnBlock(t *testing.T) {
	ex := domain.Exchange{Container: "0197b1f4-5a5a-7000-8000-00000000e001", Block: "c-1", Holder: domain.HeldByCommand}
	for _, tc := range aiFamily() {
		for _, written := range []int{0, 2} {
			t.Run(fmt.Sprintf("%s, %d written", tc.name, written), func(t *testing.T) {
				cap := &captureRunner{ret: "the final message"}
				svc := newSmartTestService(t, cap)
				mcpEp := &fakeDocMCPEndpoint{url: "http://127.0.0.1:41234/mcp", written: written}
				svc.SetMCPEndpoint(mcpEp)
				ctx := command.NewContext([]byte(`{"selectedText":"selection content"}`), nil, nil)
				ctx.Exchange = ex

				_, done, _ := runFamilyCommand(t, tc.make(svc), tc.text, ctx, cap)

				if mcpEp.lastEx != ex || len(mcpEp.ended) != 1 {
					t.Fatalf("token bound to %+v and %d runs ended, want %+v and one", mcpEp.lastEx, len(mcpEp.ended), ex)
				}
				if written == 0 {
					if got := popupAnswerOf(t, done); got != "the final message" {
						t.Errorf("answer = %q, want the final message", got)
					}
					return
				}
				if _, has := done["answer"]; has || done["status"] != "COMPLETE" {
					t.Errorf("a written answer's completion = %+v, want COMPLETE with no answer of its own", done)
				}
				if !strings.Contains(cap.noted, "discarded") {
					t.Errorf("the response log was told %q, want the final message discarded", cap.noted)
				}
			})
		}
	}
}

func TestAIFamily_SummaryAndTodo_ChatNoSelectionCarriesBodyInLabelledField(t *testing.T) {
	chatBody := "What is CQRS?\n\n**ANSWER:** Command Query Responsibility Segregation."
	resolver := &stubResolver{
		desc: domain.NodeDescriptor{
			URI:   "sieve://chat-uuid-1",
			ID:    "chat-uuid-1",
			Kind:  string(domain.ChatKind),
			Title: "CQRS Chat",
			Body:  chatBody,
		},
	}

	for _, tc := range []struct {
		name string
		cmd  func(*AIService) command.Command
	}{
		{"summary", func(s *AIService) command.Command { return NewSummaryCommand(s, resolver) }},
		{"todo", func(s *AIService) command.Command { return NewTodoCommand(s, resolver) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cap := &captureRunner{ret: "answer"}
			svc := newSmartTestService(t, cap)
			ctx := command.NewContext(nil, nil, nil)
			ctx.DocUUID = "chat-uuid-1"

			_, _, prompt := runFamilyCommand(t, tc.cmd(svc), "", ctx, cap)

			// Body must be in the prompt under CONTENT TO WORK ON, not SELECTED TEXT
			if !strings.Contains(prompt, "CONTENT TO WORK ON:\n"+chatBody) {
				t.Errorf("prompt missing chat body under CONTENT TO WORK ON:\n%s", prompt)
			}
			if strings.Contains(prompt, "SELECTED TEXT:\n"+chatBody) {
				t.Errorf("chat body should not be under SELECTED TEXT:\n%s", prompt)
			}
		})
	}
}
