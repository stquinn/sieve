// Package filestore implements the store.Store interface backed by the local
// filesystem.
//
// # Directory layout
//
//	{root}/documents/                      Library notes (Shared)
//	{root}/documents/{note-name}/          Document directory
//	{root}/documents/{note-name}/.meta     JSON metadata
//	{root}/documents/{note-name}/{uuid}.md Content file; extension per .meta type
//	{root}/documents/{note-name}/.history/ Body-only snapshots
//	{root}/documents/{note-name}/.cache/   Derived data (sessions, links)
//	{root}/blocks/{kind}/{uuid}/           Block containers (Shared), on their kind's shelf
//	{root}/digitalink/{uuid}/              Notebooks (Shared, no .history)
//	{root}/{hostname}/buffers/             WorkingCopy buffers (Isolated)
//	{root}/{hostname}/config/              State — settings, session (Isolated)
//	{root}/.sieve                          Store marker / migration state
//
// # Keys
//
// A key is the directory name relative to its category directory. It carries no
// extension — the extension lives only on the content file inside the directory.
//
//	Library      "sub/my-note"      → {root}/documents/sub/my-note/
//	WorkingCopy  "buf-20240102-1504" → {root}/{hostname}/buffers/buf-20240102-1504/
//	State        "settings.json"    → {root}/{hostname}/config/settings.json  (plain file)
//
// A block (.meta type "block") in the blocks category is the exception: its
// directory is not its key but {kind}/{key}, on a shelf named by the .meta kind
// that holds no .meta of its own. Callers address it by its uuid, which is its
// Key, and never see the shelf. In every other category a block's directory is
// its key.
//
// # ExternalRef
//
// ExternalRef is the store-root relative, slash-separated path of what the
// Storable is on disk: a document's directory, or an asset's file.
//
//	Library note  → "documents/sub/my-note"
//	WorkingCopy   → "{hostname}/buffers/buf-20240102-1504"
//	Asset         → "documents/sub/my-note/diagram.png"
//	Ownerless     → "documents/.assets/diagram.png"
//
// # Assets
//
// An asset is a file co-located inside its owner's directory, or in the
// category's .assets/ directory when it was created with no owner. Its
// ExternalRef moves with its owner's directory; its owner's uuid and its key
// are what stay stable.
package filestore

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	slashpath "path"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"sieve/ident"
	"sieve/logger"
	"sieve/store"
)

// contentExtensions maps a content-bearing .meta type whose content file is not
// named for it to that file's extension, which its snapshots share.
var contentExtensions = map[string]string{
	store.TypeDocument: ".md",
}

// contentTypeLabel is the form of a .meta type that can name a content file's
// extension: lower-case letters, digits and hyphens, a letter first.
var contentTypeLabel = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// FileStore is a filesystem-backed implementation of store.Store.
// Create one with NewFileStore — do not construct directly.
type FileStore struct {
	root        string
	hostname    string
	maxVersions int

	indexMu   sync.RWMutex
	uuidIndex map[string]store.Storable // uuid → cached Storable
	// indexClock counts the store's own writes to uuidIndex, and writtenAt is
	// the count at its last write of each uuid, a removal included. Together
	// they let a read from disk tell that a write of its uuid was indexed after
	// the read began (indexRead).
	indexClock readMark
	writtenAt  map[string]readMark

	categoryMu sync.RWMutex
	categories map[string]store.Category // Category.Key → the category as PrepareCategory declared it

	sniffedBytes atomic.Int64 // bytes read from asset files to infer encodings

	closed atomic.Bool // set by Close
}

// NewFileStore initialises a FileStore rooted at root for the given hostname.
func NewFileStore(root, hostname string) (*FileStore, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("filestore: resolve root: %w", err)
	}
	fs := &FileStore{
		root:        abs,
		hostname:    hostname,
		maxVersions: 200,
		uuidIndex:   make(map[string]store.Storable),
		writtenAt:   make(map[string]readMark),
		categories:  make(map[string]store.Category),
	}
	if _, err := fs.readStoreMarker(); err != nil {
		return nil, err
	}
	return fs, nil
}

// ErrClosed is what every store.Store method that can fail answers once the
// FileStore is closed.
var ErrClosed = errors.New("filestore: the store is closed")

// Close ends the FileStore: from now on every store.Store method that can fail
// fails with ErrClosed, touching nothing on disk. It may be called more than
// once.
func (fs *FileStore) Close() { fs.closed.Store(true) }

// refusal is ErrClosed once the store is closed, and nil before.
func (fs *FileStore) refusal() error {
	if fs.closed.Load() {
		return ErrClosed
	}
	return nil
}

// SetMaxVersions overrides the snapshot retention limit. 0 = keep all.
func (fs *FileStore) SetMaxVersions(n int) { fs.maxVersions = n }

// ── Store interface ───────────────────────────────────────────────────────────

func (fs *FileStore) CreateMetaText(cat store.Category, key string, body []byte) (store.MetaStorable, error) {
	if err := fs.refusal(); err != nil {
		return nil, err
	}
	if key == "" {
		key = fs.generateKey(cat)
	}
	key = strings.TrimSuffix(key, ".md")
	return fs.createMeta(cat, key, body)
}

func (fs *FileStore) CreateTyped(cat store.Category, key, contentType string, meta map[string]string, body []byte) (store.MetaStorable, error) {
	if err := fs.refusal(); err != nil {
		return nil, err
	}
	if !fs.holdsContent(contentType) {
		return nil, fmt.Errorf("filestore: create %s: type %q holds no content", key, contentType)
	}
	if key == "" {
		key = fs.generateKey(cat)
	}
	dir, err := fs.contentDirKey(cat, key, contentType, meta[store.MetaKeyKind])
	if err != nil {
		return nil, err
	}
	return fs.createContent(cat, dir, contentType, cloneMeta(meta), body)
}

