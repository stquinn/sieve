package editor

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"sieve/sieve/domain"
	"sieve/store"
)

// ContainerPanel is a container as the panel beside the editor shows it: what
// its kind says of itself, its earlier versions and the files kept beside it.
// Of Document, Chat and Notebook the one of its Kind is set.
type ContainerPanel struct {
	UUID string               `json:"uuid"`
	Kind domain.ContainerKind `json:"kind"`
	// Name is a document's filename, else what the container is called; "" for
	// one with neither.
	Name     string         `json:"name"`
	Document *DocumentFacts `json:"document"`
	Chat     *ChatFacts     `json:"chat"`
	Notebook *NotebookFacts `json:"notebook"`
	// Versions are its snapshots, newest first, the first the one it stands at;
	// empty, never nil, for a container that keeps none.
	Versions []PanelVersion `json:"versions"`
	// Assets are the files kept beside it; never nil.
	Assets []PanelAsset `json:"assets"`
	// ReadOnly is the container, held open, taking no writes from the page
	// (domain.ContainerTraits.ReadOnly).
	ReadOnly bool `json:"readOnly"`
}

// DocumentFacts is what a document's .meta says of it. A text is "" when it is
// not set, a time absent when it is not known.
type DocumentFacts struct {
	Status     domain.FilingStatus `json:"status"`
	Version    int                 `json:"version"`
	FocusCount int                 `json:"focusCount"`
	Intent     domain.UserIntent   `json:"intent"`
	// AIKeep is whether the AI would keep the document; nil when it has not said.
	AIKeep *bool  `json:"aiKeep"`
	AIEval string `json:"aiEval"`
	// AIEvaluated is when the AI last did, as domain.MetaAiTimeLayout writes it,
	// in this computer's zone.
	AIEvaluated     string    `json:"aiEvaluated"`
	AIFolder        string    `json:"aiFolder"`
	AIJustification string    `json:"aiJustification"`
	DisplayName     string    `json:"displayName"`
	Filename        string    `json:"filename"`
	GivenName       string    `json:"givenName"`
	CLI             string    `json:"cli"`
	Summary         string    `json:"summary"`
	Tags            []string  `json:"tags"`
	DensitySignals  []string  `json:"densitySignals"`
	Created         time.Time `json:"created,omitzero"`
	Modified        time.Time `json:"modified,omitzero"`
}

// Description is what an AI has said a chat or a notebook is about, and which
// CLI said it when: AIEvaluated as DocumentFacts.AIEvaluated is. Each is empty
// for one not described.
type Description struct {
	Summary     string   `json:"summary"`
	Keywords    []string `json:"keywords"`
	Categories  []string `json:"categories"`
	CLI         string   `json:"cli"`
	AIEvaluated string   `json:"aiEvaluated"`
}

// ChatFacts is what a chat's .meta says of it.
type ChatFacts struct {
	Description Description `json:"description"`
	// GivenName is the name a person gave the chat; "" when none did.
	GivenName string    `json:"givenName"`
	Modified  time.Time `json:"modified,omitzero"`
}

// NotebookFacts is what a notebook says of itself.
type NotebookFacts struct {
	// Description is nil for a notebook that is never described, a diary's.
	Description *Description `json:"description"`
	// DescribedSeq is the seq of the tablet's log the description is of; 0
	// before there is one.
	DescribedSeq uint32 `json:"describedSeq"`
	// TabletTitle is the title its tablet wrote.
	TabletTitle string    `json:"tabletTitle"`
	Device      string    `json:"device"`
	Pages       int       `json:"pages"`
	Created     time.Time `json:"created,omitzero"`
	// Written is when its newest stroke was begun, by the tablet's clock; absent
	// for one never written on.
	Written   time.Time `json:"written,omitzero"`
	SyncedSeq uint32    `json:"syncedSeq"`
	// Tagged are the pages that have tags, in its order; never nil.
	Tagged []PageTags `json:"tagged"`
}

// PageTags is a page of a notebook, by its address, and the tags it is found by.
type PageTags struct {
	Address string   `json:"address"`
	Tags    []string `json:"tags"`
}

// PanelVersion is a snapshot of a container: its id, when it was written and
// how many bytes its body is.
type PanelVersion struct {
	ID      string    `json:"id"`
	Created time.Time `json:"created"`
	Size    int64     `json:"size"`
}

