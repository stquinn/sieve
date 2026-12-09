package filestore

import (
	"os"
	"path/filepath"
	"strings"

	"sieve/store"
)

// Changes reads what each of paths, absolute paths under the root that a
// watcher saw change on disk, is to the storable it belongs to: one Change per
// storable and part, in the order first seen. A path in no storable, inside a
// directory the store keeps for itself (dot-named, such as a container's
// versions), or naming a file being written beside its target is no change.
//
// The index is kept as the disk now is for what a change makes or removes: a
// container it did not hold is indexed, and one gone from disk is forgotten. A
// container the store wrote itself is already indexed and already forgotten,
// so its own create or delete is no ChangedCreated or ChangedRemoved; its own
// write of content or .meta is a ChangedContent or ChangedMeta like any other.
func (fs *FileStore) Changes(paths []string) []store.Change {
	var out []store.Change
	seen := map[string]bool{}
	for _, path := range paths {
		for _, change := range fs.changesAt(filepath.Clean(path)) {
			key := change.UUID + "\x00" + string(change.Part)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, change)
		}
	}
	return out
}

// changesAt is what path changing is.
func (fs *FileStore) changesAt(path string) []store.Change {
	info, err := os.Stat(path)
	if err != nil {
		if removed := fs.removedAt(path); len(removed) > 0 {
			return removed
		}
		return fs.changeIn(filepath.Dir(path), filepath.Base(path))
	}
	if info.IsDir() {
		return fs.changeIn(path, "")
	}
	return fs.changeIn(filepath.Dir(path), filepath.Base(path))
}

// changeIn is what name, an entry of dir ("" for dir itself), changing is to
// the storable whose directory is dir or the nearest one above it.
func (fs *FileStore) changeIn(dir, name string) []store.Change {
	if strings.HasSuffix(name, ".tmp") {
		return nil
	}
	for d, rel := dir, name; fs.inside(d); d, rel = filepath.Dir(d), filepath.Join(filepath.Base(d), rel) {
		since := fs.reading()
		dm, err := readMetaJSONFromPath(filepath.Join(d, ".meta"))
		if err != nil {
			continue
		}
		if dm.Type == store.TypeFolder {
			if rel == "" || rel == ".meta" {
				return []store.Change{{Part: store.ChangedFolder}}
			}
			return nil
		}
		if !fs.holdsContent(dm.Type) || dm.UUID == "" {
			return nil
		}
		return fs.changeOf(d, dm, rel, since)
	}
	return nil
}

// changeOf is what rel, a path relative to the directory d of the container dm
// describes ("" for d itself), changing is. since is the mark taken before dm
// was read.
func (fs *FileStore) changeOf(d string, dm *docMeta, rel string, since readMark) []store.Change {
	if strings.HasPrefix(rel, ".") && rel != ".meta" {
		return nil
	}
	if !fs.indexed(dm.UUID) {
		cat, dk, ok := fs.locate(d)
		if !ok {
			return nil
		}
		fs.buildDocStorable(cat, dk, dm, since)
		return []store.Change{{UUID: dm.UUID, Part: store.ChangedCreated}}
	}
	switch rel {
	case "", ".meta":
		return []store.Change{{UUID: dm.UUID, Part: store.ChangedMeta}}
	case fs.contentFileName(dm.UUID, dm.Type):
		return []store.Change{{UUID: dm.UUID, Part: store.ChangedContent}}
	}
	return []store.Change{{UUID: dm.UUID, Part: store.ChangedAsset}}
}

// removedAt is every indexed container whose directory is path or lies under
// it and is gone from disk, each forgotten by the index; a folder of the index
// whose directory is path and is gone is a ChangedFolder.
func (fs *FileStore) removedAt(path string) []store.Change {
	var out []store.Change
	var gone []string
	fs.indexMu.RLock()
	for uuid, s := range fs.uuidIndex {
		dir := ""
		switch v := s.(type) {
		case *fileMetaStorable:
			dir = fs.docDir(v.category, v.path)
		case *fileFolderStorable:
			dir = fs.docDir(v.category, v.path)
		default:
			continue
		}
		if dir != path && !strings.HasPrefix(dir, path+string(filepath.Separator)) {
			continue
		}
		if _, err := os.Stat(dir); err == nil {
			continue
		}
		gone = append(gone, uuid)
		if ms, ok := s.(*fileMetaStorable); ok {
			out = append(out, store.Change{UUID: uuid, Part: store.ChangedRemoved, Was: ms})
		} else if dir == path {
			out = append(out, store.Change{Part: store.ChangedFolder})
		}
	}
	fs.indexMu.RUnlock()
	fs.ForgetUUIDs(gone)
	return out
}

// indexed reports whether the index holds uuid, without scanning the disk.
func (fs *FileStore) indexed(uuid string) bool {
	fs.indexMu.RLock()
	defer fs.indexMu.RUnlock()
	_, ok := fs.uuidIndex[uuid]
	return ok
}

// inside reports whether path lies under the root, the root itself excluded.
func (fs *FileStore) inside(path string) bool {
	return strings.HasPrefix(path, fs.root+string(filepath.Separator))
}
