package services

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"sieve/ident"
	"sieve/logger"
	"sieve/sieve/domain"
	"sieve/store"
)

// ChatFormat is what a chat needs of the format its content file is written in.
// block.ChatCodec implements it.
type ChatFormat interface {
	// Encode writes exchanges, in order, as a chat's content file. An exchange
	// that is not an ai-block is refused.
	Encode(exchanges []domain.SieveBlock) ([]byte, error)

	// Decode reads a chat's content file into its exchanges, in order. A body
	// that does not open `kind: chat` is refused.
	Decode(body []byte) ([]domain.SieveBlock, error)

	// Texts is the searchable text of each of exchanges: one per exchange that
	// bears any, in order, read through the exchange's own reading of its text.
	Texts(exchanges []domain.SieveBlock) []domain.BlockText
}

// ChatHolder holds chats open and writes them as they change.
// editor.EditorService implements it.
type ChatHolder interface {
	// Close gives up the hold on chat uuid, writing what the hold owes it first.
	Close(uuid string)
}

// ChatNamingListener hears what a write to a chat means for who names it.
// editor.ChatNamer implements it.
type ChatNamingListener interface {
	// NamingHandedBack is chat uuid renamed blank: no name is given by hand, and
	// the chat counts as never described.
	NamingHandedBack(uuid string)
}

// ChatService owns every store.TypeChat storable: it is to a domain.Chat what
// NotebookService is to a domain.Notebook. Every chat lives in
// domain.Chats, in a directory of its own that holds its files. It is their one
// writer, and tells its ContainerEvents of each write: a Save as saved, and as
// updated too when the chat is called something else after it; a .meta write
// and a create as updated; a delete as deleted.
type ChatService struct {
	store  store.Store
	format ChatFormat
	events ContainerEvents
	holder ChatHolder
	naming ChatNamingListener
	// writes is held while Save or editMeta reads a chat's stored .meta and writes
	// it.
	writes sync.Mutex
}

// NewChatService prepares the Chats category and builds the service.
func NewChatService(st store.Store, format ChatFormat) (*ChatService, error) {
	if err := st.PrepareCategory(domain.Chats); err != nil {
		return nil, err
	}
	return &ChatService{store: st, format: format, events: silentEvents{}, holder: noHolder{}, naming: noNaming{}}, nil
}

// SetHolder registers who holds chats open, closed on a chat before it is
// deleted; nil is no one. It must be called before the service is shared: the
// field is read without a lock.
func (s *ChatService) SetHolder(holder ChatHolder) {
	if holder == nil {
		holder = noHolder{}
	}
	s.holder = holder
}

// SetNamingListener registers who hears a chat's naming handed back; nil is no
// one. It must be called before the service is shared: the field is read without
// a lock.
func (s *ChatService) SetNamingListener(naming ChatNamingListener) {
	if naming == nil {
		naming = noNaming{}
	}
	s.naming = naming
}

// SetEvents registers who hears each write; nil hears nothing. It must be called
// before the service is shared: the field is read without a lock.
func (s *ChatService) SetEvents(events ContainerEvents) {
	if events == nil {
		events = silentEvents{}
	}
	s.events = events
}

// Create makes a new chat with no exchanges. A title, trimmed, is a name given by
// hand, as Rename gives one; "" leaves the chat to be called by its first
// question until it is described. Its uuid is minted here and names its
// directory.
func (s *ChatService) Create(title string) (*domain.Chat, error) {
	id := ident.New()
	body, err := s.format.Encode(nil)
	if err != nil {
		return nil, fmt.Errorf("chat: create: %w", err)
	}
	meta := map[string]string{"uuid": id}
	if title = strings.TrimSpace(title); title != "" {
		meta["display_name"], meta[domain.MetaKeyNamedBy] = title, domain.MetaNamedByHand
	}
	ms, err := s.store.CreateTyped(domain.Chats, id, store.TypeChat, meta, body)
	if err != nil {
		return nil, fmt.Errorf("chat: create: %w", err)
	}
	chat, err := s.open(ms)
	if err != nil {
		return nil, err
	}
	s.events.ContainerUpdated(id, domain.ChangeMeta, true)
	return chat, nil
}

// Load returns the chat named by uuid. A uuid naming no chat is
// domain.ErrNotChat; a chat whose body will not parse is a different error, so a
// broken file never reads as a missing one.
func (s *ChatService) Load(uuid string) (*domain.Chat, error) {
	ms, err := s.stored(uuid)
	if err != nil {
		return nil, err
	}
	return s.open(ms)
}

