package block

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"sieve/sieve/domain"
)

// AnsweredByAttr is the attr of a FOLDED exchange holding the absolute address,
// sieve://{chat}/{uuid}, of the exchange whose answer covers it.
const AnsweredByAttr = "answeredBy"

// DispatchedAtAttr is the attr stamping, RFC 3339, when an exchange was claimed
// for its run, as distinct from when it was asked (createdAt).
const DispatchedAtAttr = "dispatchedAt"

// ShadowChat holds the live state of one open chat: its exchanges, each an
// ai-block, in the order they were asked, and the job protocol run against
// them (the embedded LiveBlocks). The list only grows: AppendExchange is the one
// change it adds to the job protocol.
//
// A chat answers one run at a time. An exchange asked while another is
// DISPATCHED waits PENDING; when the run settles, every exchange waiting goes as
// one batch (TryDispatch), answered under its last.
type ShadowChat struct {
	LiveBlocks
	UUID string
	// saveMu serializes the saves of this chat (WithSaveLock). It is separate from
	// mu so the store I/O of a save never blocks a job writing into an exchange.
	saveMu sync.Mutex
	// migratedOnLoad records that the load-time migration changed the exchanges
	// it was made with. Set by the constructor and never after.
	migratedOnLoad bool
}

// NewShadowChat holds exchanges, in order, as the live state of the chat uuid,
// migrated as every container's blocks are on load (DocumentMigrator), each read
// through its kind's processor in registry. The exchanges given are not written.
func NewShadowChat(uuid string, exchanges []domain.SieveBlock, registry *Registry) *ShadowChat {
	migrated, changed := NewDocumentMigrator(registry, false).Migrate(exchanges, uuid)
	return &ShadowChat{LiveBlocks: LiveBlocks{Blocks: migrated, registry: registry}, UUID: uuid, migratedOnLoad: changed}
}

// MigratedOnLoad reports that the load-time migration changed the chat, which
// then owes the store a save before anything is read from it by id.
func (s *ShadowChat) MigratedOnLoad() bool { return s.migratedOnLoad }