func (fs *FileStore) CreateAsset(cat store.Category, parentKey string, assetID string, body []byte) (store.AssetStorable, error) {
	if err := fs.refusal(); err != nil {
		return nil, err
	}
	parentKey = strings.TrimSuffix(parentKey, ".md")
	filename := assetID
	if filepath.Ext(assetID) == "" {
		filename = assetID + extFromBytes(body)
	}

	var assetPath string
	var resolvedKey string

	if parentKey != "" && parentKey != "new" {
		// parentKey may be a UUID or a directory key — try UUID cache first.
		if cached, ok := fs.LookupUUID(parentKey); ok {
			resolvedKey = dirKey(cached)
			cat = cached.Category()
		} else {
			resolvedKey = parentKey
		}
		assetPath = filepath.Join(fs.docDir(cat, resolvedKey), filename)
	} else {
		// No parent: fall back to category-level .assets/ dir.
		assetPath = filepath.Join(fs.categoryDir(cat), ".assets", filename)
	}

	if err := os.MkdirAll(filepath.Dir(assetPath), 0o755); err != nil {
		return nil, fmt.Errorf("filestore: create asset dir: %w", err)
	}
	if err := writeAtomic(assetPath, body); err != nil {
		return nil, fmt.Errorf("filestore: create asset %s: %w", filename, err)
	}

	var key string
	if resolvedKey != "" {
		key = resolvedKey + "/" + filename
	} else {
		key = ".assets/" + filename
	}

	return fs.newAssetStorable(filename, key, cat, assetPath)
}

// AppendAsset implements store.Store with one append to the asset's file. A key
// that is not a plain filename, or that names the owner's .meta or content
// file, is refused.
func (fs *FileStore) AppendAsset(cat store.Category, uuid string, assetKey string, data []byte) (store.AssetStorable, error) {
	if err := fs.refusal(); err != nil {
		return nil, err
	}
	cached, ok := fs.LookupUUID(uuid)
	if !ok {
		return nil, fmt.Errorf("filestore: AppendAsset: UUID %s not found", uuid)
	}
	owner, ok := cached.(*fileMetaStorable)
	if !ok {
		return nil, fmt.Errorf("filestore: AppendAsset: %s is not a MetaStorable", uuid)
	}
	if assetKey == "" || assetKey != filepath.Base(assetKey) || strings.HasPrefix(assetKey, ".") ||
		assetKey == fs.contentFileName(uuid, owner.contentType) {
		return nil, fmt.Errorf("filestore: AppendAsset: %q is not an asset key", assetKey)
	}
	cat = owner.Category()
	path := filepath.Join(fs.docDir(cat, owner.path), assetKey)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return nil, fmt.Errorf("filestore: append asset %s: %w", assetKey, err)
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, fmt.Errorf("filestore: append asset %s: %w", assetKey, err)
	}
	return fs.newAssetStorable(assetKey, owner.path+"/"+assetKey, cat, path)
}

func (fs *FileStore) CreateText(cat store.Category, key string, body []byte) (store.Storable, error) {
	if err := fs.refusal(); err != nil {
		return nil, err
	}
	if key == "" {
		key = fs.generateKey(cat)
	}
	absPath := fs.absPath(cat, key)
	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return nil, fmt.Errorf("filestore: create dir for %s: %w", key, err)
	}
	return fs.createPlain(cat, key, absPath, body)
}

func (fs *FileStore) CreateOrLoadFolder(category store.Category, name string) (store.FolderStorable, error) {
	if err := fs.refusal(); err != nil {
		return nil, err
	}
	if cached, ok := fs.LookupUUID(name); ok {
		category = cached.Category()
		name = dirKey(cached)
	}
	name = strings.TrimPrefix(name, category.Key+"/")
	logger.Debug("CreateOrLoadFolder: %s, %s", category, name)

	if err := fs.ensureFolderChain(category, name); err != nil {
		return nil, err
	}

	folder, err := fs.scanFolder(category, name)
	if err != nil {
		return nil, err
	}
	fs.indexSet(folder.Key(), folder)
	return folder, nil
}

// ensureFolderChain makes every segment of name a real Sieve folder node.
// os.MkdirAll happily creates missing ancestors for a multi-segment path, but
// a directory without a .meta is invisible to both scanners — so each
// ancestor needs its own .meta, not just the leaf.
func (fs *FileStore) ensureFolderChain(category store.Category, name string) error {
	built := ""
	for _, seg := range strings.Split(name, "/") {
		if built == "" {
			built = seg
		} else {
			built = built + "/" + seg
		}
		if err := fs.ensureFolderMeta(category, built); err != nil {
			return err
		}
	}
	return nil
}

// ensureFolderMeta guarantees a folder directory and its .meta exist at key.
// An existing .meta is left untouched so a repeat call over an already-real
// ancestor loads it instead of minting a new UUID for it.
func (fs *FileStore) ensureFolderMeta(category store.Category, key string) error {
	dir := fs.docDir(category, key)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("filestore: create folder %s: %w", key, err)
	}
	mp := filepath.Join(dir, ".meta")
	if _, err := os.Stat(mp); err == nil {
		return nil
	}
	fm := &folderMeta{
		UUID:    newUUID(),
		Type:    store.TypeFolder,
		Created: time.Now().Format("2006-01-02T15:04:05"),
	}
	return writeFolderMetaToPath(mp, fm)
}

func (fs *FileStore) LoadFolder(category store.Category, name string) (store.FolderStorable, error) {
	if err := fs.refusal(); err != nil {
		return nil, err
	}
	if cached, ok := fs.LookupUUID(name); ok {
		category = cached.Category()
		name = dirKey(cached)
	}
	name = strings.TrimPrefix(name, category.Key+"/")
	logger.Debug("LoadFolder: %s, %s", category, name)
	dir := fs.docDir(category, name)
	if _, err := os.Stat(dir); err != nil {
		return nil, err
	}
	folder, err := fs.scanFolder(category, name)
	if err != nil {
		return nil, err
	}
	fs.indexSet(folder.Key(), folder)
	return folder, nil
}

