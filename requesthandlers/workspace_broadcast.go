package requesthandlers

import (
	"errors"
	"sync"

	"sieve/logger"
	"sieve/sieve/domain"
	"sieve/sieve/notebook"
	"sieve/sieve/protocol"
	"sieve/sieve/services"
	"sieve/store"
)

// JobsSource is the live job state a jobs-changed frame carries. It is an
// interface here rather than the tracker itself because services/ sits BELOW
// protocol/ in the import DAG and so cannot build the frame: the tracker keeps
// the state, and this package — which may name both — composes it.
type JobsSource interface {
	Active() []domain.JobInfo
	Queued() []domain.JobInfo
}

// ContainerSource answers the container a uuid names, in the library open now,
// and whether a save is owed it. sieve.ServiceProvider implements it.
type ContainerSource interface {
	Container(uuid string) (domain.Container, error)
	// OwesSave reports whether the session holding container uuid open has
	// content no save has written; false when nothing holds it open.
	OwesSave(uuid string) bool
	// Owing is the uuid of every container OwesSave is true of.
	Owing() []string
}

// The ports WorkspaceBroadcast is handed for. An optional one is found by a type
// assertion where it is read, which a method that drifts fails in silence.
var (
	_ services.ContainerEvents = (*WorkspaceBroadcast)(nil)
	_ notebook.Invalidator     = (*WorkspaceBroadcast)(nil)
)

// WorkspaceBroadcast is the push side of the workspace wire: a frame handed to
// it reaches EVERY connected workspace socket, which is what a UI-wide signal
// like "this container changed" means. It is deliberately not the reply side — a
// correlated reply is requester-affine and goes back through WsHandler.replyTo.
//
// It keeps its own set of connections rather than reading WsHandler's channels
// map, because that map answers a different question: which SINGLE socket
// currently owns the workspace channel (replyTo's fallback when the requester
// has gone). Folding a fan-out into that single-owner slot is what would break
// requester affinity.
type WorkspaceBroadcast struct {
	// jobs is read whenever a jobs-changed frame is composed. Set once at
	// construction by the composition root; a nil jobs (e.g. in a test that
	// never wires one) simply composes an empty snapshot.
	jobs JobsSource
	// containersMu guards containers, which is read whenever a container-updated
	// frame is composed; nil composes none.
	containersMu sync.RWMutex
	containers   ContainerSource
	// requests asks one of these sockets' clients for something and waits for its answer.
	requests *WorkspaceRequests

	// updatedMu is held while a container-updated frame is composed and sent.
	updatedMu sync.Mutex

	mu sync.RWMutex
	// conns is every connected socket and the order it joined in, from 1.
	conns  map[*wsConn]uint64
	joined uint64
}

// NewWorkspaceBroadcast returns an empty fan-out wired to jobs (nil is valid —
// jobsFrame composes an empty snapshot) and to containers (nil is valid —
// ContainerUpdated sends nothing). One instance is shared by the whole
// app: the WS handler fills it as sockets connect, and everything with news to
// push holds it. jobs is a constructor parameter, not a post-construction
// setter, because it is read from socket goroutines (jobsFrame on connect,
// PushJobs on every transition) and the composition root sets it exactly once,
// before any socket can dial in — a mutable exported field would let a caller
// reassign it after sockets are already reading it.
func NewWorkspaceBroadcast(jobs JobsSource, containers ContainerSource) *WorkspaceBroadcast {
	b := &WorkspaceBroadcast{jobs: jobs, containers: containers, conns: make(map[*wsConn]uint64)}
	b.requests = newWorkspaceRequests(b)
	return b
}

// SetContainers makes containers what a container-updated frame is read from
// from now on: the library open now. nil composes none.
func (b *WorkspaceBroadcast) SetContainers(containers ContainerSource) {
	b.containersMu.Lock()
	b.containers = containers
	b.containersMu.Unlock()
}

