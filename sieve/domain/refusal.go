package domain

// Refusal is the reason a call the page made was refused, as the refusal's
// cause carries it: the word the page tells one refusal from another by. The
// zero Refusal is a refusal the page is told no reason for.
type Refusal string

const (
	// RefusalStale refuses a text edit whose anchor no longer names the text it
	// was read against.
	RefusalStale Refusal = "stale"
	// RefusalSyncing refuses a page of a note with no published log yet, which
	// the view waits out.
	RefusalSyncing Refusal = "syncing"
)
