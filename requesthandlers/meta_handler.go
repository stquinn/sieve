package requesthandlers

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"sieve/sieve"
	"sieve/sieve/domain"
	"sieve/sieve/notebook"
	"sieve/sieve/protocol"
	"sieve/store"

	"github.com/go-chi/chi/v5"
)

type MetaHandler struct {
	ServiceProvider *sieve.ServiceProvider
	Tmpl            *template.Template
	// EmitAssetsChanged announces that a file a container keeps was added, changed or deleted.
	EmitAssetsChanged func()
}

func (h *MetaHandler) RegisterPaths(r chi.Router) {
	r.Get("/ui/views/meta", h.handleMeta)
	r.Get("/ui/views/meta/dialog/restore", h.handleRestorePrompt)
	r.Post("/api/meta/restore", h.handleRestore)
	r.Get("/ui/views/meta/dialog/delete-asset", h.handleDeleteAssetPrompt)
	r.Delete("/api/document/{uuid}/asset/{key}", h.handleDeleteAsset)
}

type metaPanelData struct {
	UUID       string
	Path       string
	FileName   string
	Tab        string
	Meta       *metaViewData
	Versions   []versionViewData
	Assets     []assetViewData
	IsPrompt   bool
	PromptType string
	Now        string
	HasAssets  bool
	// KeepsAssets reports that what is shown is a container that keeps assets, of
	// any kind, and so offers the Assets tab.
	KeepsAssets bool
	// ReadOnly reports that the container's open session takes no writes from a
	// client, so its assets offer no Insert, drag or Delete.
	ReadOnly bool
	// InUseHint is why an in-use asset's Delete is disabled.
	InUseHint string
	// Container is the container shown that is not a document (a synced Digital Note, a chat), nil
	// for anything else. It shows its Meta and Assets tabs only.
	Container *metaContainerView
}

// HasHistory reports whether there are versions to list. The History tab is offered when there
// are, and only then.
func (d metaPanelData) HasHistory() bool { return len(d.Versions) > 0 }

// metaContainerView is a container that is not a document as the Meta tab shows it: the fields
// every such container is described by, the facts only its kind has, and the verbs it offers.
type metaContainerView struct {
	UUID string
	// Name is what it is called, shown under NameLabel ("Name" when that is ""); TabletTitle is the
	// title its device wrote, "" when it is the name.
	Name        string
	NameLabel   string
	TabletTitle string
	// Provenance are the rows that say who named and described it and when, shown beneath the name.
	Provenance []MetaRow
	Summary    string
	// Keywords are shown under KeywordsLabel ("Keywords" when that is "").
	Keywords      []string
	KeywordsLabel string
	Categories    []string
	// Facts are what only this kind has to say, shown beneath the description.
	Facts []MetaRow
	// NameNow is the verb that describes the container at once.
	NameNow metaNameNow
	// RenameType is the type the sidebar's rename dialog is opened with for a container renamed by
	// hand from here, "" for one that is not.
	RenameType string
}

// metaNameNow is the button that describes a container at once: it posts to URL, or with no URL
// declares the container named now through the bound editor, and says what came of it beside
// itself, Failure when no reason is given.
type metaNameNow struct {
	Label, URL, Failure string
}

type metaViewData struct {
	Status             string
	Version            int
	FocusCount         int
	UserIntent         string
	AiEval             string
	AiLastEvaluated    string
	AiFolderSuggestion string
	UserSuggestedName  string
	DisplayName        string
	Filename           string
	Summary            string
	Tags               []string
	AiJustification    string
	DensitySignals     []string
	Created            string
	Modified           string
	CLI                string
	AiKeepStr          string
	UUID               string
}

type versionViewData struct {
	ID         string
	Created    string
	Size       string
	UUIDEnc    string
	VersionEnc string
	IsCurrent  bool
}

type assetViewData struct {
	SrcURL string
	// Name is what the tab SHOWS: the name the owning block knows the asset by,
	// falling back to the stored filename when no block claims it.
	Name string
	// Detail is what the block says the asset IS, when that differs from its name
	// — an image's description, an attachment's excerpt.
	Detail string
	// FileName is the name on disk — a uuid stem. Tooltip only: it is what you
	// need when reading the document directory by hand, and nothing else.
	FileName string
	MimeType string
	IsImage  bool
	// InUse reports that a block of this document holds the asset, or that the
	// document's blocks could not be read to say otherwise.
	InUse bool
	// Address is the asset's absolute sieve address.
	Address string
	// HolderID is the id of a block holding the asset whose own view a placement
	// is built from (block.Registry.PlacesHeldAssets). "" when no such block
	// holds it, and a placement sends the asset's address instead.
	HolderID string
}

