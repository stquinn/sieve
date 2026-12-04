package ink

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"sieve/logger"
	"sieve/sieve/block"
	"sieve/sieve/domain"
)

// KindDigitalNote is a notebook's kind (domain.NotebookKind), as a search hit, a resolved node
// and a session tab report it.
const KindDigitalNote = domain.NotebookKind

// NamedBy is who gives a notebook the name it is called by (domain.NamedBy).
type NamedBy = domain.NamedBy

const (
	// NamedByNamer is a notebook the namer names (domain.NamedByNamer).
	NamedByNamer = domain.NamedByNamer
	// NamedByHand is a notebook a person named (domain.NamedByHand).
	NamedByHand = domain.NamedByHand
	// NamedByTablet is a notebook called by the title its tablet wrote (domain.NamedByTablet).
	NamedByTablet = domain.NamedByTablet
)

// UntitledNotebook is what a notebook with no name and no title from its tablet is called.
const UntitledNotebook = domain.UntitledNotebook

// Notebooks is the Router's source for the notebooks this Sieve holds. Search offers them as
// InkService.searchNotebooks finds them. Resolve answers an address in a notebook from the
// notebook itself: at container grain the notebook, and at a leaf one of its pages or a file kept
// beside it. Anything that is not a notebook, a pinned address and a leaf the notebook does not
// hold are domain.ErrNodeNotFound.
type Notebooks struct {
	svc *InkService
}

// NewNotebooks is the source of svc's notebooks.
func NewNotebooks(svc *InkService) *Notebooks {
	return &Notebooks{svc: svc}
}

// Name identifies this source in Router diagnostics.
func (n *Notebooks) Name() string { return "notebooks" }

// Search offers the notebooks matching c.
func (n *Notebooks) Search(c domain.SearchCriteria) []domain.Candidate {
	return n.svc.searchNotebooks(c)
}

// Resolve dereferences an address in a notebook. At container grain the descriptor is the
// notebook's (block.ContainerLeaves.ContainerNode), carrying, as its body, its pages read as one
// markdown text (block.Registry.Markdown), each page as its transcript. A leaf names a page, by its
// id, or a file kept beside the notebook, as block.ContainerLeaves looks it up; a page is titled
// what its notebook calls it (domain.Notebook.PageName) and summarised by pageSummary. The
// notebook's own uuid is no leaf of it. A notebook keeps no version a reader can name. A notebook
// whose content file will not parse is an error other than domain.ErrNodeNotFound.
func (n *Notebooks) Resolve(addr domain.Address) (domain.NodeDescriptor, error) {
	nb, err := n.svc.notebooks.Load(addr.Container)
	if errors.Is(err, domain.ErrNotNotebook) {
		return domain.NodeDescriptor{}, fmt.Errorf("%w: %s: %v", domain.ErrNodeNotFound, addr.String(), err)
	}
	if err != nil {
		return domain.NodeDescriptor{}, err
	}
	if addr.IsPinned() {
		return domain.NodeDescriptor{}, fmt.Errorf("%w: %s: a notebook keeps no readable version", domain.ErrNodeNotFound, addr.String())
	}
	pages := nb.Pages()
	leaves := block.NewContainerLeaves(addr, nb.Storable(), pages)
	if !addr.IsContainer() {
		node, err := leaves.Resolve()
		if err != nil {
			return node, err
		}
		if page, ok := nb.Page(node.ID); ok && node.Kind == KindInkPage {
			node.Title, _ = nb.PageName(page.ID)
			node.Summary = n.pageSummary(nb, page)
		}
		return node, nil
	}
	node := leaves.ContainerNode(nb)
	node.Body = block.GlobalRegistry().Markdown(nb.UUID(), pages, nil, nil)
	return node, nil
}

// pageSummary is what page of nb is and where it is from (domain.Notebook.PageOrigin), then what
// is to be said of its transcript (InkPageKind.TranscriptState). It is made at each resolve and
// stored nowhere.
func (n *Notebooks) pageSummary(nb *domain.Notebook, page domain.SieveBlock) string {
	origin, _ := nb.PageOrigin(page.ID)
	if state := NewInkPageKind().TranscriptState(&page); state != "" {
		return origin + " " + state
	}
	return origin
}