// List is every chat, in no order. A chat whose body will not parse is left out.
func (s *ChatService) List() ([]*domain.Chat, error) {
	listed, err := s.listed()
	if err != nil {
		return nil, fmt.Errorf("chat: list: %w", err)
	}
	var out []*domain.Chat
	for _, ms := range listed {
		chat, err := s.open(ms)
		if err != nil {
			logger.Warn("chat: a chat that will not parse is not listed", "uuid", ms.Key(), "err", err)
			continue
		}
		out = append(out, chat)
	}
	return out, nil
}

// Recent is every chat by its .meta, most recently modified first; a chat with
// no modified time is last, and a tie falls to the greater uuid, minted later.
// A chat's body is opened only when it has no title in its .meta, since its
// name is then the opening words of its first exchange, and such a chat whose
// body will not parse is left out. Its exchanges are otherwise not read.
func (s *ChatService) Recent() ([]*domain.Chat, error) {
	listed, err := s.listed()
	if err != nil {
		return nil, fmt.Errorf("chat: recent: %w", err)
	}
	var out []*domain.Chat
	for _, ms := range listed {
		chat, err := s.named(ms)
		if err != nil {
			logger.Warn("chat: a chat that will not parse is not listed", "uuid", ms.Key(), "err", err)
			continue
		}
		out = append(out, chat)
	}
	slices.SortStableFunc(out, func(a, b *domain.Chat) int {
		if c := b.Modified().Compare(a.Modified()); c != 0 {
			return c
		}
		return strings.Compare(b.UUID(), a.UUID())
	})
	return out, nil
}

// listed is the storable of every chat the store holds, in no order: the one
// scan of domain.Chats that List, Recent and Search read.
func (s *ChatService) listed() ([]store.MetaStorable, error) {
	items, err := s.store.List(domain.Chats, "")
	if err != nil {
		return nil, err
	}
	var out []store.MetaStorable
	for _, item := range items {
		if ms, ok := item.(store.MetaStorable); ok && ms.Type() == store.TypeChat {
			out = append(out, ms)
		}
	}
	return out, nil
}

// named is the chat ms holds, read far enough to answer its name: from its
// .meta alone when that gives a title, and with its exchanges parsed when it
// does not.
func (s *ChatService) named(ms store.MetaStorable) (*domain.Chat, error) {
	if chat := domain.NewChat(ms, nil); chat.Title() != "" {
		return chat, nil
	}
	return s.open(ms)
}

// stored is the storable of chat uuid as the store holds it now; a uuid naming
// no chat is domain.ErrNotChat.
func (s *ChatService) stored(uuid string) (store.MetaStorable, error) {
	storable, err := s.store.LoadByUUID(uuid)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", domain.ErrNotChat, uuid, err)
	}
	ms, ok := storable.(store.MetaStorable)
	if !ok || ms.Type() != store.TypeChat {
		return nil, fmt.Errorf("%w: %s", domain.ErrNotChat, uuid)
	}
	return ms, nil
}

// Save writes c's exchanges and bumps the version, which is the optimistic lock
// alone: domain.Chats keeps no history, so no snapshot is written. The .meta
// written is the chat's .meta as stored now, so what a .meta verb wrote after c
// was loaded is kept, and c's own .meta gives only the version it was loaded at.
// It returns the new chat; c is stale. store.ErrStaleStorable is surfaced.
// Nothing is written when an exchange is refused by the format.
func (s *ChatService) Save(c *domain.Chat) (*domain.Chat, error) {
	chat, saved, renamed, err := s.save(c)
	if err != nil {
		return nil, err
	}
	if saved {
		s.events.ContainerUpdated(chat.UUID(), domain.ChangeState, false)
	}
	if renamed {
		s.events.ContainerUpdated(chat.UUID(), domain.ChangeMeta, false)
	}
	return chat, nil
}

