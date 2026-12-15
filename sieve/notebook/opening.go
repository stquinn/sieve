package notebook

import (
	"sieve/sieve/ink"
	"sieve/sieve/ink/link"
)

// Opening is what came of asking the tablet a notebook came from to open it: the outcome and the
// tablet's reason, as ink.OpenResult gives them, and what came of it in words a person is shown.
type Opening struct {
	Outcome ink.OpenOutcome `json:"outcome"`
	// Reason is why the tablet refused, as it said it; "" unless Outcome is ink.OpenRefused.
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

// newOpening is result told in words, device naming the tablet the notebook was written on, ""
// when that is not known.
func newOpening(result ink.OpenResult, device string) Opening {
	o := Opening{Outcome: result.Outcome, Reason: result.Reason}
	if device == "" {
		device = "the tablet"
	}
	switch o.Outcome {
	case ink.OpenOpened:
		o.Message = "Opened on " + device
	case ink.OpenOtherTablet:
		o.Message = "Connected to another tablet"
	case ink.OpenNoAnswer:
		o.Message = "The tablet did not answer"
	case ink.OpenRefused:
		switch o.Reason {
		case link.RefuseNotForeground:
			o.Message = "SieveInk is not open on the tablet"
		case link.RefuseNotOffered:
			o.Message = "This notebook is not shared with this Sieve"
		default:
			o.Message = "The tablet refused: " + o.Reason
		}
	default:
		o.Message = "No tablet connected"
	}
	return o
}