func (fs *FileStore) Save(s store.Storable) (store.Storable, error) {
	if err := fs.refusal(); err != nil {
		return nil, err
	}
	switch typed := s.(type) {
	case *fileMetaStorable:
		return fs.saveContent(typed)
	case *fileAssetStorable:
		return fs.saveAsset(typed)
	case *fileStorable:
		return fs.savePlain(typed)
	default:
		return nil, fmt.Errorf("filestore: Save: unsupported Storable type %T", s)
	}
}

func (fs *FileStore) SaveMeta(s store.MetaStorable) (store.MetaStorable, error) {
	if err := fs.refusal(); err != nil {
		return nil, err
	}
	ms, ok := s.(*fileMetaStorable)
	if !ok {
		return nil, fmt.Errorf("filestore: SaveMeta: unsupported type %T", s)
	}
	path := ms.path
	body, held := ms.held()

	// Read current .meta to preserve names and other non-map fields.
	existingDM, _ := readMetaJSONFromPath(fs.metaPath(ms.category, path))

	// The content hash is stamped by a write of the body and by nothing else:
	// what the .meta holds of it stays as it is.
	newDM := mapToDocMeta(held)
	newDM.Type = ms.contentType
	newDM.ContentHash = ""
	if existingDM != nil {
		newDM.Names = existingDM.Names
		newDM.ContentHash = existingDM.ContentHash
	}

	if err := writeMetaJSONToPath(fs.metaPath(ms.Category(), path), newDM); err != nil {
		return nil, fmt.Errorf("filestore: SaveMeta %s: %w", path, err)
	}

	saved := &fileMetaStorable{
		fileStorable: fileStorable{
			key:      ms.Key(),
			path:     ms.path,
			category: ms.Category(),
			body:     body,
			extRef:   ms.ExternalRef(),
			root:     ms.root,
			versions: ms.Versions(),
		},
		contentType: ms.contentType,
		meta:        docMetaToMap(newDM),
		owns:        fs.scanDocAssets(ms.category, path, ms.Key(), ms.contentType),
	}
	// What is handed back answers the hash of the body, as a load does.
	saved.meta[store.MetaKeyContentHash] = store.HashContent(body)
	fs.indexSet(ms.Key(), saved)
	return saved, nil
}

func (fs *FileStore) LoadByUUID(uuid string) (store.Storable, error) {
	if err := fs.refusal(); err != nil {
		return nil, err
	}
	cached, ok := fs.LookupUUID(uuid)
	if !ok {
		return nil, fmt.Errorf("filestore: UUID %s not found", uuid)
	}
	return cached, nil
}

func (fs *FileStore) Load(cat store.Category, key string) (store.Storable, error) {
	if err := fs.refusal(); err != nil {
		return nil, err
	}
	if cached, ok := fs.LookupUUID(key); ok {
		cat = cached.Category()
		key = dirKey(cached)
	}
	return fs.loadAt(cat, key)
}

// loadAt reads the storable at exactly (cat, key) and refreshes its index entry.
// Unlike Load it never resolves key as a uuid, so it reads the new location of a
// directory named by its uuid while the index still holds the old one.
func (fs *FileStore) loadAt(cat store.Category, key string) (store.Storable, error) {
	since := fs.reading()
	if cat.MetaEnabled {
		key = strings.TrimSuffix(key, ".md")
	}

	absPath := fs.absPath(cat, key)
	if info, err := os.Stat(absPath); err == nil && !info.IsDir() {
		data, err := os.ReadFile(absPath)
		if err != nil {
			return nil, fmt.Errorf("filestore: load %s: %w", key, err)
		}
		return &fileStorable{
			key:      key,
			path:     key,
			category: cat,
			body:     data,
			extRef:   fs.externalRef(cat, key),
			root:     fs.rootOfFile(cat, key),
		}, nil
	}

	metaPath := fs.metaPath(cat, key)
	dm, err := readMetaJSONFromPath(metaPath)
	if err != nil {
		if os.IsNotExist(err) {
			// Fall back to plain file check again in case stat failed earlier
			data, ferr := os.ReadFile(absPath)
			if ferr != nil {
				return nil, fmt.Errorf("filestore: %s: not found", key)
			}
			return &fileStorable{
				key:      key,
				path:     key,
				category: cat,
				body:     data,
				extRef:   fs.externalRef(cat, key),
				root:     fs.rootOfFile(cat, key),
			}, nil
		}
		return nil, fmt.Errorf("filestore: load .meta for %s: %w", key, err)
	}

	if !fs.holdsContent(dm.Type) {
		return nil, fmt.Errorf("filestore: %s holds no content (type=%s)", key, dm.Type)
	}

	body, _ := os.ReadFile(fs.contentPath(cat, key, dm.UUID, dm.Type))
	dm.ContentHash = store.HashContent(body)
	versions := fs.loadVersions(dm.UUID, dm.Type, cat, key)
	owns := fs.scanDocAssets(cat, key, dm.UUID, dm.Type)

	s := &fileMetaStorable{
		fileStorable: fileStorable{
			key:      dm.UUID,
			path:     key,
			category: cat,
			body:     body,
			extRef:   fs.externalRef(cat, key),
			root:     fs.rootOf(cat, key),
			versions: versions,
		},
		contentType: dm.Type,
		meta:        docMetaToMap(dm),
		owns:        owns,
	}
	return fs.indexRead(dm.UUID, s, since), nil
}

func (fs *FileStore) LoadAsset(cat store.Category, uuid string, assetKey string) (store.AssetStorable, error) {
	if err := fs.refusal(); err != nil {
		return nil, err
	}
	cached, ok := fs.LookupUUID(uuid)
	if !ok {
		return nil, fmt.Errorf("filestore: LoadAsset: UUID %s not found", uuid)
	}
	ms, ok := cached.(store.MetaStorable)
	if !ok {
		return nil, fmt.Errorf("filestore: LoadAsset: %s is not a MetaStorable", uuid)
	}
	for _, asset := range ms.Owns() {
		if asset.Key() == assetKey {
			if as, ok := asset.(store.AssetStorable); ok {
				return as, nil
			}
		}
	}
	return nil, fmt.Errorf("filestore: LoadAsset: asset %s not found in %s", assetKey, uuid)
}

