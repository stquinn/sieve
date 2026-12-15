package protocol

import (
	"maps"

	"sieve/sieve/domain"
)

// InvalidateFrame tells every connected workspace socket that a subject changed
// and the views showing it are stale. It is a NUDGE, not a payload: the client
// refetches the affected view over HTTP.
type InvalidateFrame struct {
	Type  string `json:"type"`
	Topic Topic  `json:"topic"`
}

// NewInvalidateFrame builds the invalidation broadcast for one topic.
func NewInvalidateFrame(topic Topic) InvalidateFrame {
	return InvalidateFrame{Type: TypeInvalidate, Topic: topic}
}

// ContainerDeletedFrame is NEWS, not an instruction: the container it names is
// already gone from the store, and every workspace socket hears so. A client
// RECONCILES against it — drops whatever it still holds for that uuid (its tab
// bookkeeping, its editor, that editor's document socket) and refetches the
// views that list containers of its kind — rather than being asked to perform a
// deletion of its own.
//
// Acting on it is IDEMPOTENT: a client that never held the container does
// nothing, and one that hears the same news twice does nothing the second time.
//
// It is emitted BEFORE the deleting request renders its response, so on loopback
// a client normally tears its editor down first and the response's out-of-band
// swap then mounts the new active tab.
type ContainerDeletedFrame struct {
	Type string `json:"type"`
	UUID string `json:"uuid" doc:"the container that no longer exists"`
	Kind string `json:"kind" doc:"the kind the container was: note | buffer | chat | digital-note | ink-live"`
}

// NewContainerDeletedFrame builds the reconciliation broadcast for one container.
func NewContainerDeletedFrame(uuid string, kind domain.ContainerKind) ContainerDeletedFrame {
	return ContainerDeletedFrame{Type: TypeContainerDeleted, UUID: uuid, Kind: string(kind)}
}

// ContainerUpdatedFrame is NEWS: what the container it names is, whole, as it
// now stands — its kind, what it is called, its .meta, which holds what it is
// about, the version its content is stored at and, for a notebook, its facts,
// and whether the session holding it open has content no save has written. It
// names no block and carries none of the container's content. Every workspace
// socket hears it whenever any of those changes, and when the container is
// made.
//
// A holder REPLACES what it has with it, so a key this frame leaves out is a
// key the container's .meta no longer holds, and Edited is the container's
// save state whatever the frame was sent for. A client that shows nothing of
// the uuid does nothing. It is not ordered with any document channel's frames.
//
// Change is what changed about the container, and is how a listener decides
// whether the frame concerns it: a view listing containers refetches on the
// changes it shows. It is never where the container's state is read from.
//
//   - content: an edit in the session holding the container open changed
//     whether a save is owed it. Sent when one comes to be owed and when edits
//     are taken back to what is stored, not for every edit between.
//   - state: the container's content was written, at the version its .meta now
//     carries, or a save it was owed found nothing to write.
//   - meta: its .meta alone was written — it was made or renamed, or what it is
//     about or its facts changed.
//   - location: it was filed or moved.
//
// A save that FAILS sends nothing: the container stays edited, and the server
// logs the reason.
type ContainerUpdatedFrame struct {
	Type    string            `json:"type"`
	UUID    string            `json:"uuid" doc:"the container"`
	Kind    string            `json:"kind" doc:"the container's own noun: note | buffer | chat | digital-note"`
	Name    string            `json:"name" doc:"what the container is called now; empty when it has no name"`
	Meta    map[string]string `json:"meta" doc:"the container's whole .meta, the store's own keys (uuid, version, modified, type) included, as strings"`
	Change  string            `json:"change" doc:"what changed about the container: content | state | meta | location"`
	Edited  bool              `json:"edited" doc:"true while the session holding the container open has content no save has written"`
	Created bool              `json:"created,omitempty" doc:"true on the write that made the container; omitted otherwise"`
}

// NewContainerUpdatedFrame builds the broadcast of what c now is: change is
// what changed about it, edited is whether a save is owed it, and created is
// true when the write it follows made c.
func NewContainerUpdatedFrame(c domain.Container, change domain.ContainerChange, edited, created bool) ContainerUpdatedFrame {
	return ContainerUpdatedFrame{Type: TypeContainerUpdated, UUID: c.UUID(), Kind: string(c.Kind()),
		Name: c.Name(), Meta: maps.Clone(c.Meta().All()), Change: string(change), Edited: edited, Created: created}
}

// SessionUpdatedFrame is NEWS: the session was written, and Parts names which
// parts of it the write changed. It carries none of the session: a listener
// refetches the view it owns when Parts names a part that view shows, and does
// nothing otherwise. Every write of the session is announced, so Parts is empty
// (never null) for a write that changed nothing.
//
//   - tabs: the open tabs, which is active, or what a tab is (its container,
//     mode, name, status or intent).
//   - panels: a panel was shown or hidden.
//   - layout: a panel's width or height changed.
//   - view: what no view shows changed: a tab's scroll position or presenting
//     state, the window's place or size, the open folders, the last settings
//     panel.
type SessionUpdatedFrame struct {
	Type  string   `json:"type"`
	Parts []string `json:"parts" doc:"the parts of the session the write changed: tabs | panels | layout | view; empty when it changed none"`
}

// NewSessionUpdatedFrame builds the broadcast of a session write that changed parts.
func NewSessionUpdatedFrame(parts []domain.SessionPart) SessionUpdatedFrame {
	words := make([]string, 0, len(parts))
	for _, part := range parts {
		words = append(words, string(part))
	}
	return SessionUpdatedFrame{Type: TypeSessionUpdated, Parts: words}
}

// JobsSnapshot is every job the UI can see, in insertion order.
type JobsSnapshot struct {
	Active []domain.JobInfo `json:"active" doc:"jobs a worker is running now; never null"`
	Queued []domain.JobInfo `json:"queued" doc:"jobs waiting for a worker; never null"`
}

// JobsChangedFrame broadcasts the whole job snapshot whenever it changes. Unlike
// an invalidate it carries data, and it is the ONLY way the snapshot reaches a
// client — there is no endpoint to poll — so a workspace socket is sent one the
// moment it connects.
type JobsChangedFrame struct {
	Type string `json:"type"`
	// The snapshot is EMBEDDED, so active/queued sit at the top level of the frame
	// rather than nested under a key.
	JobsSnapshot `doc:"the whole snapshot, not a delta"`
}

// NewJobsChangedFrame builds the jobs broadcast. Either nil list is normalised
// to empty: the consumer reads a length, and a null there is a crash rather than
// "no jobs".
func NewJobsChangedFrame(snapshot JobsSnapshot) JobsChangedFrame {
	if snapshot.Active == nil {
		snapshot.Active = []domain.JobInfo{}
	}
	if snapshot.Queued == nil {
		snapshot.Queued = []domain.JobInfo{}
	}
	return JobsChangedFrame{Type: TypeJobsChanged, JobsSnapshot: snapshot}
}