// AppendExchange adds exchange after the last. It refuses a block that is not an
// ai-block, and one whose id the chat already holds.
func (s *ShadowChat) AppendExchange(exchange domain.SieveBlock) error {
	if exchange.Kind != KindAIBlock {
		return fmt.Errorf("chat %s: an exchange is an %s, not a %q", s.UUID, KindAIBlock, exchange.Kind)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if found, _ := s.locate(s.Blocks, exchange.ID); found != nil {
		return fmt.Errorf("chat %s: already holds %q", s.UUID, exchange.ID)
	}
	s.Blocks = append(s.Blocks, exchange)
	return nil
}

// TryDispatch claims the run for the batch that begins at exchange id: id must
// be the earliest PENDING exchange and no exchange of the chat DISPATCHED. Every
// PENDING exchange directly after id joins the batch; all but the last settle
// FOLDED with AnsweredByAttr set to the last's absolute address, and the last
// goes DISPATCHED, stamped DispatchedAtAttr, and is returned as a deep copy. An
// exchange already folded into one the batch folds (the head of a batch whose
// run failed or was reset) is pointed at the last too, so the new batch holds
// every question the old one did. The batch ends at the first exchange that is
// not PENDING, so it never straddles an answered turn. An element of an answer
// is claimed as LiveBlocks claims any block.
func (s *ShadowChat) TryDispatch(id string, deadline time.Time) (domain.SieveBlock, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	start := -1
	for i := range s.Blocks {
		if s.Blocks[i].ID == id {
			start = i
			break
		}
	}
	if start < 0 {
		return s.claim(id, deadline)
	}
	if s.Blocks[start].Status() != BlockStatusPending {
		return domain.SieveBlock{}, false
	}
	for i := range s.Blocks {
		status := s.Blocks[i].Status()
		if status == BlockStatusDispatched || (i < start && status == BlockStatusPending) {
			return domain.SieveBlock{}, false
		}
	}
	end := start
	for end+1 < len(s.Blocks) && s.Blocks[end+1].Status() == BlockStatusPending {
		end++
	}
	last := domain.NewLeafAddress(s.UUID, s.Blocks[end].ID).String()
	folding := map[string]bool{}
	for i := start; i < end; i++ {
		folding[domain.NewLeafAddress(s.UUID, s.Blocks[i].ID).String()] = true
		s.Blocks[i].Attrs["status"] = BlockStatusFolded
		s.Blocks[i].Attrs[AnsweredByAttr] = last
	}
	for i := range s.Blocks {
		if folding[s.Blocks[i].StringAttr(AnsweredByAttr)] {
			s.Blocks[i].Attrs[AnsweredByAttr] = last
		}
	}
	s.Blocks[end].Attrs[DispatchedAtAttr] = time.Now().UTC().Format(time.RFC3339)
	return s.claim(s.Blocks[end].ID, deadline)
}

// NextQueued is the earliest PENDING exchange, when no exchange is DISPATCHED:
// the exchange TryDispatch claims the next run for.
func (s *ShadowChat) NextQueued() (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := ""
	for _, exchange := range s.Blocks {
		switch exchange.Status() {
		case BlockStatusDispatched:
			return "", false
		case BlockStatusPending:
			if next == "" {
				next = exchange.ID
			}
		}
	}
	return next, next != ""
}

// Batch is the exchanges the run of exchange id answers, in chat order
// (ChatView.Batch), read under the lock.
func (s *ShadowChat) Batch(id string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return NewChatView(s.UUID, s.Blocks, s.registry).Batch(id)
}

// ErrNotLastExchange is a retry asked of a chat exchange with a later question
// after it: every later run was given it as it stands.
var ErrNotLastExchange = errors.New("only the last exchange of a chat runs again")

// AdmitRetry reports why the job of block id may not be run again: id names an
// exchange of the chat that is not its last (ErrNotLastExchange), or the last
// exchange when it has an answer, is being answered, or was answered with a
// later question (FOLDED). Only the last exchange whose job ended in error or
// timeout, was stopped, or never ran, is run again; running the last of a batch
// again runs the whole batch, since the batch is read from AnsweredByAttr. A
// block that is not an exchange, an element of an answer, is not the chat's to
// refuse.
func (s *ShadowChat) AdmitRetry(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := -1
	for i := range s.Blocks {
		if s.Blocks[i].ID == id {
			index = i
		}
	}
	if index < 0 {
		return nil
	}
	if index != len(s.Blocks)-1 {
		return fmt.Errorf("chat %s: exchange %q: %w", s.UUID, id, ErrNotLastExchange)
	}
	switch status := s.Blocks[index].Status(); status {
	case BlockStatusError, BlockStatusTimeout, BlockStatusStopped, BlockStatusPending:
		return nil
	case BlockStatusFolded:
		return fmt.Errorf("chat %s: exchange %q was answered with a later question", s.UUID, id)
	default:
		return fmt.Errorf("chat %s: exchange %q has an answer or is being answered (status %s)", s.UUID, id, status)
	}
}

// SnapshotForJob returns, under one lock, a deep copy of the block blockID (an
// exchange, or an element of one) and a ChatView of every exchange, or false if
// the chat holds no such block.
func (s *ShadowChat) SnapshotForJob(blockID string) (domain.SieveBlock, ContainerView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	target, _ := s.locate(s.Blocks, blockID)
	if target == nil {
		return domain.SieveBlock{}, nil, false
	}
	view := NewChatView(s.UUID, make([]domain.SieveBlock, len(s.Blocks)), s.registry)
	for i := range s.Blocks {
		view.Exchanges[i] = s.Blocks[i].Clone()
	}
	return target.Clone(), view, true
}

// WithSaveLock runs fn holding the chat's save lock, so two saves of this chat
// never interleave. fn may take the chat's block lock itself.
func (s *ShadowChat) WithSaveLock(fn func() error) error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	return fn()
}

