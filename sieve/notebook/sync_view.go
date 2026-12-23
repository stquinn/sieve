package notebook

import (
	"fmt"
	"time"

	"sieve/sieve/ink"
)

// SyncView is Ink's sync as the settings dialog's Notebooks tab shows it, its
// words decided here.
type SyncView struct {
	Enabled bool `json:"enabled"`
	// Supported is false when this computer has no Bluetooth ink.
	Supported bool `json:"supported"`
	// Key is the pairing key in groups of four; SieveID the name it gives this
	// Sieve on the link.
	Key     string `json:"key"`
	SieveID string `json:"sieveId"`
	// Link is the link's state in words; Problem why it fails, "" for none.
	Link    string `json:"link"`
	Problem string `json:"problem"`
	// Unreadable says which notebooks need a newer Sieve, "" when none do.
	Unreadable string `json:"unreadable"`
	// Session is the last session's numbers, nil before the first.
	Session    *SessionView    `json:"session"`
	Companions []CompanionView `json:"companions"`
}

// SessionView is the last sync session in words. Companion is "" when the
// session named none; Throughput is "" for a catch-up too short to rate.
type SessionView struct {
	Companion  string `json:"companion"`
	Connect    string `json:"connect"`
	Records    int    `json:"records"`
	Received   string `json:"received"`
	CatchUp    string `json:"catchUp"`
	Throughput string `json:"throughput"`
}

// CompanionView is a tablet that has sent notebooks: its Name and how many,
// in words ("1 notebook").
type CompanionView struct {
	Name  string `json:"name"`
	Notes string `json:"notes"`
}

// rateFloor is the shortest catch-up a throughput is shown for.
const rateFloor = 50 * time.Millisecond

// View is st as the Notebooks tab shows it.
func (st Status) View() SyncView {
	v := SyncView{
		Enabled: st.Enabled, Supported: st.Supported, Key: st.Key, SieveID: st.SieveID,
		Link: st.linkText(), Problem: st.Link.Problem, Companions: []CompanionView{},
	}
	unreadable := 0
	for _, n := range st.Notes {
		if n.Unreadable {
			unreadable++
		}
	}
	switch {
	case unreadable == 1:
		v.Unreadable = "1 notebook holds records this Sieve does not understand: a newer Sieve is needed to sync it. It is marked in the sidebar."
	case unreadable > 1:
		v.Unreadable = fmt.Sprintf("%d notebooks hold records this Sieve does not understand: a newer Sieve is needed to sync them. They are marked in the sidebar.", unreadable)
	}
	if st.HasSession {
		v.Session = st.sessionView()
	}
	for _, c := range st.Companions {
		name, notes := c.Device, fmt.Sprintf("%d notebooks", c.Notes)
		if name == "" {
			name = c.Identity
		}
		if c.Notes == 1 {
			notes = "1 notebook"
		}
		v.Companions = append(v.Companions, CompanionView{Name: name, Notes: notes})
	}
	return v
}

// sessionView is st's last session in words, its companion named as st's
// companions name it.
func (st Status) sessionView() *SessionView {
	n := st.Session
	v := &SessionView{Companion: n.Companion, Records: n.Records}
	for _, c := range st.Companions {
		if c.Identity == n.Companion && c.Device != "" {
			v.Companion = c.Device
		}
	}
	v.Connect, v.CatchUp = st.duration(n.Connect), st.duration(n.CatchUp)
	v.Received = fmt.Sprintf("%.1f kB", float64(n.Bytes)/1000)
	if n.CatchUp >= rateFloor {
		v.Throughput = fmt.Sprintf("%.1f kB/s", n.KBps())
	}
	return v
}

// duration is d in whole milliseconds under a second, and in seconds to a
// tenth from one up.
func (st Status) duration(d time.Duration) string {
	ms := d.Round(time.Millisecond)
	switch {
	case d <= 0:
		return "0 ms"
	case ms == 0:
		return "under 1 ms"
	case ms < time.Second:
		return fmt.Sprintf("%d ms", ms.Milliseconds())
	default:
		return fmt.Sprintf("%.1f s", d.Seconds())
	}
}

// linkText is the link's state in words.
func (st Status) linkText() string {
	switch st.Link.Phase {
	case ink.LinkConnected:
		return "Connected to " + st.Link.Companion
	case ink.LinkLooking:
		return "Looking for a companion"
	default:
		return "Off"
	}
}
