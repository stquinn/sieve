package requesthandlers

import (
	"errors"
	"sync"

	"sieve/logger"
	"sieve/sieve/domain"
	"sieve/sieve/ink"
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

// ContainerSource answers the container a uuid names, in the library open now.
// sieve.ServiceProvider implements it.
type ContainerSource interface {
	Container(uuid string) (domain.Container, error)
}

// The ports WorkspaceBroadcast is handed for. An optional one is found by a type
// assertion where it is read, which a method that drifts fails in silence.
var (
	_ services.ContainerEvents = (*WorkspaceBroadcast)(nil)
	_ ink.Invalidator          = (*WorkspaceBroadcast)(nil)
)

// WorkspaceBroadcast is the push side of the workspace wire: a frame handed to
// it reaches EVERY connected workspace socket, which is what a UI-wide signal
// like "this container was saved" means. It is deliberately not the reply side — a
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
	// containers is read whenever a container-updated frame is composed; nil
	// composes none.
	containers ContainerSource
	// requests asks one of these sockets' clients for something and waits for its answer.
	requests *WorkspaceRequests

	savedMu sync.Mutex
	// saved is the newest version of each container a container-saved has been
	// sent for.
	saved map[string]int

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
	b := &WorkspaceBroadcast{jobs: jobs, containers: containers, conns: make(map[*wsConn]uint64), saved: make(map[string]int)}
	b.requests = newWorkspaceRequests(b)
	return b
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

// InkChanged satisfies ink.Invalidator: what Settings → Ink and the sidebar's
// Notebooks and Diary items show of the link, its session, what a tablet offers,
// a sync's progress or the Live view is stale.
func (b *WorkspaceBroadcast) InkChanged() {
	b.Invalidate(protocol.TopicInk)
}

// SessionChanged satisfies ink.Invalidator: the session's tabs changed.
func (b *WorkspaceBroadcast) SessionChanged() {
	b.Invalidate(protocol.TopicSession)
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
// services.ContainerEvents and ink.Invalidator.
func (b *WorkspaceBroadcast) ContainerDeleted(uuid string, kind domain.ContainerKind) {
	b.Send(protocol.NewContainerDeletedFrame(uuid, kind))
}

// ContainerSaved tells every workspace socket that the content of container
// uuid, of kind, reached disk at version — see protocol.ContainerSavedFrame. It
// satisfies services.ContainerEvents. A version is sent once and in order: a
// version no newer than one already sent for uuid sends nothing. Version 0, a
// container that keeps no version, is always sent.
func (b *WorkspaceBroadcast) ContainerSaved(uuid string, kind domain.ContainerKind, version int) {
	if version > 0 {
		b.savedMu.Lock()
		sent := b.saved[uuid]
		if version > sent {
			b.saved[uuid] = version
		}
		b.savedMu.Unlock()
		if version <= sent {
			return
		}
	}
	b.Send(protocol.NewContainerSavedFrame(uuid, kind, version))
}

// ContainerUpdated tells every workspace socket what container uuid now is, read
// from the store — see protocol.ContainerUpdatedFrame; created is true on the
// write that made it. A uuid that names no stored container sends nothing. It
// satisfies services.ContainerEvents.
func (b *WorkspaceBroadcast) ContainerUpdated(uuid string, created bool) {
	if b.containers == nil {
		return
	}
	c, err := b.containers.Container(uuid)
	if err != nil {
		if !errors.Is(err, domain.ErrNotContainer) {
			logger.Warn("workspace: container-updated not sent", "uuid", uuid, "err", err.Error())
		}
		return
	}
	b.Send(protocol.NewContainerUpdatedFrame(c, created))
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