// save is Save without telling anyone: saved is the content written, renamed
// the chat called something else after it.
func (s *ChatService) save(c *domain.Chat) (chat *domain.Chat, saved, renamed bool, err error) {
	body, err := s.format.Encode(c.Exchanges())
	if err != nil {
		return nil, false, false, fmt.Errorf("chat %s: save: %w", c.UUID(), err)
	}
	s.writes.Lock()
	defer s.writes.Unlock()
	ms := c.Storable()
	was, calledBefore := storedContainer{}.version(ms), ""
	if stored, err := s.stored(c.UUID()); err == nil {
		if before, err := s.open(stored); err == nil {
			calledBefore = before.Name()
		}
		meta := maps.Clone(stored.Meta())
		meta["version"] = ms.Meta()["version"]
		ms.SetMeta(meta)
	}
	ms.SetBody(body)
	written, err := s.store.Save(ms)
	if err != nil {
		return nil, false, false, fmt.Errorf("chat %s: save: %w", c.UUID(), err)
	}
	writtenMS, ok := written.(store.MetaStorable)
	if !ok {
		return nil, false, false, fmt.Errorf("chat %s: save: not MetaStorable", c.UUID())
	}
	if chat, err = s.open(writtenMS); err != nil {
		return nil, false, false, err
	}
	return chat, chat.Version() != was, chat.Name() != calledBefore, nil
}

// editMeta applies edit to the .meta of chat uuid as it is stored now and writes
// the .meta alone: the exchanges are not encoded, the version does not move and
// no snapshot is written. Save and editMeta run one at a time and each starts
// from the stored .meta, so neither loses what the other wrote. edit must not
// set the keys the store writes. Every .meta verb is built on it. It returns the
// chat as stored after the write; a uuid naming no chat is domain.ErrNotChat. It
// is told as updated.
func (s *ChatService) editMeta(uuid string, edit func(domain.DocumentMeta)) (*domain.Chat, error) {
	s.writes.Lock()
	defer s.writes.Unlock()
	ms, err := s.stored(uuid)
	if err != nil {
		return nil, err
	}
	meta := maps.Clone(ms.Meta())
	edit(domain.NewDocumentMeta(meta, func(map[string]string) {}))
	ms.SetMeta(meta)
	saved, err := s.store.SaveMeta(ms)
	if err != nil {
		return nil, fmt.Errorf("chat %s: save meta: %w", uuid, err)
	}
	chat, err := s.open(saved)
	if err != nil {
		return nil, err
	}
	s.events.ContainerUpdated(uuid, domain.ChangeMeta, false)
	return chat, nil
}

// Describe keeps d as the description of chat uuid as it stood with answered
// exchanges answered, in its .meta alone, as editMeta writes: its name, unless a
// person named it, its summary, its keywords and its categories. It returns the
// chat as stored after the write.
func (s *ChatService) Describe(uuid string, d domain.NoteMetadata, answered int) (*domain.Chat, error) {
	return s.editMeta(uuid, func(m domain.DocumentMeta) {
		d.WriteTo(m, m.All()[domain.MetaKeyNamedBy] == domain.MetaNamedByHand, uint64(max(answered, 0)))
	})
}

// Rename gives chat uuid name, trimmed, by hand, in its .meta alone, as editMeta
// writes: a description then keeps it and describes the rest. A blank name hands
// naming back: the chat is called by the opening words of its first question and
// counts as never described, so it is described when next due, and its
// ChatNamingListener is told. It returns the chat as stored after the write.
func (s *ChatService) Rename(uuid, name string) (*domain.Chat, error) {
	name = strings.TrimSpace(name)
	chat, err := s.editMeta(uuid, func(m domain.DocumentMeta) {
		m.SetDisplayName(name)
		all := m.All()
		if name != "" {
			all[domain.MetaKeyNamedBy] = domain.MetaNamedByHand
			return
		}
		delete(all, domain.MetaKeyNamedBy)
		delete(all, domain.MetaKeyDescribed)
	})
	if err != nil {
		return nil, err
	}
	if name == "" {
		s.naming.NamingHandedBack(uuid)
	}
	return chat, nil
}

// Delete removes chat uuid's directory and every file in it. Its ChatHolder
// closes its hold on the chat first, so what the hold owes is written before the
// chat goes. A uuid naming no chat is domain.ErrNotChat, and nothing is closed.
func (s *ChatService) Delete(uuid string) error {
	if _, err := s.stored(uuid); err != nil {
		return err
	}
	s.holder.Close(uuid)
	s.writes.Lock()
	ms, err := s.stored(uuid)
	if err == nil {
		err = s.store.Delete(ms)
	}
	s.writes.Unlock()
	if err != nil {
		return err
	}
	s.events.ContainerDeleted(uuid, domain.ChatKind)
	return nil
}