// openContainers is what a container-updated frame is read from now; nil when nothing is.
func (b *WorkspaceBroadcast) openContainers() ContainerSource {
	b.containersMu.RLock()
	defer b.containersMu.RUnlock()
	return b.containers
}

// Requests is the asking side of the workspace wire, over these sockets.
func (b *WorkspaceBroadcast) Requests() *WorkspaceRequests { return b.requests }

// join adds a freshly connected workspace socket to the fan-out.
func (b *WorkspaceBroadcast) join(c *wsConn) {
	b.mu.Lock()
	b.joined++
	b.conns[c] = b.joined
	b.mu.Unlock()
}

// leave removes a dead workspace socket, and fails every request waiting on its
// answer. Unlike the channels map there is no ownership question here: every
// live socket is a member, so a departure is unconditional.
func (b *WorkspaceBroadcast) leave(c *wsConn) {
	b.mu.Lock()
	delete(b.conns, c)
	b.mu.Unlock()
	b.requests.left(c)
}

// newest is the socket that joined last of those still connected; nil when none is.
func (b *WorkspaceBroadcast) newest() *wsConn {
	b.mu.RLock()
	defer b.mu.RUnlock()
	var newest *wsConn
	var at uint64
	for c, joined := range b.conns {
		if joined > at {
			newest, at = c, joined
		}
	}
	return newest
}

// size reports the current fan-out membership. It exists so a test can pin
// that leave() actually removes a departed socket rather than assuming it
// from the survivors alone still receiving broadcasts.
func (b *WorkspaceBroadcast) size() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.conns)
}

// Send writes frame to every connected workspace socket. The membership is
// copied under the lock and the writes happen outside it: each write takes that
// connection's own writer mutex, and holding the registry lock across a blocking
// socket write would queue every other broadcast behind the slowest client.
func (b *WorkspaceBroadcast) Send(frame interface{}) {
	b.mu.RLock()
	conns := make([]*wsConn, 0, len(b.conns))
	for c := range b.conns {
		conns = append(conns, c)
	}
	b.mu.RUnlock()

	for _, c := range conns {
		c.write(frame)
	}
}

// Invalidate tells every workspace socket that a topic's views are stale. The
// frame carries no data: the client refetches the affected view over HTTP, so
// hypermedia stays hypermedia and only the signalling rides this wire.
func (b *WorkspaceBroadcast) Invalidate(topic protocol.Topic) {
	b.Send(protocol.NewInvalidateFrame(topic))
}

// invalidator is Invalidate of topic, as a handler is handed it.
func (b *WorkspaceBroadcast) invalidator(topic protocol.Topic) func() {
	return func() { b.Invalidate(topic) }
}

// InkChanged satisfies notebook.Invalidator: what Settings → Ink and the sidebar's
// Notebooks and Diary items show of the link, its session, what a tablet offers,
// a sync's progress or the Live view is stale.
func (b *WorkspaceBroadcast) InkChanged() {
	b.Invalidate(protocol.TopicInk)
}

// SessionChanged satisfies services.StateEvents: every write of the session is
// a session-updated frame naming the parts it changed, and one that showed or
// hid the prompts panel is the prompts topic too, so the panel refetches what it
// shows.
func (b *WorkspaceBroadcast) SessionChanged(before, after domain.Session) {
	b.Send(protocol.NewSessionUpdatedFrame(before.Changes(after)))
	if before.ShowPrompts != after.ShowPrompts {
		b.Invalidate(protocol.TopicPrompts)
	}
}

// PromptsChanged satisfies ai.PromptEvents: an addendum written or removed is
// the prompts topic.
func (b *WorkspaceBroadcast) PromptsChanged() {
	b.Invalidate(protocol.TopicPrompts)
}

// SettingsChanged satisfies services.StateEvents: every write of the settings
// is the settings topic.
func (b *WorkspaceBroadcast) SettingsChanged(_, _ domain.Settings) {
	b.Invalidate(protocol.TopicSettings)
}

