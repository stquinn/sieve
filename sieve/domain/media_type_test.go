package domain

import "testing"

func TestMediaType_Questions(t *testing.T) {
	for _, tc := range []struct {
		t      MediaType
		image  bool
		text   bool
		family string
	}{
		{"text/yaml", false, true, "yaml"},
		{"text/plain", false, true, "text"},
		{"text/x-rust", false, true, "rust"},
		{"application/json", false, true, "json"},
		{"application/x-shellscript", false, true, "shellscript"},
		{"application/pdf", false, false, "pdf"},
		{"image/png", true, false, "png"},
		{"image/svg+xml", true, false, "svg"},
		{"application/vnd.openxmlformats-officedocument.wordprocessingml.document", false, false, "document"},
		{"sieve/note", false, false, "note"},
		{"application/octet-stream", false, false, "octet-stream"},
	} {
		t.Run(string(tc.t), func(t *testing.T) {
			if got := tc.t.IsImage(); got != tc.image {
				t.Errorf("IsImage = %v, want %v", got, tc.image)
			}
			if got := tc.t.IsText(); got != tc.text {
				t.Errorf("IsText = %v, want %v", got, tc.text)
			}
			if got := tc.t.Family(); got != tc.family {
				t.Errorf("Family = %q, want %q", got, tc.family)
			}
		})
	}
}

func TestMediaType_Bare(t *testing.T) {
	if got := MediaType("text/plain; charset=utf-8").Bare(); got != MediaTypePlainText {
		t.Errorf("Bare = %q, want text/plain", got)
	}
}
