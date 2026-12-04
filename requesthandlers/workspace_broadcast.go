package requesthandlers

import (
	"errors"
	"sync"

	"sieve/logger"
	"sieve/sieve/command"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/ink"
	"sieve/sieve/protocol"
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

// ownAttrs is a container that holds facts of itself apart from its blocks: a
// notebook.
type ownAttrs interface {
	Facts() map[string]interface{}
}

// The ports WorkspaceBroadcast is handed for. An optional one is found by a type
// assertion where it is read, which a method that drifts fails in silence.
var (
	_ editor.ContainerSavedNotifier  = (*WorkspaceBroadcast)(nil)
	_ editor.ContainerUpdateListener = (*WorkspaceBroadcast)(nil)
	_ editor.ChatListener            = (*WorkspaceBroadcast)(nil)
	_ ink.Invalidator                = (*WorkspaceBroadcast)(nil)
	_ command.NotesInvalidator       = (*WorkspaceBroadcast)(nil)
)

// WorkspaceBroadcast is the push side of the workspace wire: a frame handed to
// it reaches EVERY connected workspace socket, which is what a UI-wide signal
// like "the notes changed" means. It is deliberately not the reply side — a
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

// NotesChanged satisfies command.NotesInvalidator, the port the filing family
// drives. That port is topic-free because command/ cannot import protocol/ (the
// edge runs protocol → block → ai → command), so the topic is chosen here.
func (b *WorkspaceBroadcast) NotesChanged() {
	b.Invalidate(protocol.TopicNotes)
}

// InkChanged satisfies ink.Invalidator: what Settings → Ink and the sidebar's Ink
// section show is stale.
func (b *WorkspaceBroadcast) InkChanged() {
	b.Invalidate(protocol.TopicInk)
}

// ChatsChanged tells every workspace socket that the set of chats, or a chat's
// name, changed: what the sidebar's Chats item shows is stale. It satisfies
// editor.ChatListener.
func (b *WorkspaceBroadcast) ChatsChanged() {
	b.Invalidate(protocol.TopicChats)
}

// ChatAsked satisfies editor.ChatListener: the Chats item lists chats newest
// first, each with the time it was last asked, so it is stale.
func (b *WorkspaceBroadcast) ChatAsked(string) {
	b.Invalidate(protocol.TopicChats)
}

// SessionChanged satisfies ink.Invalidator and editor.ChatListener: the
// session's tabs, or what the Meta panel shows of the active one, changed.
func (b *WorkspaceBroadcast) SessionChanged() {
	b.Invalidate(protocol.TopicSession)
}

// ContainerDeleted tells every workspace socket that a container is gone —
// see protocol.ContainerDeletedFrame for the reconciliation contract and the
// CONTAINER-not-"document" naming rationale.
func (b *WorkspaceBroadcast) ContainerDeleted(uuid string) {
	b.Send(protocol.NewContainerDeletedFrame(uuid))
}

// ContainerSaved tells every workspace socket that a container's content
// reached disk — see protocol.ContainerSavedFrame for why a save is a
// workspace-wide fact rather than a reply on the document wire. It satisfies
// editor.ContainerSavedNotifier, which is how EditorService's save chokepoint
// reaches this fan-out without naming it.
func (b *WorkspaceBroadcast) ContainerSaved(uuid string, version int) {
	b.Send(protocol.NewContainerSavedFrame(uuid, version))
}

// ContainerUpdated tells every workspace socket what container uuid now is, read
// from the store — see protocol.ContainerUpdatedFrame. A uuid that names no
// stored container sends nothing. It satisfies editor.ContainerUpdateListener
// and ink.Invalidator, and is what every writer that changes a container's kind,
// name, summary or own attrs calls.
func (b *WorkspaceBroadcast) ContainerUpdated(uuid string) {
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
	var attrs map[string]interface{}
	if own, ok := c.(ownAttrs); ok {
		attrs = own.Facts()
	}
	b.Send(protocol.NewContainerUpdatedFrame(c, attrs))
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
