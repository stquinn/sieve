package command

import (
	"context"
	"strings"
	"testing"

	"sieve/sieve/domain"
)

type recordingNamer struct {
	named []string
}

func (r *recordingNamer) NameNow(ctx context.Context, uuid string) error {
	r.named = append(r.named, uuid)
	return nil
}

func (r *recordingNamer) Refusal(err error) string {
	return "refusal"
}

func TestMetadataCommand_NamesEachRegisteredKindAndRefusesKindWithNone(t *testing.T) {
	resolver := &stubNodeResolver{
		nodes: map[string]domain.NodeDescriptor{
			"sieve://doc-1": {
				URI:  "sieve://doc-1",
				ID:   "doc-1",
				Kind: string(domain.KindNote),
			},
			"sieve://chat-1": {
				URI:  "sieve://chat-1",
				ID:   "chat-1",
				Kind: domain.ChatKind,
			},
			"sieve://note-1": {
				URI:  "sieve://note-1",
				ID:   "note-1",
				Kind: "digital-note",
			},
			"sieve://block-1": {
				URI:  "sieve://block-1",
				ID:   "block-1",
				Kind: "code",
			},
		},
	}

	docNamer := &recordingNamer{}
	chatNamer := &recordingNamer{}
	digitalNoteNamer := &recordingNamer{}

	namers := map[string]domain.ContainerNamer{
		string(domain.KindNote): docNamer,
		domain.ChatKind:         chatNamer,
		"digital-note":          digitalNoteNamer,
	}

	cmd := NewMetadataCommand(namers, resolver)

	// 1. Note
	job, err := cmd.Build("", Context{DocUUID: "doc-1"})
	if err != nil {
		t.Fatalf("Build for note failed: %v", err)
	}
	if _, err := job.Work(); err != nil {
		t.Fatalf("Work for note failed: %v", err)
	}
	if len(docNamer.named) != 1 || docNamer.named[0] != "doc-1" {
		t.Errorf("docNamer got %v, want ['doc-1']", docNamer.named)
	}

	// 2. Chat
	job, err = cmd.Build("", Context{DocUUID: "chat-1"})
	if err != nil {
		t.Fatalf("Build for chat failed: %v", err)
	}
	if _, err := job.Work(); err != nil {
		t.Fatalf("Work for chat failed: %v", err)
	}
	if len(chatNamer.named) != 1 || chatNamer.named[0] != "chat-1" {
		t.Errorf("chatNamer got %v, want ['chat-1']", chatNamer.named)
	}

	// 3. Digital note
	job, err = cmd.Build("", Context{DocUUID: "note-1"})
	if err != nil {
		t.Fatalf("Build for digital note failed: %v", err)
	}
	if _, err := job.Work(); err != nil {
		t.Fatalf("Work for digital note failed: %v", err)
	}
	if len(digitalNoteNamer.named) != 1 || digitalNoteNamer.named[0] != "note-1" {
		t.Errorf("digitalNoteNamer got %v, want ['note-1']", digitalNoteNamer.named)
	}

	// 4. Kind with no namer (block container)
	_, err = cmd.Build("", Context{DocUUID: "block-1"})
	if err == nil {
		t.Fatal("Build for block container should refuse, got nil")
	}
	if !strings.Contains(err.Error(), "/metadata: this has nothing to name") {
		t.Errorf("Build err = %q, want '/metadata: this has nothing to name'", err.Error())
	}

	// 5. No container carried
	_, err = cmd.Build("", Context{})
	if err == nil {
		t.Fatal("Build with no container should refuse, got nil")
	}
	if !strings.Contains(err.Error(), "carried none") {
		t.Errorf("Build err = %q, want 'carried none'", err.Error())
	}
}