// searchNotebooks is every notebook held that c asks for, ordered by name: matched on its name
// (domain.NotebookMeta.Called), its summary, and its keywords and categories as its tags, read from
// its .meta, and, when c asks for content and has terms, on the text of each page's transcript,
// whatever its status, read from its content file. A content hit's Detail is the first page that
// matched and the text around the match. A notebook is durable and has no folder, so none is
// offered when c gives a folder.
func (s *InkService) searchNotebooks(c domain.SearchCriteria) []domain.Candidate {
	if !c.Includes(string(KindDigitalNote), true) || !c.InFolder("") {
		return nil
	}
	found, err := s.notebooks.Find(nil)
	if err != nil {
		logger.Warn("ink: searching notebooks", "err", err.Error())
		return nil
	}
	var out []domain.Candidate
	content := c.Fields.Has(domain.SearchContent) && strings.TrimSpace(c.Terms) != ""
	for uuid, meta := range found {
		name, summary, tags := meta.Called(), meta.Summary(), meta.Tags()
		faces := map[domain.SearchField][]string{
			domain.SearchName: {name}, domain.SearchSummary: {summary}, domain.SearchTags: tags,
		}
		var pages []searchedPage
		if content {
			pages = s.searchedPages(uuid)
			for _, p := range pages {
				faces[domain.SearchContent] = append(faces[domain.SearchContent], p.text)
			}
		}
		matched, ok := c.Match(faces)
		if !ok {
			continue
		}
		detail, at := meta.Device().Name, ""
		if matched.Has(domain.SearchContent) {
			for _, p := range pages {
				if p.holds(c) {
					detail, at = p.detail(c), domain.NewLeafAddress(uuid, p.id).String()
					break
				}
			}
		}
		modified := ""
		if t := meta.Modified(); !t.IsZero() {
			modified = t.Format(time.RFC3339)
		}
		out = append(out, domain.Candidate{
			URI: domain.NewContainerAddress(uuid).String(), Title: name, Kind: string(KindDigitalNote), Type: meta.Type(),
			Detail: detail, Summary: summary, Tags: tags, Modified: modified, Matched: matched, At: at,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Title != out[j].Title {
			return out[i].Title < out[j].Title
		}
		return out[i].URI < out[j].URI
	})
	if c.Limit > 0 && len(out) > c.Limit {
		out = out[:c.Limit]
	}
	return out
}

// searchedPage is one page of a notebook as a search reads it: its id, what the notebook calls it
// (domain.Notebook.PageName), and the text of its transcript.
type searchedPage struct {
	id   string
	name string
	text string
}

// holds reports whether c's terms are in the page's text, ignoring case.
func (p searchedPage) holds(c domain.SearchCriteria) bool {
	return strings.Contains(strings.ToLower(p.text), strings.ToLower(strings.TrimSpace(c.Terms)))
}

// detail is a content hit's Detail for the page c's terms were found in: what the notebook calls
// the page, then the text around the match.
func (p searchedPage) detail(c domain.SearchCriteria) string {
	return p.name + " · " + c.Snippet(p.text)
}

// searchedPages are the pages of notebook uuid as it is stored, each with the text the registry
// reads from it alone; none when it cannot be loaded.
func (s *InkService) searchedPages(uuid string) []searchedPage {
	nb, err := s.notebooks.Load(uuid)
	if err != nil {
		return nil
	}
	registry := block.GlobalRegistry()
	var out []searchedPage
	for _, pg := range nb.Pages() {
		var text []string
		for _, bearing := range registry.TextBearers([]domain.SieveBlock{pg}) {
			for _, seg := range bearing.Segments {
				text = append(text, seg.Text)
			}
		}
		name, _ := nb.PageName(pg.ID)
		out = append(out, searchedPage{id: pg.ID, name: name, text: strings.Join(text, "\n")})
	}
	return out
}