// PanelAsset is a file kept beside a container.
type PanelAsset struct {
	// Address is the file's absolute sieve address, and URL where the app serves
	// it.
	Address string `json:"address"`
	URL     string `json:"url"`
	// Name is what the block holding the file calls it, else what that block says
	// the file is, else FileName.
	Name string `json:"name"`
	// Detail is what the block says the file is, when Name does not already.
	Detail string `json:"detail"`
	// FileName is its name on disk.
	FileName string `json:"fileName"`
	MimeType string `json:"mimeType"`
	Image    bool   `json:"image"`
	// InUse is the container or a block of it holding the file, or its blocks not
	// being readable to say otherwise.
	InUse bool `json:"inUse"`
	// HolderID is the id of a block holding the file whose own view a placement of
	// it is built from (block.Registry.PlacesHeldAssets); "" when none does, and
	// a placement is then of the file's address.
	HolderID string `json:"holderId"`
}

func (es *editorService) ContainerPanel(uuid string) (*ContainerPanel, error) {
	c, functions, readOnly, err := es.panelled(uuid)
	if errors.Is(err, domain.ErrNotContainer) || err == nil && c == nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p := &ContainerPanel{UUID: c.UUID(), Kind: c.Kind(), Name: c.Name(), ReadOnly: readOnly, Versions: []PanelVersion{},
		Assets: es.indexAssets(uuid).assets(uuid, c.Assets())}
	if functions != nil {
		if err := functions.describe(c, p); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// panelled is container uuid as stored, its kind's functions and whether it is
// held open read-only. It is asked of the instance open on uuid when there is
// one, so a node's uuid, whose container is nil, is never looked for in the
// store.
func (es *editorService) panelled(uuid string) (c domain.Container, functions ContainerFunctions, readOnly bool, err error) {
	if inst := es.instanceFor(uuid); inst != nil {
		c, err = inst.functions.container(inst)
		return c, inst.functions, inst.functions.traits(inst).ReadOnly, err
	}
	if c, err = es.stored(uuid); err != nil {
		return nil, nil, false, err
	}
	return c, es.functionsOf(c.Kind()), false, nil
}

func (f *documentFunctions) describe(c domain.Container, p *ContainerPanel) error {
	m := c.Meta()
	text := func(v *string) string {
		if v == nil {
			return ""
		}
		return *v
	}
	p.Document = &DocumentFacts{
		Status: p.Kind.FiledStatus(), Version: m.Version(), FocusCount: m.FocusCount(),
		Intent: domain.UserIntent(text(m.UserIntent())),
		AIKeep: m.AiKeep(), AIEval: m.AiEval(), AIEvaluated: text(m.AiLastEvaluated()),
		AIFolder: text(m.AiFolderSuggestion()), AIJustification: text(m.AiJustification()),
		DisplayName: m.DisplayName(), Filename: text(m.Filename()), GivenName: text(m.UserSuggestedName()),
		CLI: text(m.CLI()), Summary: text(m.Summary()), Tags: m.Tags(), DensitySignals: m.DensitySignals(),
		Created: m.Created(), Modified: m.Modified(),
	}
	p.Name = p.Document.Filename
	if doc, ok := c.(domain.Document); ok {
		for _, v := range doc.Versions() {
			p.Versions = append(p.Versions, PanelVersion{ID: v.ID, Created: v.Created, Size: v.Size})
		}
	}
	return nil
}

func (f *chatFunctions) describe(c domain.Container, p *ContainerPanel) error {
	chat, ok := c.(*domain.Chat)
	if !ok {
		return domain.ErrNotChat
	}
	d, _ := chat.Description()
	p.Chat = &ChatFacts{Modified: chat.Modified(),
		Description: Description{Summary: d.Summary, Keywords: d.Keywords, Categories: d.Categories}}
	p.Chat.Description.CLI, p.Chat.Description.AIEvaluated = chat.DescribedBy()
	if chat.NamedByHand() {
		p.Chat.GivenName = chat.Title()
	}
	return nil
}

func (f *notebookFunctions) describe(_ domain.Container, p *ContainerPanel) error {
	note, err := f.notebooks.Notebook(p.UUID)
	if err != nil {
		return err
	}
	p.Name = note.Name
	p.Notebook = &NotebookFacts{DescribedSeq: note.DescribedSeq, TabletTitle: note.Title, Device: note.Device, Pages: note.Pages,
		Created: note.Created, Written: note.WrittenAt, SyncedSeq: note.Seq, Tagged: []PageTags{}}
	if slices.Contains(note.Abilities, domain.AbilityDescribe) {
		d := note.Description
		p.Notebook.Description = &Description{Summary: d.Summary, Keywords: d.Keywords, Categories: d.Categories,
			CLI: note.DescribedBy, AIEvaluated: note.DescribedAt}
	}
	for _, page := range note.Tagged {
		p.Notebook.Tagged = append(p.Notebook.Tagged, PageTags{Address: page.Address, Tags: page.Tags})
	}
	return nil
}

// assetIndex is what a container's blocks say about its assets, from one walk
// over every block at any depth.
type assetIndex struct {
	// labels is what each asset is known by, under its key, its key's stem and
	// the id of the block saying so.
	labels map[string]assetLabel
	// holders is the block holding each asset, which is the block that holds it
	// itself (an element of a block, when that element holds it), or a block of
	// the container's uuid alone for one the container holds itself.
	holders map[string]domain.SieveBlock
	// placers is the holder's id of each asset whose holder places it
	// (block.Registry.PlacesHeldAssets).
	placers map[string]string
	// known is false when the blocks could not be read: nothing can then be said
	// to be unused.
	known bool
}

// assetLabel is what a block knows about the asset it holds: what to call it,
// and what it is.
type assetLabel struct {
	Name   string
	Detail string
}

// indexAssets is the assetIndex of container uuid's current blocks and of what
// the container holds itself (ownHeldAssets).
func (es *editorService) indexAssets(uuid string) assetIndex {
	blocks, err := es.Blocks(uuid)
	if err != nil {
		return assetIndex{}
	}
	idx := es.indexBlocks(uuid, blocks)
	for _, key := range es.ownHeldAssets(uuid) {
		if _, held := idx.holders[key]; !held {
			idx.holders[key] = domain.SieveBlock{ID: uuid}
		}
	}
	return idx
}

// indexBlocks is the assetIndex of blocks, container uuid's.
//
// A label is needed because an asset that arrived without a name is keyed by a
// uuid (or a legacy <blockID><ext>), and a named one's key is sanitised and made
// unique, so a key alone may not say what the asset is. It is read from the
// block's attrs, else from its cached face, where a reference keeps its title.
//
// Every block of any kind, at any depth, is asked the same questions. An asset
// is labelled by, and held by, the block that holds it itself, never by a block
// holding that one.
func (es *editorService) indexBlocks(uuid string, blocks []domain.SieveBlock) assetIndex {
	self := domain.NewContainerAddress(uuid)
	idx := assetIndex{
		labels:  make(map[string]assetLabel, len(blocks)),
		holders: make(map[string]domain.SieveBlock),
		placers: make(map[string]string),
		known:   true,
	}
	for blk := range es.registry.Walk(blocks) {
		held := blk.OwnHeldAssets(self)
		for _, key := range held {
			if prev, ok := idx.holders[key]; !ok || (!es.registry.PlacesHeldAssets(prev) && es.registry.PlacesHeldAssets(*blk)) {
				idx.holders[key] = *blk
			}
		}
		str := func(key string) string {
			if v := strings.TrimSpace(blk.StringAttr(key)); v != "" {
				return v
			}
			return strings.TrimSpace(blk.FaceString(key))
		}
		label := assetLabel{Name: str("title")}
		for _, key := range []string{"alt", "summary"} {
			if label.Detail = str(key); label.Detail != "" {
				break
			}
		}
		if label.Name == "" && label.Detail == "" {
			continue
		}
		idx.labels[blk.ID] = label
		for _, key := range held {
			idx.labels[key] = label
			if stem := strings.TrimSuffix(key, filepath.Ext(key)); stem != "" {
				idx.labels[stem] = label
			}
		}
	}
	for key, holder := range idx.holders {
		if es.registry.PlacesHeldAssets(holder) {
			idx.placers[key] = holder.ID
		}
	}
	return idx
}

// assets is owned, the files kept beside container uuid, as idx knows them;
// never nil.
func (idx assetIndex) assets(uuid string, owned []store.Storable) []PanelAsset {
	out := []PanelAsset{}
	for _, s := range owned {
		as, ok := s.(store.AssetStorable)
		if !ok {
			continue
		}
		key := as.Key()
		addr := domain.NewLeafAddress(uuid, key)
		mt, known := domain.AssetName(key).KnownMediaType()
		if !known {
			mt = domain.AssetName(key).MediaType(as.Body())
		}
		label := idx.labels[key]
		if label.Name == "" && label.Detail == "" {
			label = idx.labels[as.BlkID()]
		}
		if label.Name == "" {
			label = assetLabel{Name: label.Detail}
		}
		if label.Name == "" {
			label.Name = key
		}
		if label.Detail == label.Name {
			label.Detail = ""
		}
		_, held := idx.holders[key]
		out = append(out, PanelAsset{
			Address: addr.String(), URL: domain.AssetRoutes{}.URL(addr),
			Name: label.Name, Detail: label.Detail, FileName: key,
			MimeType: string(mt), Image: mt.IsImage(),
			InUse: held || !idx.known, HolderID: idx.placers[key],
		})
	}
	return out
}
