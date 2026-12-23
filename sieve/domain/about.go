package domain

// About is the app itself as the page shows it in Help: its release version
// and every open-source component it bundles.
type About struct {
	// Version is the release version; "dev" for a build no release stamped.
	Version string `json:"version"`
	// Credits is every bundled component, in the order the credits list them;
	// empty, never nil, when they cannot be read.
	Credits []Credit `json:"credits"`
}

// Credit is one bundled open-source component: one entry of the generated
// third-party-licenses.json (tools/gencredits).
type Credit struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	License   string `json:"license"`
	Copyright string `json:"copyright"`
	Source    string `json:"source"`
	Note      string `json:"note"`
	Text      string `json:"text"`
}