func (fs *FileStore) DeleteAsset(cat store.Category, uuid string, assetKey string) error {
	if err := fs.refusal(); err != nil {
		return err
	}
	cached, ok := fs.LookupUUID(uuid)
	if !ok {
		return fmt.Errorf("filestore: DeleteAsset: UUID %s not found", uuid)
	}
	cat, key := cached.Category(), dirKey(cached)
	doc, err := fs.Load(cat, key)
	if err != nil {
		return fmt.Errorf("filestore: DeleteAsset: %w", err)
	}
	ms, ok := doc.(store.MetaStorable)
	if !ok {
		return fmt.Errorf("filestore: DeleteAsset: %s is not a MetaStorable", uuid)
	}
	owned := false
	for _, a := range ms.Owns() {
		if a.Key() == assetKey {
			owned = true
			break
		}
	}
	if !owned {
		return fmt.Errorf("filestore: DeleteAsset: asset %s not found in %s", assetKey, uuid)
	}
	if err := os.Remove(filepath.Join(fs.docDir(cat, key), assetKey)); err != nil {
		return fmt.Errorf("filestore: delete asset %s: %w", assetKey, err)
	}
	if _, err := fs.loadWritten(cat, key); err != nil {
		return fmt.Errorf("filestore: DeleteAsset: reload %s: %w", uuid, err)
	}
	return nil
}

func (fs *FileStore) Delete(s store.Storable) error {
	if err := fs.refusal(); err != nil {
		return err
	}
	path := dirKey(s)
	logger.Debug("Deleting: %s", s.ExternalRef())

	dir := fs.docDir(s.Category(), path)
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("filestore: delete %s: %w", path, err)
	}

	if ms, ok := s.(store.MetaStorable); ok {
		if uuid := ms.Meta()["uuid"]; uuid != "" {
			fs.indexDel(uuid)
		}
	}
	return nil
}

func (fs *FileStore) List(cat store.Category, prefix string) ([]store.Storable, error) {
	if err := fs.refusal(); err != nil {
		return nil, err
	}
	return fs.scanCategory(cat, prefix)
}

func (fs *FileStore) ListFrom(categories []store.Category, prefix string) ([]store.Storable, error) {
	if err := fs.refusal(); err != nil {
		return nil, err
	}
	var items []store.Storable
	for _, cat := range categories {
		newItems, err := fs.scanCategory(cat, prefix)
		if err != nil {
			return nil, err
		}
		items = append(items, newItems...)
	}
	return items, nil
}

// Move transfers s to a different category via a directory rename.
// History and assets travel with the document directory automatically.
func (fs *FileStore) Move(s store.Storable, to store.Category) (store.Storable, error) {
	if err := fs.refusal(); err != nil {
		return nil, err
	}
	path := dirKey(s)
	srcDir := fs.docDir(s.Category(), path)
	dstDir := fs.docDir(to, path)

	if err := os.MkdirAll(filepath.Dir(dstDir), 0o755); err != nil {
		return nil, fmt.Errorf("filestore: Move mkdir: %w", err)
	}
	if err := os.Rename(srcDir, dstDir); err != nil {
		return nil, fmt.Errorf("filestore: Move %s: %w", s.Key(), err)
	}

	return fs.loadWritten(to, path)
}

// Reparent moves s under folder by directory rename.
func (fs *FileStore) Reparent(s store.Storable, folder store.FolderStorable) (store.Storable, error) {
	if err := fs.refusal(); err != nil {
		return nil, err
	}
	ff := folder.(*fileFolderStorable)
	newKey := ff.path + "/" + filepath.Base(s.(*fileMetaStorable).path)
	return fs.renameKey(s, newKey)
}

// Rename changes the basename of s's key. Appends to the names history in
// .meta and performs a single atomic directory rename.
func (fs *FileStore) Rename(s store.Storable, name string) (store.Storable, error) {
	if err := fs.refusal(); err != nil {
		return nil, err
	}
	path := dirKey(s)
	dir := filepath.Dir(path)
	var newKey string
	if dir == "." {
		newKey = name
	} else {
		newKey = dir + "/" + name
	}
	return fs.renameKey(s, newKey)
}

func (fs *FileStore) RetrieveVersion(s store.Storable, ref store.VersionRef) (store.VersionedStorable, error) {
	if err := fs.refusal(); err != nil {
		return store.VersionedStorable{}, err
	}
	ms, ok := s.(store.MetaStorable)
	if !ok {
		return store.VersionedStorable{}, fmt.Errorf("filestore: RetrieveVersion: storable has no metadata")
	}
	uuid := ms.Meta()["uuid"]
	if uuid == "" {
		return store.VersionedStorable{}, fmt.Errorf("filestore: RetrieveVersion: storable has no uuid")
	}
	path := dirKey(s)
	return fs.retrieveVersion(s.Category(), path, uuid, ms.Type(), ref)
}

// ── Path helpers ──────────────────────────────────────────────────────────────

// categoryDir returns the absolute path for the root directory of cat.
func (fs *FileStore) categoryDir(cat store.Category) string {
	if cat.Isolation == store.Isolated {
		return filepath.Join(fs.root, fs.hostname, cat.Key)
	}
	return filepath.Join(fs.root, cat.Key)
}

// docDir returns the absolute path to the document or folder directory.
func (fs *FileStore) docDir(cat store.Category, key string) string {
	return filepath.Join(fs.categoryDir(cat), filepath.FromSlash(key))
}

// absPath returns the absolute filesystem path for a key, used for plain files
// (State category) and backward-compat lookups.
func (fs *FileStore) absPath(cat store.Category, key string) string {
	return filepath.Join(fs.categoryDir(cat), filepath.FromSlash(key))
}

// metaPath returns the path to the .meta file inside a document directory.
func (fs *FileStore) metaPath(cat store.Category, key string) string {
	return filepath.Join(fs.docDir(cat, key), ".meta")
}

