package requesthandlers

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

// notePatchRequest changes a note's properties.
type notePatchRequest struct {
	Name string `json:"name"` // the new display name
}

// folderPatchRequest changes a folder's properties. Both fields are pointers
// because this is a patch: absent must be distinguishable from empty-or-false,
// or renaming a folder would silently collapse it.
type folderPatchRequest struct {
	Name *string `json:"name,omitempty"` // the new display name
	Open *bool   `json:"open,omitempty"` // whether the folder is expanded in the tree
}

// folderCreateRequest makes a new folder.
type folderCreateRequest struct {
	Name string `json:"name"`
}

// requestBody reads one request's parameters in EITHER costume the same
// resource is addressed in: the JSON body a typed client sends, and
// the urlencoded body an HTMX dialog form sends under the same names. It is one
// contract in two encodings, not two doors — refusing the form would mean a
// second route for every dialog, which is the duplication this epic removes.
//
// The form half also covers query parameters: net/http folds the URL query into
// r.Form, so ?name=… and a submitted field arrive the same way.
type requestBody struct{ r *http.Request }

// isJSON reports whether the caller declared a JSON body.
func (b requestBody) isJSON() bool {
	return strings.HasPrefix(b.r.Header.Get("Content-Type"), "application/json")
}

// notePatch reads what a note PATCH changes.
func (b requestBody) notePatch() (notePatchRequest, error) {
	var req notePatchRequest
	if b.isJSON() {
		err := json.NewDecoder(b.r.Body).Decode(&req)
		return req, err
	}
	req.Name = b.r.FormValue("name")
	return req, nil
}

// folderPatch reads what a folder PATCH changes. Both fields are pointers
// because absent must stay distinguishable from empty-or-false: a rename that
// carried no `open` must not collapse the folder.
func (b requestBody) folderPatch() (folderPatchRequest, error) {
	var req folderPatchRequest
	if b.isJSON() {
		err := json.NewDecoder(b.r.Body).Decode(&req)
		return req, err
	}
	if err := b.r.ParseForm(); err != nil {
		return req, err
	}
	if b.r.Form.Has("name") {
		name := b.r.FormValue("name")
		req.Name = &name
	}
	if b.r.Form.Has("open") {
		open, err := strconv.ParseBool(b.r.FormValue("open"))
		if err != nil {
			return req, err
		}
		req.Open = &open
	}
	return req, nil
}

// folderCreate reads the new folder's name.
func (b requestBody) folderCreate() (folderCreateRequest, error) {
	var req folderCreateRequest
	if b.isJSON() {
		err := json.NewDecoder(b.r.Body).Decode(&req)
		return req, err
	}
	req.Name = b.r.FormValue("name")
	return req, nil
}