// SaveAsset keeps data as a file beside the chat, replacing any file of the same
// key. The chat's version does not move.
func (s *ChatService) SaveAsset(c *domain.Chat, assetKey string, data []byte) (store.AssetStorable, error) {
	return store.OwnedAssets{Store: s.store}.Save(c.Storable(), assetKey, data)
}

// LoadAsset reads a file the chat keeps.
func (s *ChatService) LoadAsset(c *domain.Chat, assetKey string) (store.AssetStorable, error) {
	return s.store.LoadAsset(c.Storable().Category(), c.UUID(), assetKey)
}

// DeleteAsset removes a file the chat keeps. c's Assets list is stale
// afterwards; Load again to read it.
func (s *ChatService) DeleteAsset(c *domain.Chat, assetKey string) error {
	return s.store.DeleteAsset(c.Storable().Category(), c.UUID(), assetKey)
}

// Search answers a search over every chat, in no order of its own: the caller
// ranks. A chat is matched on its name (domain.Chat.Name), its summary, its
// keywords and categories as its tags, and its content; it is durable and has
// no folder, so none is offered when c gives a folder.
//
// Its name, summary, tags and modified time are read from its .meta. Its body
// is opened only when c asks for content and has terms, or when the chat has no
// title in its .meta and its name is the opening words of its first exchange. A
// chat whose body is opened and will not parse is not a hit.
//
// A chat's content is the text of its exchanges as each reads it
// (ChatFormat.Texts), one value per exchange, never the stored file: no YAML
// key or attr is matched. A content hit's At is the leaf address of the first
// exchange whose text holds the terms, and its Detail is cut from that text.
func (s *ChatService) Search(c domain.SearchCriteria) ([]domain.Candidate, error) {
	if !c.Includes(string(domain.ChatKind), true) || !c.InFolder("") {
		return nil, nil
	}
	listed, err := s.listed()
	if err != nil {
		return nil, fmt.Errorf("chat: search: %w", err)
	}
	content := c.Fields.Has(domain.SearchContent) && strings.TrimSpace(c.Terms) != ""
	var out []domain.Candidate
	for _, ms := range listed {
		read := s.named
		if content {
			read = s.open
		}
		chat, err := read(ms)
		if err != nil {
			logger.Warn("chat: a chat that will not parse is not searched", "uuid", ms.Key(), "err", err)
			continue
		}
		d, _ := chat.Description()
		summary := strings.TrimSpace(d.Summary)
		tags := append(append([]string(nil), d.Keywords...), d.Categories...)
		faces := map[domain.SearchField][]string{domain.SearchName: {chat.Name()}, domain.SearchSummary: {summary}, domain.SearchTags: tags}
		var texts []domain.BlockText
		if content {
			texts = s.format.Texts(chat.Exchanges())
			for _, text := range texts {
				faces[domain.SearchContent] = append(faces[domain.SearchContent], text.Text)
			}
		}
		matched, ok := c.Match(faces)
		if !ok {
			continue
		}
		candidate := domain.Candidate{
			URI:     domain.NewContainerAddress(chat.UUID()).String(),
			Title:   chat.Name(),
			Kind:    string(domain.ChatKind),
			Summary: summary,
			Tags:    tags,
			Matched: matched,
		}
		if text, ok := c.FirstHolding(texts); ok && matched.Has(domain.SearchContent) {
			candidate.Detail = c.Snippet(text.Text)
			candidate.At = domain.NewLeafAddress(chat.UUID(), text.Block).String()
		}
		if t := chat.Modified(); !t.IsZero() {
			candidate.Modified = t.Format(time.RFC3339)
		}
		out = append(out, candidate)
	}
	return out, nil
}

// open reads the exchanges out of a type: chat storable's body and pairs the two.
func (s *ChatService) open(ms store.MetaStorable) (*domain.Chat, error) {
	exchanges, err := s.format.Decode(ms.Body())
	if err != nil {
		return nil, fmt.Errorf("chat %s: parse body: %w", ms.Key(), err)
	}
	return domain.NewChat(ms, exchanges), nil
}

// noHolder is the ChatHolder a service has until one is registered: it holds
// nothing open.
type noHolder struct{}

func (noHolder) Close(string) {}

// noNaming is the ChatNamingListener a service has until one is registered.
type noNaming struct{}

func (noNaming) NamingHandedBack(string) {}
