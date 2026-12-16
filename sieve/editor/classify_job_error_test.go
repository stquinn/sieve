package editor

import (
	"context"
	"errors"
	"fmt"
	"sieve/sieve/domain"
	"testing"
)

// classifyJobError is the framework's single error-to-status mapper. A
// deadline/timeout (wrapped context.DeadlineExceeded or a "timeout" string the
// CLI produces without wrapping it) settles as TIMEOUT; everything else is ERROR.
func TestClassifyJobError(t *testing.T) {
	es := &editorService{}
	cases := []struct {
		name string
		err  error
		want domain.BlockStatus
	}{
		{"wrapped DeadlineExceeded", fmt.Errorf("run failed: %w", context.DeadlineExceeded), domain.BlockStatusTimeout},
		{"bare DeadlineExceeded", context.DeadlineExceeded, domain.BlockStatusTimeout},
		{"cli timeout string (unwrapped)", errors.New("cli timeout after 20 seconds"), domain.BlockStatusTimeout},
		{"generic error", errors.New("boom"), domain.BlockStatusError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := es.classifyJobError(tc.err); got != tc.want {
				t.Fatalf("classifyJobError(%v) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
}
