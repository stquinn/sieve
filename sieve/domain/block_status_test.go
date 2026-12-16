package domain

import "testing"

// Each status answers the questions asked of it: whether its job is due or running, whether it ended
// without finishing, and whether it has ended at all. A block with no job is none of them.
func TestBlockStatus_Questions(t *testing.T) {
	for _, tc := range []struct {
		status                       BlockStatus
		running, unfinished, settled bool
	}{
		{BlockStatusPending, true, false, false},
		{BlockStatusDispatched, true, false, false},
		{BlockStatusComplete, false, false, true},
		{BlockStatusFolded, false, false, true},
		{BlockStatusError, false, true, true},
		{BlockStatusTimeout, false, true, true},
		{BlockStatusStopped, false, true, true},
		{"", false, false, false},
	} {
		t.Run(string(tc.status), func(t *testing.T) {
			if got := tc.status.Running(); got != tc.running {
				t.Errorf("Running = %v, want %v", got, tc.running)
			}
			if got := tc.status.Unfinished(); got != tc.unfinished {
				t.Errorf("Unfinished = %v, want %v", got, tc.unfinished)
			}
			if got := tc.status.Settled(); got != tc.settled {
				t.Errorf("Settled = %v, want %v", got, tc.settled)
			}
		})
	}
}
