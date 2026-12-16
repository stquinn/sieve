package domain

// BlockStatus is where a block's job stands, stored as the string its "status"
// attr holds. A block with no job has none ("").
type BlockStatus string

const (
	// BlockStatusPending is a block whose job is due and not yet claimed.
	BlockStatusPending BlockStatus = "PENDING"
	// BlockStatusDispatched is a block whose job is claimed and running.
	BlockStatusDispatched BlockStatus = "DISPATCHED"
	// BlockStatusComplete is a block whose job finished.
	BlockStatusComplete BlockStatus = "COMPLETE"
	// BlockStatusError is a block whose job failed.
	BlockStatusError BlockStatus = "ERROR"
	// BlockStatusTimeout is a block whose job's work timed out.
	BlockStatusTimeout BlockStatus = "TIMEOUT"
	// BlockStatusFolded is a chat exchange asked while another was being
	// answered and answered together with the exchanges queued after it: it
	// carries no answer of its own, and its answeredBy attr names the exchange
	// whose answer covers it.
	BlockStatusFolded BlockStatus = "FOLDED"
	// BlockStatusStopped is a block whose job a person stopped while it was
	// queued or running. It keeps whatever the job wrote before the stop.
	BlockStatusStopped BlockStatus = "STOPPED"
)

// Running reports whether the block's job is due or running: PENDING or
// DISPATCHED.
func (s BlockStatus) Running() bool {
	return s == BlockStatusPending || s == BlockStatusDispatched
}

// Unfinished reports whether the block's job ended without finishing: it
// failed, timed out or was stopped. Such a job may be run again.
func (s BlockStatus) Unfinished() bool {
	return s == BlockStatusError || s == BlockStatusTimeout || s == BlockStatusStopped
}

// Settled reports whether the block's job has ended, however it ended:
// complete, folded into another's answer, or unfinished.
func (s BlockStatus) Settled() bool {
	return s == BlockStatusComplete || s == BlockStatusFolded || s.Unfinished()
}
