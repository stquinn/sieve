package editor

import (
	"errors"
	"fmt"
	"io/fs"
	"strconv"

	"sieve/logger"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/services"
	"sieve/store"
)

// NotesSource is the Router's face on the library's documents.
//
// It offers and resolves every document, filed note or buffer: Search answers
// through DocumentService.Search, and Resolve dereferences any document
// DocumentService.LoadByUUID finds, at every grain.
type NotesSource struct {
	documents *services.DocumentService
	registry  *block.Registry
	codec     *block.DocumentCodec
}

// NewNotesSource builds the library source over the document service, reading
// each block through its kind's processor in registry.
func NewNotesSource(documents *services.DocumentService, registry *block.Registry) *NotesSource {
	return &NotesSource{documents: documents, registry: registry, codec: block.NewDocumentCodec(registry)}
}

// Name identifies this source in Router diagnostics.
func (s *NotesSource) Name() string { return "notes" }

// Search offers the documents matching criteria. A store that cannot be listed
// offers nothing.
func (s *NotesSource) Search(criteria domain.SearchCriteria) []domain.Candidate {
	hits, err := s.documents.Search(criteria)
	if err != nil {
		logger.Warn("notes source: search failed", "err", err)
		return nil
	}
	return hits
}

// Resolve dereferences an address into the document it names, or into the leaf
// it names inside one — live, or as of the version it pins. A uuid that names
// no document, a version nobody wrote and a name the container does not answer
// to are domain.ErrNodeNotFound, which the Router reads as "ask the next
// source"; a document that fails to load for any other reason is that error.
//
// At container grain the descriptor is the document's (block.ContainerLeaves.
// ContainerNode) with the body the address names. A pinned descriptor is NOT
// uniformly historical: the body is the snapshot, while title and summary are
// current, because snapshots are body-only.
func (s *NotesSource) Resolve(addr domain.Address) (domain.NodeDescriptor, error) {
	doc, err := s.documents.LoadByUUID(addr.Container)
	if errors.Is(err, domain.ErrNotContainer) || errors.Is(err, domain.ErrNotADocument) {
		return domain.NodeDescriptor{}, fmt.Errorf("%w: %s: %v", domain.ErrNodeNotFound, addr.String(), err)
	}
	if err != nil {
		return domain.NodeDescriptor{}, err
	}
	// The pin names a CONTAINER version, so it is read — and dangles when nobody
	// wrote it — whatever grain the address goes on to name.
	body, err := s.bodyOf(addr, doc)
	if err != nil {
		return domain.NodeDescriptor{}, err
	}
	if addr.IsContainer() {
		node := block.NewContainerLeaves(addr, doc.Storable(), nil, s.registry).ContainerNode(doc)
		node.Body = body
		return node, nil
	}
	blocks, err := s.codec.Deserialize(body)
	if err != nil {
		return domain.NodeDescriptor{}, fmt.Errorf("container %s: parse body: %w", addr.Container, err)
	}
	return block.NewContainerLeaves(addr, doc.Storable(), blocks, s.registry).Resolve()
}

// bodyOf reads the container content an address names: today's, or the snapshot
// it pins.
func (s *NotesSource) bodyOf(addr domain.Address, doc domain.Document) (string, error) {
	if !addr.IsPinned() {
		return string(doc.Body()), nil
	}
	snapshot, err := s.documents.RetrieveVersion(doc, store.VersionRef{ID: strconv.Itoa(addr.Version)})
	if err != nil {
		// A version nobody wrote, or one pruned out of history, is dangling; the
		// store reports it as a missing snapshot file. Every other failure must
		// surface, or a broken store reads as a deleted snapshot.
		if errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("%w: %s", domain.ErrNodeNotFound, addr.String())
		}
		return "", err
	}
	return string(snapshot.Body), nil
}
