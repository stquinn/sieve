package filestore

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"sieve/store"
)

// scanCategory walks the category directory and returns a flat list of all
// Sieve-managed nodes. A directory is a node if it contains a .meta file. A
// directory without one is read as a block shelf: the blocks it holds are listed
// as if they sat in the category directory itself. Dot-prefixed entries are
// skipped. Folders surface their children in the flat list for caller convenience.
func (fs *FileStore) scanCategory(cat store.Category, prefix string) ([]store.Storable, error) {
	root := fs.categoryDir(cat)
	infos, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var results []store.Storable
	for _, info := range infos {
		if !info.IsDir() {
			continue
		}
		name := info.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		metaPath := filepath.Join(root, name, ".meta")
		if _, err := os.Stat(metaPath); os.IsNotExist(err) {
			results = append(results, fs.scanShelf(cat, name, prefix)...)
			continue
		}
		if prefix != "" && !strings.HasPrefix(name, prefix) {
			continue
		}

		metaType, err := readMetaType(metaPath)
		if err != nil {
			continue // no .meta = not a Sieve node
		}

		switch {
		case metaType == store.TypeFolder:
			folder, err := fs.scanFolderNode(cat, name)
			if err != nil {
				continue
			}
			results = append(results, folder)
		case fs.holdsContent(metaType):
			since := fs.reading()
			dm, err := readMetaJSONFromPath(metaPath)
			if err != nil {
				continue
			}
			s := fs.buildDocStorable(cat, name, dm, since)
			if s != nil {
				results = append(results, s)
			}
		}
	}

	sort.Slice(results, func(i, j int) bool {
		return results[i].Key() < results[j].Key()
	})
	return results, nil
}

// scanShelf returns the blocks on shelf, a directory of cat holding no .meta,
// whose directory names start with prefix. Anything on it that is not a block is
// not listed.
func (fs *FileStore) scanShelf(cat store.Category, shelf, prefix string) []store.Storable {
	infos, err := os.ReadDir(filepath.Join(fs.categoryDir(cat), shelf))
	if err != nil {
		return nil
	}
	var blocks []store.Storable
	for _, info := range infos {
		name := info.Name()
		if !info.IsDir() || strings.HasPrefix(name, ".") || !strings.HasPrefix(name, prefix) {
			continue
		}
		key := shelf + "/" + name
		since := fs.reading()
		dm, err := readMetaJSONFromPath(fs.metaPath(cat, key))
		if err != nil || dm.Type != store.TypeBlock {
			continue
		}
		if s := fs.buildDocStorable(cat, key, dm, since); s != nil {
			blocks = append(blocks, s)
		}
	}
	return blocks
}

// scanFolderNode reads a folder directory and returns a fileFolderStorable
// whose Owns list contains every child Sieve node (recursive).
func (fs *FileStore) scanFolderNode(cat store.Category, dirKey string) (*fileFolderStorable, error) {
	dirPath := filepath.Join(fs.categoryDir(cat), dirKey)
	infos, err := os.ReadDir(dirPath)
	if err != nil {
		return nil, err
	}

	var folderUUID string
	if meta, err := readFolderMetaJSONFromPath(filepath.Join(dirPath, ".meta")); err == nil {
		folderUUID = meta.UUID
	}

	var owns []store.Storable
	for _, info := range infos {
		if !info.IsDir() {
			continue
		}
		name := info.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}

		childKey := dirKey + "/" + name
		childMetaPath := filepath.Join(dirPath, name, ".meta")
		metaType, err := readMetaType(childMetaPath)
		if err != nil {
			continue
		}

		switch {
		case fs.holdsContent(metaType):
			since := fs.reading()
			dm, err := readMetaJSONFromPath(childMetaPath)
			if err != nil {
				continue
			}
			s := fs.buildDocStorable(cat, childKey, dm, since)
			if s != nil {
				owns = append(owns, s)
			}
		case metaType == store.TypeFolder:
			sub, err := fs.scanFolderNode(cat, childKey)
			if err == nil && sub != nil {
				owns = append(owns, sub)
			}
		}
	}

	return &fileFolderStorable{
		fileStorable: fileStorable{
			key:      folderUUID,
			path:     dirKey,
			category: cat,
			extRef:   fs.externalRef(cat, dirKey),
			root:     fs.rootOf(cat, dirKey),
		},
		owns: owns,
	}, nil
}

// buildDocStorable constructs a fileMetaStorable from a pre-read docMeta and
// registers it in the UUID index. Versions are always loaded — every access
// goes through the cache, so the cost is paid once per List call. since is the
// mark the caller took before it read dm, and what is returned is what the
// index then holds (indexRead).
func (fs *FileStore) buildDocStorable(cat store.Category, key string, dm *docMeta, since readMark) store.Storable {
	body, _ := os.ReadFile(fs.contentPath(cat, key, dm.UUID, dm.Type))
	// The body read is what is stored, whoever wrote it: a file changed behind
	// the store's back leaves the hash its .meta was stamped with stale.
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
	return fs.indexRead(dm.UUID, s, since)
}

// scanDocAssets scans a document directory for co-located asset files and
// returns them as AssetStorables. Skips .meta, the content file, dot-dirs, and
// any directory entries.
func (fs *FileStore) scanDocAssets(cat store.Category, key, uuid, contentType string) []store.Storable {
	dir := fs.docDir(cat, key)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	contentFile := fs.contentFileName(uuid, contentType)
	var assets []store.Storable
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if e.Name() == ".meta" || e.Name() == contentFile {
			continue
		}
		// Any remaining file is treated as an asset.
		asset, err := fs.newAssetStorable(e.Name(), key+"/"+e.Name(), cat, filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		assets = append(assets, asset)
	}
	return assets
}

// scanFolder is the legacy folder scan used by CreateOrLoadFolder and
// LoadFolder. It reads a single-level directory and returns a folder storable.
func (fs *FileStore) scanFolder(cat store.Category, dirKey string) (*fileFolderStorable, error) {
	return fs.scanFolderNode(cat, dirKey)
}