// contentPath returns the path to a storable's content file.
func (fs *FileStore) contentPath(cat store.Category, key, uuid, contentType string) string {
	return filepath.Join(fs.docDir(cat, key), fs.contentFileName(uuid, contentType))
}

// contentFileName returns the content file's name inside its directory.
func (fs *FileStore) contentFileName(uuid, contentType string) string {
	return uuid + fs.contentExtension(contentType)
}

// shelvedCategoryKey is the Key of the one category whose blocks are shelved by
// kind: the category that holds blocks of every kind.
const shelvedCategoryKey = "blocks"

// contentDirKey is the cat-relative directory of a content storable created at
// key, which is key itself except for a block in the category keyed
// shelvedCategoryKey. There a block lives on the shelf of its kind, {kind}/{key}:
// one directory per kind, holding no .meta of its own, with that kind's blocks
// flat inside it. A block's key, and its kind where it names a shelf, must each
// name one directory.
func (fs *FileStore) contentDirKey(cat store.Category, key, contentType, kind string) (string, error) {
	if contentType != store.TypeBlock {
		return key, nil
	}
	if !fs.isDirName(key) {
		return "", fmt.Errorf("filestore: create %s: a block key must name one directory", key)
	}
	if cat.Key != shelvedCategoryKey {
		return key, nil
	}
	if !fs.isDirName(kind) {
		return "", fmt.Errorf("filestore: create %s: block kind %q cannot name a shelf", key, kind)
	}
	return kind + "/" + key, nil
}

