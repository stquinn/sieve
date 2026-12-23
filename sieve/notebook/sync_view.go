package notebook

import (
	"time"

	"sieve/sieve/ink"
)

// SyncView is Ink's sync as the settings dialog's Notebooks tab reads it: data
// and typed codes, worded by the page.
type SyncView struct {
	Enabled bool `json:"enabled"`
	// Supported is false when this computer has no Bluetooth ink.
	Supported bool `json:"supported"`
	// Key is the pairing key in groups of four; SieveID the name it gives this
	// Sieve on the link.
	Key     string `json:"key"`
	SieveID string `json:"sieveId"`
	// Phase is where the link stands; Companion the identity it is connected
	// to, "" unless Phase is ink.LinkConnected.
	Phase     ink.LinkPhase `json:"phase"`
	Companion string        `json:"companion"`
	// Problem is why the link fails, "" for none.
	Problem string `json:"problem"`
	// Unreadable is how many notebooks hold records this Sieve cannot read.
	Unreadable int `json:"unreadable"`
	// Session is the last session's numbers, nil before the first.
	Session    *SessionView    `json:"session"`
	Companions []CompanionView `json:"companions"`
}

// SessionView is the last sync session's numbers. Companion is "" when the
// session named none. ConnectMs and CatchUpMs are durations in milliseconds,
// fractional under one; Bytes is what the catch-up received. KBps is its
// throughput in kilobytes a second, 0 for a catch-up too short to rate.
type SessionView struct {
	Companion string  `json:"companion"`
	ConnectMs float64 `json:"connectMs"`
	Records   int     `json:"records"`
	Bytes     int64   `json:"bytes"`
	CatchUpMs float64 `json:"catchUpMs"`
	KBps      float64 `json:"kbps"`
}

// CompanionView is a tablet that has sent notebooks: its Name (its device's,
// else its identity) and how many Notebooks.
type CompanionView struct {
	Name      string `json:"name"`
	Notebooks int    `json:"notebooks"`
}

// rateFloor is the shortest catch-up a throughput is given for.
const rateFloor = 50 * time.Millisecond

// View is st as the Notebooks tab reads it.
func (st Status) View() SyncView {
	v := SyncView{
		Enabled: st.Enabled, Supported: st.Supported, Key: st.Key, SieveID: st.SieveID,
		Phase: st.Link.Phase, Problem: st.Link.Problem, Companions: []CompanionView{},
	}
	if v.Phase == "" {
		v.Phase = ink.LinkOff
	}
	if v.Phase == ink.LinkConnected {
		v.Companion = st.Link.Companion
	}
	for _, n := range st.Notes {
		if n.Unreadable {
			v.Unreadable++
		}
	}
	if st.HasSession {
		v.Session = st.sessionView()
	}
	for _, c := range st.Companions {
		name := c.Device
		if name == "" {
			name = c.Identity
		}
		v.Companions = append(v.Companions, CompanionView{Name: name, Notebooks: c.Notes})
	}
	return v
}

// sessionView is st's last session, its companion named as st's companions
// name it.
func (st Status) sessionView() *SessionView {
	n := st.Session
	v := &SessionView{
		Companion: n.Companion, Records: n.Records, Bytes: n.Bytes,
		ConnectMs: st.millis(n.Connect), CatchUpMs: st.millis(n.CatchUp),
	}
	for _, c := range st.Companions {
		if c.Identity == n.Companion && c.Device != "" {
			v.Companion = c.Device
		}
	}
	if n.CatchUp >= rateFloor {
		v.KBps = n.KBps()
	}
	return v
}

// millis is d in milliseconds, 0 for none.
func (st Status) millis(d time.Duration) float64 {
	if d <= 0 {
		return 0
	}
	return float64(d) / float64(time.Millisecond)
}