// LibraryChanged tells every workspace socket what of changes, read off the
// disk by the store, is no container's write: a folder changed is the folders
// topic, a container's assets changed the assets topic, each sent once.
func (b *WorkspaceBroadcast) LibraryChanged(changes []store.Change) {
	topics := map[store.ChangedPart]protocol.Topic{store.ChangedFolder: protocol.TopicFolders, store.ChangedAsset: protocol.TopicAssets}
	sent := map[protocol.Topic]bool{}
	for _, change := range changes {
		if topic, ok := topics[change.Part]; ok && !sent[topic] {
			sent[topic] = true
			b.Invalidate(topic)
		}
	}
}

// ContainerDeleted tells every workspace socket that container uuid, of kind,
// is gone — see protocol.ContainerDeletedFrame. It satisfies
// services.ContainerEvents and notebook.Invalidator.
func (b *WorkspaceBroadcast) ContainerDeleted(uuid string, kind domain.ContainerKind) {
	b.Send(protocol.NewContainerDeletedFrame(uuid, kind))
}

// ContainerUpdated tells every workspace socket what container uuid now is —
// see protocol.ContainerUpdatedFrame: read from the store, with whether a save
// is owed it read from the session holding it open; change is what changed about
// it and created is true on the write that made it. A uuid that names no stored
// container sends nothing. It satisfies services.ContainerEvents.
//
// One frame is composed and sent at a time, so of two frames for a container
// the one sent last says what it is now.
func (b *WorkspaceBroadcast) ContainerUpdated(uuid string, change domain.ContainerChange, created bool) {
	b.updatedMu.Lock()
	defer b.updatedMu.Unlock()
	if frame, ok := b.updatedFrame(uuid, change, created); ok {
		b.Send(frame)
	}
}

// updatedFrame composes the container-updated frame for uuid; false when uuid
// names no stored container, or nothing reads containers.
func (b *WorkspaceBroadcast) updatedFrame(uuid string, change domain.ContainerChange, created bool) (protocol.ContainerUpdatedFrame, bool) {
	containers := b.openContainers()
	if containers == nil {
		return protocol.ContainerUpdatedFrame{}, false
	}
	c, err := containers.Container(uuid)
	if err != nil {
		if !errors.Is(err, domain.ErrNotContainer) {
			logger.Warn("workspace: container-updated not sent", "uuid", uuid, "err", err.Error())
		}
		return protocol.ContainerUpdatedFrame{}, false
	}
	return protocol.NewContainerUpdatedFrame(c, change, containers.OwesSave(uuid), created), true
}

// tellEdited writes a container-updated frame for every container a save is
// owed now: what a socket that has just connected is told, since it heard none
// of the frames that said so. The frames are written as they are composed, in
// turn with ContainerUpdated, so none of them follows a newer frame for its
// container.
func (b *WorkspaceBroadcast) tellEdited(write func(v any)) {
	containers := b.openContainers()
	if containers == nil {
		return
	}
	b.updatedMu.Lock()
	defer b.updatedMu.Unlock()
	for _, uuid := range containers.Owing() {
		if frame, ok := b.updatedFrame(uuid, domain.ChangeContent, false); ok {
			write(frame)
		}
	}
}

// jobsFrame composes the current snapshot. It is the ONE composition, so the
// frame a socket is handed on connect and the frame a transition broadcasts can
// never describe the job set differently.
func (b *WorkspaceBroadcast) jobsFrame() protocol.JobsChangedFrame {
	var snapshot protocol.JobsSnapshot
	if b.jobs != nil {
		snapshot = protocol.JobsSnapshot{Active: b.jobs.Active(), Queued: b.jobs.Queued()}
	}
	return protocol.NewJobsChangedFrame(snapshot)
}

// PushJobs broadcasts the whole job snapshot. It is what JobTracker notifies on
// every transition.
func (b *WorkspaceBroadcast) PushJobs() {
	b.Send(b.jobsFrame())
}