// NewChatView is the view of the chat uuid holding exchanges, in order, each read
// through its kind's processor in registry.
func NewChatView(uuid string, exchanges []domain.SieveBlock, registry *Registry) ChatView {
	return ChatView{ContainerAddressing: ContainerAddressing{UUID: uuid}, Exchanges: exchanges, registry: registry}
}

// ChatView is an immutable snapshot of a chat, taken when a job is described:
// its exchanges in order. A chat is a conversation: what it orders before an
// exchange is every exchange asked earlier.
type ChatView struct {
	ContainerAddressing
	Exchanges []domain.SieveBlock
	registry  *Registry
}

// Block returns the block the chat holds under id: an exchange, or a block an
// exchange holds, at any depth. An empty id is never found.
func (v ChatView) Block(id string) (domain.SieveBlock, bool) {
	if id == "" {
		return domain.SieveBlock{}, false
	}
	if found, _ := v.registry.Find(v.Exchanges, id); found != nil {
		return *found, true
	}
	return domain.SieveBlock{}, false
}

// holdsExchange reports whether id names one of the chat's exchanges, which are
// its top-level blocks: the only blocks a chat orders.
func (v ChatView) holdsExchange(id string) bool {
	for _, exchange := range v.Exchanges {
		if exchange.ID == id {
			return true
		}
	}
	return false
}

// WholeContext is the empty context: a chat's whole is its thread, which every
// run in it is given apart (ConversationBefore), so nothing asks for the chat as
// one context.
func (v ChatView) WholeContext(BlockFilter) AIContext { return AIContext{} }

// ConversationBefore returns the ids of every exchange asked before id's batch
// (Batch), oldest first, and true. An id the chat does not hold as an exchange
// has none before it.
func (v ChatView) ConversationBefore(id string) ([]string, bool) {
	batch := v.Batch(id)
	if len(batch) == 0 {
		return nil, true
	}
	var earlier []string
	for _, exchange := range v.Exchanges {
		if exchange.ID == batch[0] {
			break
		}
		earlier = append(earlier, exchange.ID)
	}
	return earlier, true
}

// Batch is the exchanges one run answers when it answers id: every exchange
// whose AnsweredByAttr is id's address, in chat order, then id. An exchange
// nothing was folded into is a batch of one; an id the chat does not hold as an
// exchange is none.
func (v ChatView) Batch(id string) []string {
	if !v.holdsExchange(id) {
		return nil
	}
	address := v.AddressOf(id).String()
	var batch []string
	for _, exchange := range v.Exchanges {
		if exchange.ID != id && exchange.StringAttr(AnsweredByAttr) == address {
			batch = append(batch, exchange.ID)
		}
	}
	return append(batch, id)
}

// Turn is the batch answered by id's run as one context (MergeContexts): its
// addresses are every question's, its content the questions in order and then
// the one answer. seen is threaded as BuildContextForID threads it.
func (v ChatView) Turn(id string, seen map[string]bool) AIContext {
	var ctxs []AIContext
	for _, member := range v.Batch(id) {
		ctxs = append(ctxs, v.registry.BuildContextForID(member, v, seen, nil))
	}
	return MergeContexts(ctxs)
}

// Answered is the text of each turn that has its answer (an exchange
// BlockStatusComplete, with any folded into it), oldest first, as the chat
// task's thread shows a turn (Turn): the questions asked and the answer given,
// with no address. A turn whose context says nothing is left out.
func (v ChatView) Answered() []string {
	var turns []string
	seen := map[string]bool{}
	for _, exchange := range v.Exchanges {
		if exchange.Status() != BlockStatusComplete {
			continue
		}
		ctx := v.Turn(exchange.ID, seen)
		if !ctx.Speaks() {
			continue
		}
		ctx.Addresses = nil
		turns = append(turns, ctx.String())
	}
	return turns
}