// assetIndex is what a container's blocks say about its assets, from one walk
// over every block at any depth: the label each is known by, and the block
// holding each, which is the block that holds it itself (an element of a block,
// when that element holds it), or the container itself (a block of its uuid
// alone) holding one it holds rather than a block of it.
// known is false when the blocks could not be read, and nothing can then be
// said to be unused.
type assetIndex struct {
	labels  map[string]assetLabel
	holders map[string]domain.SieveBlock
	// placers is, for each asset whose holder places it (block.Registry.PlacesHeldAssets), the
	// holder's id.
	placers map[string]string
	known   bool
}

// assetLabel is what a block knows about the asset it owns: what to call it, and
// what it is. Two fields because a name and a description are different
// questions — an image answers the second well and the first only if it arrived
// as a file.
type assetLabel struct {
	Name   string
	Detail string
}

func (h *MetaHandler) handleMeta(w http.ResponseWriter, r *http.Request) {
	uuid := r.URL.Query().Get("uuid")
	tab := r.URL.Query().Get("tab")
	if tab == "" {
		tab = "meta"
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	// Resolve active note from session if no path/uuid provided
	if uuid == "" {
		if h.ServiceProvider.State == nil {
			w.WriteHeader(http.StatusOK)
			fmt.Fprint(w, `<div class="meta-panel__empty">No note selected</div>`)
			return
		}
		session := h.ServiceProvider.State.LoadSession()
		if len(session.Tabs) > 0 && session.ActiveIdx >= 0 && session.ActiveIdx < len(session.Tabs) {
			uuid = session.Tabs[session.ActiveIdx].ID
		}
	}

	if uuid == "" {
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, `<div class="meta-panel__empty">No note selected</div>`)
		return
	}
	data := h.buildMetaPanelData(uuid, tab)
	if data.Tab == "history" && !data.HasHistory() {
		data.Tab = "meta"
	}
	if err := h.Tmpl.ExecuteTemplate(w, "meta_panel.html", data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (h *MetaHandler) handleRestorePrompt(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	uuid := r.URL.Query().Get("uuid")
	versionID := r.URL.Query().Get("version")

	data := struct {
		UUID      string
		VersionID string
	}{
		UUID:      uuid,
		VersionID: versionID,
	}

	if err := h.Tmpl.ExecuteTemplate(w, "restore.html", data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (h *MetaHandler) handleRestore(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("uuid")
	versionID := r.URL.Query().Get("version")
	if path == "" || versionID == "" {
		http.Error(w, "missing path or version", http.StatusBadRequest)
		return
	}

	vref := store.VersionRef{ID: versionID}
	doc, err := h.ServiceProvider.Documents.LoadByUUID(path)
	if err != nil {
		http.Error(w, "document not found", http.StatusNotFound)
		return
	}
	doc, err = h.ServiceProvider.Documents.ReplaceWithVersion(doc, vref)
	if err != nil {
		http.Error(w, "restore failed", http.StatusInternalServerError)
		return
	}

	// Reload the open shadow from the just-restored disk so the editor renders the
	// restored BLOCKS (codec-parsed, marker ids intact) via the block-list path —
	// NOT a frontend setContent re-parse, which can't read <!--s:ID--> markers and
	// would re-mint ids, then persist that corruption on save-back. Send only the
	// uuid; the frontend asks its document channel to load again (the fresh shadow).
	_ = h.ServiceProvider.Editor.Refresh(doc.UUID())

	trigger, _ := json.Marshal(map[string]interface{}{
		"editor:restore": map[string]string{"uuid": doc.UUID()},
	})
	w.Header().Set("HX-Trigger", string(trigger))
	w.WriteHeader(http.StatusOK)

}

func (h *MetaHandler) handleDeleteAssetPrompt(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	data := struct {
		UUID string
		Key  string
	}{
		UUID: r.URL.Query().Get("uuid"),
		Key:  r.URL.Query().Get("key"),
	}
	if err := h.Tmpl.ExecuteTemplate(w, "delete_asset.html", data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// handleDeleteAsset removes an asset no block of its document holds. The holder
// check is the server's own, against the blocks the editor holds now, so a panel
// rendered before a placement cannot delete what that placement holds.
func (h *MetaHandler) handleDeleteAsset(w http.ResponseWriter, r *http.Request) {
	uuid := chi.URLParam(r, "uuid")
	key, err := url.PathUnescape(chi.URLParam(r, "key"))
	if err != nil || uuid == "" || key == "" {
		http.Error(w, "missing document or asset", http.StatusBadRequest)
		return
	}
	_, held, err := h.ServiceProvider.Editor.AssetHolder(uuid, key)
	if err != nil {
		http.Error(w, "document not found", http.StatusNotFound)
		return
	}
	if held {
		http.Error(w, assetInUseMessage, http.StatusConflict)
		return
	}
	if err := h.ServiceProvider.Assets.Delete(uuid, key); err != nil {
		http.Error(w, "asset not found", http.StatusNotFound)
		return
	}
	if h.EmitAssetsChanged != nil {
		h.EmitAssetsChanged()
	}
	w.WriteHeader(http.StatusNoContent)
}

// assetInUseMessage is why an asset a block holds cannot be deleted, and what to
// do instead.
const assetInUseMessage = "Used in this document — delete the block that holds it first"

func (h *MetaHandler) buildMetaPanelData(uuidOrPromptName, tab string) metaPanelData {
	isPrompt := strings.HasPrefix(uuidOrPromptName, "prompt:")
	promptType := ""
	if isPrompt {
		promptType = strings.TrimPrefix(uuidOrPromptName, "prompt:")
	}

	data := metaPanelData{
		UUID:       uuidOrPromptName,
		Tab:        tab,
		IsPrompt:   isPrompt,
		PromptType: promptType,
		Now:        metaFmtTime(time.Now()),
		InUseHint:  assetInUseMessage,
	}
	if isPrompt {
		return data
	}
	if h.ServiceProvider.State != nil {
		session := h.ServiceProvider.State.LoadSession()
		if shown, open := session.Tab(uuidOrPromptName); open && !shown.IsDocument() {
			if v := h.containerView(shown); v != nil {
				data.Container, data.FileName = v, v.Name
			}
			h.fillAssets(&data, uuidOrPromptName)
			if data.Tab != "assets" || !data.KeepsAssets {
				data.Tab = "meta"
			}
			return data
		}
	}
	if b, err := h.ServiceProvider.Documents.LoadByUUID(uuidOrPromptName); err == nil {
		data.UUID = b.UUID()
		if fname := b.Meta().Filename(); fname != nil {
			data.FileName = *fname
		}
		if data.FileName == "" {
			data.FileName = "Untitled"
		}
		data.Meta = toMetaView(b)
		data.Versions = toVersionViews(b.Versions(), b.UUID())
		h.fillAssets(&data, b.UUID())
		return data
	}
	return data
}

// fillAssets fills data with the assets container uuid keeps, whatever kind of
// container it is, and whether its open session takes writes. A uuid naming no
// container that keeps assets leaves data without them.
func (h *MetaHandler) fillAssets(data *metaPanelData, uuid string) {
	if h.ServiceProvider.Assets == nil {
		return
	}
	owned, err := h.ServiceProvider.Assets.Owned(uuid)
	if err != nil {
		return
	}
	data.KeepsAssets = true
	data.Assets = toAssetViews(uuid, owned, h.indexAssets(uuid))
	data.HasAssets = len(data.Assets) > 0
	if h.ServiceProvider.Editor != nil {
		if traits, open := h.ServiceProvider.Editor.Traits(uuid); open {
			data.ReadOnly = traits.ReadOnly
		}
	}
}

// containerView is the container tab shows, as the Meta tab shows it; nil when its kind has no
// meta to show.
func (h *MetaHandler) containerView(tab domain.Tab) *metaContainerView {
	switch tab.ContainerKind() {
	case notebook.KindDigitalNote:
		return h.notebookView(tab.ID)
	case domain.ChatKind:
		return h.chatView(tab.ID)
	}
	return nil
}

// notebookView is the synced Digital Note uuid as the Meta tab shows it; nil when there is none.
func (h *MetaHandler) notebookView(uuid string) *metaContainerView {
	if h.ServiceProvider.Notebooks == nil {
		return nil
	}
	note, err := h.ServiceProvider.Notebooks.Notebook(uuid)
	if err != nil {
		return nil
	}
	describedAs := "not yet named"
	if note.DescribedSeq > 0 {
		describedAs = fmt.Sprintf("seq %d", note.DescribedSeq)
	}
	d := note.Description
	device := note.Device
	if device == "" {
		device = "—"
	}
	v := &metaContainerView{UUID: uuid, Name: note.Name, Summary: d.Summary, Keywords: d.Keywords, Categories: d.Categories,
		Provenance: []MetaRow{{"CLI", h.orDash(note.DescribedBy)}, {"AI described", h.orDash(metaFmtTimeStr(note.DescribedAt))}},
		Facts: []MetaRow{
			{"Device", device},
			{"Pages", fmt.Sprintf("%d", note.Pages)},
			{"Created", h.orDash(metaFmtTime(note.Created.Local()))},
			{"Last written", h.orDash(metaFmtTime(note.WrittenAt.Local()))},
			{"Synced to", fmt.Sprintf("seq %d", note.Seq)},
			{"Described as of", describedAs},
		},
		NameNow: metaNameNow{Label: "Refresh name and summary", URL: "/api/ink/notes/" + uuid + "/describe",
			Failure: "Could not name this notebook"},
	}
	if v.Name == "" {
		v.Name = notebook.UntitledNotebook
	}
	if note.Title != "" && note.Title != v.Name {
		v.TabletTitle = note.Title
	}
	return v
}

// chatView is the chat uuid as the Meta tab shows it; nil when there is none.
func (h *MetaHandler) chatView(uuid string) *metaContainerView {
	if h.ServiceProvider.Chats == nil {
		return nil
	}
	chat, err := h.ServiceProvider.Chats.Load(uuid)
	if err != nil {
		return nil
	}
	d, _ := chat.Description()
	cli, at := chat.DescribedBy()
	userName, modified := "—", "—"
	if chat.NamedByHand() {
		userName = chat.Title()
	}
	if t := metaFmtTime(chat.Modified()); t != "" {
		modified = t
	}
	return &metaContainerView{UUID: uuid, Name: chat.Name(), NameLabel: "Display name", KeywordsLabel: "Tags",
		Summary: d.Summary, Keywords: d.Keywords, Categories: d.Categories,
		Provenance: []MetaRow{{"Name you gave", userName}, {"CLI", h.orDash(cli)}, {"AI described", h.orDash(metaFmtTimeStr(at))}},
		Facts:      []MetaRow{{"Modified", modified}},
		NameNow:    metaNameNow{Label: "Name now", Failure: "Could not name this chat"},
		RenameType: string(domain.ChatKind),
	}
}

func toMetaView(d domain.Document) *metaViewData {
	m := d.Meta()
	mv := &metaViewData{
		Status:         d.Kind().FiledStatus(),
		Version:        m.Version(),
		FocusCount:     m.FocusCount(),
		AiEval:         m.AiEval(),
		DisplayName:    m.DisplayName(),
		Created:        metaFmtTime(m.Created()),
		Modified:       metaFmtTime(m.Modified()),
		Tags:           m.Tags(),
		DensitySignals: m.DensitySignals(),
		UUID:           m.All()["uuid"],
	}
	if v := m.UserIntent(); v != nil {
		mv.UserIntent = *v
	}
	if v := m.AiLastEvaluated(); v != nil {
		mv.AiLastEvaluated = metaFmtTimeStr(*v)
	}
	if v := m.AiFolderSuggestion(); v != nil {
		mv.AiFolderSuggestion = *v
	}
	if v := m.UserSuggestedName(); v != nil {
		mv.UserSuggestedName = *v
	}
	if v := m.Filename(); v != nil {
		mv.Filename = *v
	}
	if v := m.Summary(); v != nil {
		mv.Summary = *v
	}
	if v := m.AiJustification(); v != nil {
		mv.AiJustification = *v
	}
	if v := m.CLI(); v != nil {
		mv.CLI = *v
	}
	if v := m.AiKeep(); v != nil {
		if *v {
			mv.AiKeepStr = "keep"
		} else {
			mv.AiKeepStr = "discard"
		}
	}
	return mv
}

func humanSize(b int64) string {
	switch {
	case b < 1024:
		return fmt.Sprintf("%d B", b)
	case b < 1024*1024:
		return fmt.Sprintf("%d KB", b/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(b)/(1024*1024))
	}
}

func toVersionViews(refs []store.VersionRef, uuidEnc string) []versionViewData {
	out := make([]versionViewData, len(refs))
	for i, r := range refs {
		out[i] = versionViewData{
			ID:         r.ID,
			Created:    r.Created.Format("2/1/06 @ 15:04"),
			Size:       humanSize(r.Size),
			UUIDEnc:    uuidEnc,
			VersionEnc: url.QueryEscape(r.ID),
			IsCurrent:  i == 0,
		}
	}
	return out
}

// indexAssets reads container uuid's current blocks once for both answers the
// Assets tab needs, and counts as held what the container holds itself
// (editor.EditorService.OwnHeldAssets).
//
// A label maps an asset's key, stem, or legacy block id to the name its block
// knows it by: an asset that arrived without a name is keyed by a uuid (or a
// legacy <blockID><ext>), and a named one's key is sanitised and uniquified, so a
// key alone may not say what the asset is. A label attr is read from the block's
// attrs, else from its cached face (where a reference keeps its title).
//
// Kind-agnostic: every block, at any depth, is asked the same questions, so a
// future kind that names or holds an asset is covered without touching this. An
// asset is labelled by, and held by, the block that holds it itself, never by a
// block holding that one.
func (h *MetaHandler) indexAssets(uuid string) assetIndex {
	if h.ServiceProvider == nil || h.ServiceProvider.Editor == nil {
		return assetIndex{}
	}
	blocks, err := h.ServiceProvider.Editor.Blocks(uuid)
	if err != nil {
		return assetIndex{}
	}
	idx := h.indexBlocks(uuid, blocks)
	for _, key := range h.ServiceProvider.Editor.OwnHeldAssets(uuid) {
		if _, held := idx.holders[key]; !held {
			idx.holders[key] = domain.SieveBlock{ID: uuid}
		}
	}
	return idx
}

// indexBlocks is indexAssets over blocks already read.
func (h *MetaHandler) indexBlocks(uuid string, blocks []domain.SieveBlock) assetIndex {
	self := domain.NewContainerAddress(uuid)
	idx := assetIndex{
		labels:  make(map[string]assetLabel, len(blocks)),
		holders: make(map[string]domain.SieveBlock),
		placers: make(map[string]string),
		known:   true,
	}
	registry := h.ServiceProvider.Registry
	for blk := range registry.Walk(blocks) {
		held := blk.OwnHeldAssets(self)
		for _, key := range held {
			if prev, ok := idx.holders[key]; !ok || (!registry.PlacesHeldAssets(prev) && registry.PlacesHeldAssets(*blk)) {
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
		if registry.PlacesHeldAssets(holder) {
			idx.placers[key] = holder.ID
		}
	}
	return idx
}

func toAssetViews(uuid string, storables []store.Storable, idx assetIndex) []assetViewData {
	labels := idx.labels
	var out []assetViewData
	for _, s := range storables {
		if as, ok := s.(store.AssetStorable); ok {
			name := as.Key()
			addr := domain.NewLeafAddress(uuid, name)
			mt, known := domain.AssetName(name).KnownMediaType()
			if !known {
				mt = domain.AssetName(name).MediaType(as.Body())
			}
			label := labels[name]
			if label.Name == "" && label.Detail == "" {
				label = labels[as.BlkID()]
			}
			shown := label.Name
			if shown == "" {
				// No name, so the description carries the row rather than a uuid.
				shown = label.Detail
			}
			detail := label.Detail
			if shown == "" {
				shown, detail = name, ""
			} else if detail == shown {
				detail = ""
			}
			_, held := idx.holders[name]
			view := assetViewData{
				SrcURL:   string(protocol.NewAssetURL(addr)),
				Name:     shown,
				Detail:   detail,
				FileName: name,
				MimeType: string(mt),
				IsImage:  mt.IsImage(),
				InUse:    held || !idx.known,
				Address:  addr.String(),
			}
			if placer, placed := idx.placers[name]; placed {
				view.HolderID = placer
			}
			out = append(out, view)
		}
	}
	return out
}

func metaFmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("Jan 2, 2006, 3:04 PM")
}

// orDash is s, or the dash a Meta row shows for what has no value.
func (h *MetaHandler) orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func metaFmtTimeStr(s string) string {
	t, err := time.Parse(domain.MetaAiTimeLayout, s)
	if err != nil {
		return s
	}
	return metaFmtTime(t)
}
