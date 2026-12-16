package domain

// Refusal is why a call the page made was refused when the refusal is an
// outcome the page expects and acts on: it is answered in the call's result,
// not as an error. The zero Refusal is no refusal.
type Refusal string

const (
	// RefusalStale refuses a text edit whose anchor no longer names the text it
	// was read against.
	RefusalStale Refusal = "stale"
	// RefusalSyncing refuses a page of a note with no published log yet, which
	// the view waits out.
	RefusalSyncing Refusal = "syncing"
)
