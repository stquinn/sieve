package domain

// Refusal is why a call the page made was refused by a rule the page can act on or explain: a code,
// never words. The page owns what a person reads of it. A call whose caller expects the refusal
// answers it in its result; any other returns it as its error, itself and unwrapped, and the page
// reads the code as the cause of the call's failure. The zero Refusal is no refusal.
type Refusal string

const (
	// RefusalStale refuses a text edit whose anchor no longer names the text it
	// was read against.
	RefusalStale Refusal = "stale"
	// RefusalSyncing refuses a page of a note with no published log yet, which
	// the view waits out.
	RefusalSyncing Refusal = "syncing"
	// RefusalBlankName refuses a document or a folder a blank name.
	RefusalBlankName Refusal = "blank-name"
	// RefusalNameTooLong refuses a notebook a name longer than its tablet can be told.
	RefusalNameTooLong Refusal = "name-too-long"
	// RefusalNamedByTablet refuses to rename a notebook its tablet names.
	RefusalNamedByTablet Refusal = "named-by-tablet"
	// RefusalStillOffered refuses to delete a notebook its tablet still offers.
	RefusalStillOffered Refusal = "still-offered"
	// RefusalAssetInUse refuses to delete an asset its container holds.
	RefusalAssetInUse Refusal = "asset-in-use"
)

// Error is the code itself, so that a Refusal prints the same as a string and as an error.
func (r Refusal) Error() string { return string(r) }
