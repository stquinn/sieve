package command

import (
	"strings"
	"testing"

	"sieve/sieve/domain"
)

func TestDevCommands_StatsHashBase64_ChatAndNotebook(t *testing.T) {
	resolver := &stubNodeResolver{
		nodes: map[string]domain.NodeDescriptor{
			"sieve://chat-1": {
				URI:   "sieve://chat-1",
				ID:    "chat-1",
				Kind:  string(domain.ChatKind),
				Title: "My Chat",
				Body:  "Exchange question\n\nExchange answer",
			},
			"sieve://notebook-1": {
				URI:   "sieve://notebook-1",
				ID:    "notebook-1",
				Kind:  string(domain.NotebookKind),
				Title: "Kitchen plans",
				Body:  "A line read\n\nAnother page",
			},
		},
	}

	statsCmd := NewStatsCommand(resolver)
	hashCmd := NewHashCommand(resolver)
	base64Cmd := NewBase64Command(resolver)

	for _, container := range []struct {
		name string
		uuid string
		body string
	}{
		{"chat container", "chat-1", "Exchange question\n\nExchange answer"},
		{"notebook", "notebook-1", "A line read\n\nAnother page"},
	} {
		t.Run(container.name, func(t *testing.T) {
			ctx := Context{DocUUID: container.uuid}

			// /stats
			job, err := statsCmd.Build("", ctx)
			if err != nil {
				t.Fatalf("/stats Build failed: %v", err)
			}
			block, err := job.Work()
			if err != nil {
				t.Fatalf("/stats Work failed: %v", err)
			}
			resp, _ := block.Attrs["response"].(string)
			if !strings.Contains(resp, "Scope: Container") {
				t.Errorf("/stats response %q missing Scope: Container", resp)
			}

			// /hash
			job, err = hashCmd.Build("", ctx)
			if err != nil {
				t.Fatalf("/hash Build failed: %v", err)
			}
			block, err = job.Work()
			if err != nil {
				t.Fatalf("/hash Work failed: %v", err)
			}
			resp, _ = block.Attrs["response"].(string)
			if !strings.Contains(resp, "Input: **Container**") {
				t.Errorf("/hash response %q missing Container input line", resp)
			}

			// /base64
			job, err = base64Cmd.Build("", ctx)
			if err != nil {
				t.Fatalf("/base64 Build failed: %v", err)
			}
			block, err = job.Work()
			if err != nil {
				t.Fatalf("/base64 Work failed: %v", err)
			}
			resp, _ = block.Attrs["response"].(string)
			if !strings.Contains(resp, "Input: **Container**") {
				t.Errorf("/base64 response %q missing Container input line", resp)
			}
		})
	}
}

func TestJWTCommand_DecodeSegment(t *testing.T) {
	c := NewJWTCommand()

	cases := []struct {
		name     string
		seg      string
		wantErr  bool
		contains string // substring expected in the decoded output on success
	}{
		{
			// {"alg":"HS256"} — base64url length 20 → %4 == 0, no padding needed.
			name:     "no padding needed",
			seg:      "eyJhbGciOiJIUzI1NiJ9",
			contains: `"alg": "HS256"`,
		},
		{
			// {"a":1} → "eyJhIjoxfQ" (len 10, %4 == 2 → "==" restored).
			name:     "two-char padding restored",
			seg:      "eyJhIjoxfQ",
			contains: `"a": 1`,
		},
		{
			// {"ab":1} → "eyJhYiI6MX0" (len 11, %4 == 3 → "=" restored).
			name:     "one-char padding restored",
			seg:      "eyJhYiI6MX0",
			contains: `"ab": 1`,
		},
		{
			name:    "invalid base64url",
			seg:     "!!!not-base64!!!",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := c.decodeSegment(tc.seg)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("decodeSegment(%q) = %q, want error", tc.seg, out)
				}
				return
			}
			if err != nil {
				t.Fatalf("decodeSegment(%q) unexpected error: %v", tc.seg, err)
			}
			if !strings.Contains(out, tc.contains) {
				t.Fatalf("decodeSegment(%q) = %q, want to contain %q", tc.seg, out, tc.contains)
			}
		})
	}
}