// isDirName reports whether name is one visible directory name: not empty, not
// dot-prefixed, holding no path separator.
func (fs *FileStore) isDirName(name string) bool {
	return name != "" && !strings.HasPrefix(name, ".") && !strings.ContainsAny(name, `/\`)
}

// holdsContent reports whether a storable of contentType has a content file
// (contentExtension).
func (fs *FileStore) holdsContent(contentType string) bool {
	return fs.contentExtension(contentType) != ""
}

// contentExtension is the extension of the content file of a storable of
// contentType, which its snapshots share: its row in contentExtensions, else a
// dot and the type itself, so a type the store has never heard of is stored
// under its own name. It is "" for a folder and for a type that is no
// contentTypeLabel, which have no content file: neither loads as a MetaStorable
// and scans skip both.
func (fs *FileStore) contentExtension(contentType string) string {
	if ext, ok := contentExtensions[contentType]; ok {
		return ext
	}
	if contentType == store.TypeFolder || !contentTypeLabel.MatchString(contentType) {
		return ""
	}
	return "." + contentType
}

// externalRef returns the ExternalRef for a Storable — store-root relative.
func (fs *FileStore) externalRef(cat store.Category, key string) string {
	key = filepath.ToSlash(key)
	if cat.Isolation == store.Isolated {
		return fs.hostname + "/" + cat.Key + "/" + key
	}
	return cat.Key + "/" + key
}

// rootOf is the store-root relative location of the directory dirKey names in
// cat, spelled as externalRef spells a location; the category's own when
// dirKey is empty. It is a Storable's Root, stamped from its path.
func (fs *FileStore) rootOf(cat store.Category, dirKey string) string {
	dirKey = slashpath.Clean(filepath.ToSlash(dirKey))
	if dirKey == "." || dirKey == "/" {
		return strings.TrimSuffix(fs.externalRef(cat, ""), "/")
	}
	return fs.externalRef(cat, dirKey)
}

// rootOfFile is rootOf the directory the category-relative file filePath sits
// in: an asset's owner's, or a plain entry's own directory.
func (fs *FileStore) rootOfFile(cat store.Category, filePath string) string {
	return fs.rootOf(cat, slashpath.Dir(filepath.ToSlash(filePath)))
}

// rootRelative is the store-root relative, slash-separated spelling of abs, an
// absolute path under the root: an asset's ExternalRef.
func (fs *FileStore) rootRelative(abs string) string {
	rel, err := filepath.Rel(fs.root, abs)
	if err != nil {
		return filepath.ToSlash(abs)
	}
	return filepath.ToSlash(rel)
}

// ── UUID index ────────────────────────────────────────────────────────────────

// readMark is a point in the store's own writes to the index, taken by a read
// from disk before it reads anything (reading) and handed back when it indexes
// what it read (indexRead).
type readMark uint64

// indexSet stores s under its UUID as what the store itself has just written,
// replacing any entry. A read from disk that began before this call does not
// replace it (indexRead). No-op when uuid is empty or s is nil.
func (fs *FileStore) indexSet(uuid string, s store.Storable) {
	if uuid == "" || s == nil {
		return
	}
	fs.indexMu.Lock()
	fs.indexClock++
	fs.writtenAt[uuid] = fs.indexClock
	fs.uuidIndex[uuid] = s
	fs.indexMu.Unlock()
}

// reading is the mark a read from disk takes before it reads anything of what
// it will index.
func (fs *FileStore) reading() readMark {
	fs.indexMu.RLock()
	defer fs.indexMu.RUnlock()
	return fs.indexClock
}

// indexRead stores s, read from disk since the mark was taken, under its UUID,
// and returns what the index then holds for it. When the store wrote that uuid
// after the mark, the read may be of the files as they stood before the write:
// the index keeps what was written and that is returned in place of s, or s
// itself when the write was a removal.
func (fs *FileStore) indexRead(uuid string, s store.Storable, since readMark) store.Storable {
	if uuid == "" || s == nil {
		return s
	}
	fs.indexMu.Lock()
	defer fs.indexMu.Unlock()
	if fs.writtenAt[uuid] > since {
		if held, ok := fs.uuidIndex[uuid]; ok {
			return held
		}
		return s
	}
	fs.uuidIndex[uuid] = s
	return s
}

// loadWritten loads the storable at key after the store itself changed its
// files, and indexes it as that write.
func (fs *FileStore) loadWritten(cat store.Category, key string) (store.Storable, error) {
	s, err := fs.loadAt(cat, key)
	if err != nil {
		return nil, err
	}
	if ms, ok := s.(*fileMetaStorable); ok {
		fs.indexSet(ms.Key(), ms)
	}
	return s, nil
}

func (fs *FileStore) indexDel(uuid string) {
	fs.indexMu.Lock()
	fs.indexClock++
	fs.writtenAt[uuid] = fs.indexClock
	delete(fs.uuidIndex, uuid)
	fs.indexMu.Unlock()
}

// ForgetUUIDs implements store.Store. Delete indexes-out only the storable it
// was handed, and a folder storable carries no uuid of its own, so the
// directory tree it removes takes documents out of the filesystem while their
// entries stay in this index — LookupUUID would keep handing back a Storable
// for a document whose directory is gone.
func (fs *FileStore) ForgetUUIDs(uuids []string) {
	if len(uuids) == 0 {
		return
	}
	fs.indexMu.Lock()
	fs.indexClock++
	for _, uuid := range uuids {
		fs.writtenAt[uuid] = fs.indexClock
		delete(fs.uuidIndex, uuid)
	}
	fs.indexMu.Unlock()
}

// LookupUUID returns the cached Storable for uuid. On a cache miss it rebuilds
// the index from disk (should not happen in normal operation — every write path
// calls indexSet). Returns nil, false when the UUID genuinely does not exist.
func (fs *FileStore) LookupUUID(uuid string) (store.Storable, bool) {
	fs.indexMu.RLock()
	s, ok := fs.uuidIndex[uuid]
	fs.indexMu.RUnlock()
	if ok {
		return s, true
	}

	// Only UUID-shaped strings are stored in the index; skip the scan for anything else.
	if !looksLikeUUID(uuid) {
		return nil, false
	}

	logger.Warn("filestore: UUID index miss — scanning", "uuid", uuid)
	fs.rebuildIndex()

	fs.indexMu.RLock()
	s, ok = fs.uuidIndex[uuid]
	fs.indexMu.RUnlock()
	return s, ok
}

// DocDirByUUID returns the absolute filesystem path to the document directory
// for uuid. O(1) after the first List warms the cache.
func (fs *FileStore) DocDirByUUID(uuid string) (string, bool) {
	cached, ok := fs.LookupUUID(uuid)
	if !ok {
		return "", false
	}
	return fs.docDir(cached.Category(), dirKey(cached)), true
}

func (fs *FileStore) rebuildIndex() {
	// Scan all known categories. The service_provider defines which categories
	// exist; FileStore doesn't have that list. Scan the store root for directories
	// that look like category dirs and walk their contents.
	rootEntries, err := os.ReadDir(fs.root)
	if err != nil {
		return
	}
	for _, entry := range rootEntries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		// Walk the top-level dir looking for .meta files.
		topDir := filepath.Join(fs.root, entry.Name())
		fs.walkIndexDir(topDir)
	}
}

// locate is the category and category-relative directory key of dir, an
// absolute directory under the root that a storable may live in; false for the
// root, a category's own directory, or a path outside the root.
func (fs *FileStore) locate(dir string) (store.Category, string, bool) {
	rel, err := filepath.Rel(fs.root, dir)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return store.Category{}, "", false
	}
	parts := strings.SplitN(filepath.ToSlash(rel), "/", 3)
	var cat store.Category
	var dk string
	switch {
	case len(parts) >= 2 && parts[0] == fs.hostname:
		cat = store.Category{Key: parts[1], Isolation: store.Isolated}
		dk = strings.Join(parts[2:], "/")
	default:
		cat = store.Category{Key: parts[0], Isolation: store.Shared}
		dk = strings.Join(parts[1:], "/")
	}
	return cat, dk, dk != ""
}

func (fs *FileStore) walkIndexDir(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		subDir := filepath.Join(dir, e.Name())
		metaPath := filepath.Join(subDir, ".meta")
		since := fs.reading()
		dm, err := readMetaJSONFromPath(metaPath)
		if err != nil {
			// No .meta or unparseable — recurse in case it's a category or
			// hostname dir containing category subdirs.
			fs.walkIndexDir(subDir)
			continue
		}
		if dm.UUID != "" {
			if cat, dk, ok := fs.locate(subDir); ok {
				switch {
				case fs.holdsContent(dm.Type):
					fs.buildDocStorable(cat, dk, dm, since)
				case dm.Type == store.TypeFolder:
					if folder, err := fs.scanFolder(cat, dk); err == nil {
						fs.indexSet(dm.UUID, folder)
					}
				}
			}
		}
		// Recurse for nested folders (folders don't get indexed but their
		// children do).
		if dm.Type == store.TypeFolder {
			fs.walkIndexDir(subDir)
		}
	}
}

// ── Internal create helpers ───────────────────────────────────────────────────

func (fs *FileStore) createMeta(cat store.Category, key string, body []byte) (store.MetaStorable, error) {
	// Parse optional frontmatter from the seed body.
	initialMeta, pureBody, err := parseFrontmatter(body)
	if err != nil {
		return nil, fmt.Errorf("filestore: create %s: %w", key, err)
	}

	return fs.createContent(cat, key, store.TypeDocument, initialMeta, pureBody)
}

// createContent writes a new content-bearing directory: its .meta, stamped from
// meta, and its content file holding body verbatim.
func (fs *FileStore) createContent(cat store.Category, key, contentType string, meta map[string]string, body []byte) (store.MetaStorable, error) {
	fs.stampCreate(meta)

	dm := mapToDocMeta(meta)
	dm.Type = contentType
	dm.ContentHash = store.HashContent(body)
	dm.Names = []nameEntry{{Name: filepath.Base(key), From: meta["created"]}}

	dir := fs.docDir(cat, key)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("filestore: create dir %s: %w", key, err)
	}

	if err := writeMetaJSONToPath(fs.metaPath(cat, key), dm); err != nil {
		return nil, fmt.Errorf("filestore: write .meta for %s: %w", key, err)
	}

	if err := writeAtomic(fs.contentPath(cat, key, dm.UUID, contentType), body); err != nil {
		return nil, fmt.Errorf("filestore: write content for %s: %w", key, err)
	}

	s := &fileMetaStorable{
		fileStorable: fileStorable{
			key:      dm.UUID,
			path:     key,
			category: cat,
			body:     body,
			extRef:   fs.externalRef(cat, key),
			root:     fs.rootOf(cat, key),
			versions: fs.loadVersions(dm.UUID, contentType, cat, key),
		},
		contentType: contentType,
		meta:        docMetaToMap(dm),
	}
	fs.indexSet(dm.UUID, s)
	return s, nil
}

// newAssetStorable is the asset stored at file. It reads at most sniffLen bytes
// of the file to infer the encoding and holds none of them.
func (fs *FileStore) newAssetStorable(key, path string, cat store.Category, file string) (*fileAssetStorable, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, fmt.Errorf("filestore: open asset %s: %w", key, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("filestore: stat asset %s: %w", key, err)
	}
	head := make([]byte, sniffLen)
	n, err := io.ReadFull(f, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, fmt.Errorf("filestore: read asset %s: %w", key, err)
	}
	fs.sniffedBytes.Add(int64(n))
	return newFileAssetStorable(key, path, cat, file, fs.rootRelative(file), fs.rootOfFile(cat, path), inferEncoding(head[:n], info.Size())), nil
}

func (fs *FileStore) createPlain(cat store.Category, key, absPath string, body []byte) (store.Storable, error) {

	logger.Info("Before Write", "absPath", absPath)
	if err := os.WriteFile(absPath, body, 0o644); err != nil {
		return nil, fmt.Errorf("filestore: create %s: %w", key, err)
	}

	extRef := fs.externalRef(cat, key)

	return &fileStorable{
		key:      key,
		path:     key,
		category: cat,
		body:     body,
		extRef:   extRef,
		root:     fs.rootOfFile(cat, key),
	}, nil
}

// ── Internal save helpers ─────────────────────────────────────────────────────

func (fs *FileStore) saveContent(s *fileMetaStorable) (store.Storable, error) {
	path := s.path
	key := s.key
	body, held := s.held()

	// The hash is of the body being saved, whatever the storable was handed.
	held = cloneMeta(held)
	held[store.MetaKeyContentHash] = store.HashContent(body)

	onDisk, err := fs.Load(s.category, path)
	if err == nil && onDisk != nil {
		// A load answers the hash of the body it read, so equal bodies compare
		// with equal hashes. What is handed back is what is stored, which
		// carries that hash; s may carry none.
		if onDiskSaved, ok := onDisk.(*fileMetaStorable); ok {
			if diskBody, diskMeta := onDiskSaved.held(); bytes.Equal(body, diskBody) && reflect.DeepEqual(held, diskMeta) {
				logger.Info("No change", "key", key)
				return onDiskSaved, nil
			}
		}
	}

	// Optimistic lock: compare version against on-disk .meta.
	if existingDM, err := readMetaJSONFromPath(fs.metaPath(s.category, path)); err == nil {
		incoming := metaVersionInt(held)
		if existingDM.Version > incoming {
			return nil, fmt.Errorf("%w (disk=%d incoming=%d)", store.ErrStaleStorable, existingDM.Version, incoming)
		}
	}

	meta := cloneMeta(held)
	nextVer := metaVersionInt(meta) + 1
	meta["version"] = strconv.Itoa(nextVer)
	meta["modified"] = time.Now().Format("2006-01-02T15:04:05")

	uuid := meta["uuid"]

	// Write content file.
	if err := writeAtomic(fs.contentPath(s.category, path, uuid, s.contentType), body); err != nil {
		return nil, fmt.Errorf("filestore: save content %s: %w", path, err)
	}

	// Write .meta, preserving names from disk.
	newDM := mapToDocMeta(meta)
	newDM.Type = s.contentType
	if existingDM, err := readMetaJSONFromPath(fs.metaPath(s.category, path)); err == nil {
		newDM.Names = existingDM.Names
	}
	if err := writeMetaJSONToPath(fs.metaPath(s.category, path), newDM); err != nil {
		return nil, fmt.Errorf("filestore: save .meta %s: %w", path, err)
	}

	// Write body-only snapshot.
	if uuid != "" && fs.keepsHistory(s.category) {
		_ = fs.writeSnapshot(s.category, path, uuid, s.contentType, nextVer, body)
		fs.pruneVersions(s.category, path, uuid, s.contentType, fs.maxVersions)
	}

	// The saved storable owns the assets the directory holds now, not the ones s was handed: an
	// asset is its file, and another handle on the same owner may have written or deleted one
	// since s was loaded.
	versions := fs.loadVersions(uuid, s.contentType, s.category, path)
	saved := &fileMetaStorable{
		fileStorable: fileStorable{
			key:      uuid,
			path:     path,
			category: s.category,
			body:     body,
			extRef:   s.extRef,
			root:     s.root,
			versions: versions,
		},
		contentType: s.contentType,
		meta:        docMetaToMap(newDM),
		owns:        fs.scanDocAssets(s.category, path, uuid, s.contentType),
	}
	fs.indexSet(uuid, saved)
	return saved, nil
}

// saveAsset writes nothing: an asset's bytes are its file, which changes only
// through CreateAsset and AppendAsset. It returns a handle on the file as it is.
func (fs *FileStore) saveAsset(s *fileAssetStorable) (store.Storable, error) {
	return fs.newAssetStorable(s.key, s.path, s.category, s.file)
}

func (fs *FileStore) savePlain(s *fileStorable) (store.Storable, error) {
	absPath := fs.absPath(s.category, s.key)
	if err := os.WriteFile(absPath, s.body, 0o644); err != nil {
		return nil, fmt.Errorf("filestore: save %s: %w", s.key, err)
	}
	return &fileStorable{
		key:      s.key,
		path:     s.path,
		category: s.category,
		body:     s.body,
		extRef:   s.extRef,
		root:     s.root,
	}, nil
}

// ── Internal helpers ──────────────────────────────────────────────────────────

// dirKey extracts the category-relative filesystem path from a Storable created
// by this FileStore. Path() was removed from store.Storable to keep the business
// layer free of filesystem concepts; within the filestore package we use this.
func dirKey(s store.Storable) string {
	switch v := s.(type) {
	case *fileMetaStorable:
		return v.path
	case *fileFolderStorable:
		return v.path
	case *fileAssetStorable:
		return v.path
	case *fileStorable:
		return v.path
	}
	panic("filestore: dirKey: unknown Storable type")
}

// ── Rename / Move helpers ─────────────────────────────────────────────────────

func (fs *FileStore) renameKey(s store.Storable, newKey string) (store.Storable, error) {
	oldPath := dirKey(s)
	if s.Category().MetaEnabled {
		newKey = strings.TrimSuffix(newKey, ".md")
	}

	if oldPath == newKey {
		return s, nil
	}

	srcDir := fs.docDir(s.Category(), oldPath)
	dstDir := fs.docDir(s.Category(), newKey)

	if err := os.MkdirAll(filepath.Dir(dstDir), 0o755); err != nil {
		return nil, fmt.Errorf("filestore: rename mkdir: %w", err)
	}
	if err := os.Rename(srcDir, dstDir); err != nil {
		return nil, fmt.Errorf("filestore: rename %s → %s: %w", oldPath, newKey, err)
	}

	if _, isFolder := s.(*fileFolderStorable); isFolder {
		// Folders have no Names history — folderMeta carries no Names field —
		// and Load rejects anything whose .meta type isn't "document", so a
		// folder is reloaded through the folder scan instead.
		folder, err := fs.scanFolderNode(s.Category(), newKey)
		if err != nil {
			return nil, fmt.Errorf("filestore: rename reload folder %s: %w", newKey, err)
		}
		fs.indexSet(folder.Key(), folder)
		return folder, nil
	}

	// Append new name to .meta names log.
	newMetaPath := filepath.Join(dstDir, ".meta")
	if dm, err := readMetaJSONFromPath(newMetaPath); err == nil {
		dm.Names = append(dm.Names, nameEntry{
			Name: filepath.Base(newKey),
			From: time.Now().Format("2006-01-02T15:04:05"),
		})
		_ = writeMetaJSONToPath(newMetaPath, dm)

	}

	return fs.loadWritten(s.Category(), newKey)
}

// ── Key generation ─────────────────────────────────────────────────────────────

func (fs *FileStore) generateKey(cat store.Category) string {
	now := time.Now()
	base := fmt.Sprintf("buf-%s", now.Format("20060102-1504"))
	dir := fs.docDir(cat, base)
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return base
	}
	return fmt.Sprintf("buf-%s-%d", now.Format("20060102-1504"), now.UnixNano()%10000)
}

// ── Stamp helpers ─────────────────────────────────────────────────────────────

func (fs *FileStore) stampCreate(meta map[string]string) {
	now := time.Now().Format("2006-01-02T15:04:05")
	if meta["uuid"] == "" {
		meta["uuid"] = newUUID()
	}
	if meta["version"] == "" {
		meta["version"] = "0"
	}
	if meta["created"] == "" {
		meta["created"] = now
	}
	meta["modified"] = now
}

// looksLikeUUID returns true for strings in the 8-4-4-4-12 hex UUID format.
// Retained as a named helper because it reads as a domain predicate at its call
// sites; the definition of "is a uuid" lives in ident.
func looksLikeUUID(s string) bool { return ident.Valid(s) }

// newUUID mints a document key. Existing v4 keys on disk stay valid — v4 and v7
// are the same 128 bits in the same canonical form, and nothing reads the
// version nibble.
func newUUID() string { return ident.New() }

// ── Meta helpers ──────────────────────────────────────────────────────────────

func metaVersionInt(meta map[string]string) int {
	v, _ := strconv.Atoi(meta["version"])
	return v
}

func cloneMeta(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// ── Atomic write ──────────────────────────────────────────────────────────────

// writeAtomic writes data to a temporary file beside path and renames it over path, so a reader
// sees either the old file or the whole new one.
func writeAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ── Asset extension detection ─────────────────────────────────────────────────

// extFromBytes sniffs the MIME type from magic bytes and returns the canonical
// file extension. Falls back to ".bin" for unrecognised types.
func extFromBytes(b []byte) string {
	mime := http.DetectContentType(b)
	switch {
	case strings.HasPrefix(mime, "image/png"):
		return ".png"
	case strings.HasPrefix(mime, "image/jpeg"):
		return ".jpg"
	case strings.HasPrefix(mime, "image/gif"):
		return ".gif"
	case strings.HasPrefix(mime, "image/webp"):
		return ".webp"
	default:
		trimmed := bytes.TrimSpace(b)
		if bytes.HasPrefix(trimmed, []byte("<svg")) || bytes.HasPrefix(trimmed, []byte("<?xml")) {
			return ".svg"
		}
		if bytes.HasPrefix(trimmed, []byte("{")) && bytes.HasSuffix(trimmed, []byte("}")) {
			return ".json"
		}
		if bytes.HasPrefix(trimmed, []byte("[")) && bytes.HasSuffix(trimmed, []byte("]")) {
			return ".json"
		}
		if strings.HasPrefix(mime, "text/") {
			return ".txt"
		}
		return ".bin"
	}
}

// ── Directory setup ───────────────────────────────────────────────────────────

// Root returns the base directory where the store is persisted on disk.
func (fs *FileStore) Root() string { return fs.root }

// PrepareCategory creates the category directory and records cat as the
// declaration for its Key. Per-document .history/ and asset directories are
// created on demand; no shared subdirs needed.
func (fs *FileStore) PrepareCategory(cat store.Category) error {
	if err := fs.refusal(); err != nil {
		return err
	}
	dir := fs.categoryDir(cat)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("filestore: prepare category %s: %w", cat.DisplayName, err)
	}
	fs.categoryMu.Lock()
	fs.categories[cat.Key] = cat
	fs.categoryMu.Unlock()
	return nil
}
