package filestore

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"sieve/logger"
	"sieve/store"
)

// The folder of the filed notes, under the root: libraryFolder, and
// oldLibraryFolder in a library below version 2.
const (
	libraryFolder    = "documents"
	oldLibraryFolder = "store"
)

// migrationStep brings a library from the version below its own to version.
//
// run may be run again over a library it was interrupted on or failed on, so it
// leaves alone what it has already done.
//
// perItem is true of a step whose failure leaves each item it failed on where it
// was and every other note readable: the library opens without it.
type migrationStep struct {
	version int
	name    string
	perItem bool
	run     func(categories []store.Category) error
}

// migrationSteps are the steps of the store's layout in version order. A new
// layout is a new step at the end; a step that has been released never changes
// its number.
func (fs *FileStore) migrationSteps() []migrationStep {
	return []migrationStep{
		{version: 1, name: "document-as-directory", perItem: true, run: fs.migrateToDocumentDirectories},
		{version: 2, name: "library-folder-documents", run: fs.renameLibraryFolder},
	}
}

// RunMigrationIfNeeded runs, in order, every migration step above the version
// the library's marker records, over categories. The marker alone decides: what
// files lie in the library does not.
//
// The marker is written before a step as "partial" and after it as "complete".
// A step that was interrupted or that fails leaves it "partial", and the next
// call runs that step again. When a perItem step fails its failure is logged and
// the steps after it still run, but the marker stays at it, so they are run again
// with it. Any other failure stops the steps after it and is returned.
//
// An error means the library is not laid out as this build reads it, and must
// not be opened: a category read then may look empty while its notes lie
// elsewhere. A library whose old folder still holds something after every step
// is such a library.
func (fs *FileStore) RunMigrationIfNeeded(categories []store.Category) error {
	m, err := fs.readStoreMarker()
	if err != nil {
		return err
	}
	reached, held := m.reached(), false
	for _, step := range fs.migrationSteps() {
		if step.version <= reached {
			continue
		}
		logger.Info("filestore: running migration", "version", step.version, "name", step.name, "root", fs.root)
		if !held {
			m.Version, m.Migration = step.version, migrationPartial
			if err := fs.writeStoreMarker(m); err != nil {
				return err
			}
		}
		err := step.run(categories)
		if err != nil && !step.perItem {
			return fmt.Errorf("filestore: migration %d (%s): %w", step.version, step.name, err)
		}
		if err != nil {
			logger.Warn("filestore: migration left something undone, and runs again at the next open", "version", step.version, "name", step.name, "root", fs.root, "err", err)
			held = true
		}
		if held {
			continue
		}
		m.Migration = migrationComplete
		if err := fs.writeStoreMarker(m); err != nil {
			return err
		}
	}
	return fs.oldLibraryFolderIsEmpty()
}

// renameLibraryFolder makes the old library folder the library folder, by one
// rename, so the notes are whole in one or the other whenever it is cut short.
// An empty library folder gives way. When both hold something nothing is moved
// and the error names them.
func (fs *FileStore) renameLibraryFolder([]store.Category) error {
	from, to := filepath.Join(fs.root, oldLibraryFolder), filepath.Join(fs.root, libraryFolder)
	if _, err := os.Lstat(from); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	held, err := os.ReadDir(to)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if len(held) > 0 {
		return fs.oldLibraryFolderIsEmpty()
	}
	if err := os.Remove(to); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Rename(from, to)
}

// oldLibraryFolderIsEmpty is nil when the old library folder is not there or
// holds nothing, and otherwise an error that says what to do about it.
func (fs *FileStore) oldLibraryFolderIsEmpty() error {
	from := filepath.Join(fs.root, oldLibraryFolder)
	held, err := os.ReadDir(from)
	if os.IsNotExist(err) || (err == nil && len(held) == 0) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("notes are kept in %s now, and %s still holds something: move what you want to keep into %s, then remove %s",
		libraryFolder, from, libraryFolder, oldLibraryFolder)
}

// migrateToDocumentDirectories turns each loose {name}.md at the root of a
// category, or one folder down, into a document directory. The library is
// migrated in whichever of its folders is there. A file that cannot be migrated
// stays where it is and does not stop the rest; the failures are returned
// together.
func (fs *FileStore) migrateToDocumentDirectories(categories []store.Category) error {
	var failures []error
	for _, cat := range categories {
		if cat.Key == libraryFolder {
			if _, err := os.Stat(filepath.Join(fs.root, oldLibraryFolder)); err == nil {
				cat.Key = oldLibraryFolder
			}
		}
		failures = append(failures, fs.migrateCategory(cat))
	}
	return errors.Join(failures...)
}

func (fs *FileStore) migrateCategory(cat store.Category) error {
	catDir := fs.categoryDir(cat)
	var failures []error
	migrate := func(mdPath string) {
		if err := fs.migrateDocument(cat, mdPath); err != nil {
			failures = append(failures, fmt.Errorf("migrate %s: %w", mdPath, err))
		}
	}

	// Migrate top-level .md files.
	topMatches, _ := filepath.Glob(filepath.Join(catDir, "*.md"))
	for _, mdPath := range topMatches {
		migrate(mdPath)
	}

	// Migrate one level of sub-folders.
	entries, _ := os.ReadDir(catDir)
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		subDir := filepath.Join(catDir, e.Name())

		if err := fs.ensureFolderMeta(cat, e.Name()); err != nil {
			failures = append(failures, err)
		}

		subMatches, _ := filepath.Glob(filepath.Join(subDir, "*.md"))
		for _, mdPath := range subMatches {
			if !fs.belongsToDocumentDir(mdPath) {
				migrate(mdPath)
			}
		}
	}

	return errors.Join(failures...)
}

// belongsToDocumentDir reports whether the file at path is part of the document
// whose directory it lies in: its content file or a migrated asset, each named
// from the uuid in the directory's .meta.
func (fs *FileStore) belongsToDocumentDir(path string) bool {
	dm, err := readMetaJSONFromPath(filepath.Join(filepath.Dir(path), ".meta"))
	return err == nil && dm.UUID != "" && strings.HasPrefix(filepath.Base(path), dm.UUID)
}

func (fs *FileStore) migrateDocument(cat store.Category, mdPath string) error {
	// 1. Read and parse the legacy .md file.
	data, err := os.ReadFile(mdPath)
	if err != nil {
		return err
	}
	meta, body, err := parseFrontmatter(data)
	if err != nil {
		// Best-effort: treat entire file as body with empty meta.
		meta = map[string]string{}
		body = data
	}

	if meta["uuid"] == "" {
		meta["uuid"] = newUUID()
	}
	if meta["created"] == "" {
		meta["created"] = time.Now().Format("2006-01-02T15:04:05")
	}
	if meta["modified"] == "" {
		meta["modified"] = time.Now().Format("2006-01-02T15:04:05")
	}

	uuid := meta["uuid"]
	name := strings.TrimSuffix(filepath.Base(mdPath), ".md")
	docDir := filepath.Join(filepath.Dir(mdPath), name)

	// Skip if already migrated.
	if _, err := os.Stat(filepath.Join(docDir, ".meta")); err == nil {
		return nil
	}

	// 2. Create document directory.
	if err := os.MkdirAll(docDir, 0o755); err != nil {
		return err
	}

	// 3. Write .meta.
	dm := mapToDocMeta(meta)
	dm.Type = store.TypeDocument
	dm.Names = []nameEntry{{Name: name, From: meta["created"]}}
	if err := writeMetaJSONToPath(filepath.Join(docDir, ".meta"), dm); err != nil {
		return err
	}

	// 4. Write {uuid}.md (body only).
	newBody := body

	// 5. Find and move assets from shared .assets/ to the document directory.
	catDir := filepath.Dir(mdPath)
	if filepath.Base(catDir) != cat.Key {
		// We're in a sub-folder; assets are in catDir/../.assets/
		catDir = filepath.Dir(catDir)
	}
	assetsDir := filepath.Join(catDir, ".assets")
	assetPattern := filepath.Join(assetsDir, name+"-*")
	assetMatches, _ := filepath.Glob(assetPattern)
	for _, assetPath := range assetMatches {
		base := filepath.Base(assetPath)
		suffix := strings.TrimPrefix(base, name+"-")
		newFilename := uuid + "-" + suffix
		destPath := filepath.Join(docDir, newFilename)
		if err := os.Rename(assetPath, destPath); err != nil {
			logger.Error("filestore: migrate asset %s: %v", assetPath, err)
			continue
		}
		// A body reference is a store-root relative path before and after: the
		// asset's ExternalRef.
		oldRef := cat.Key + "/.assets/" + base
		newRef := fs.rootRelative(destPath)
		newBody = bytes.ReplaceAll(newBody, []byte(oldRef), []byte(newRef))
	}

	if err := writeAtomic(filepath.Join(docDir, uuid+".md"), newBody); err != nil {
		return err
	}

	// 6. Move snapshots from category .history/ to docDir/.history/.
	histSrc := filepath.Join(catDir, ".history")
	histDst := filepath.Join(docDir, ".history")
	_ = os.MkdirAll(histDst, 0o755)
	snapPattern := filepath.Join(histSrc, uuid+".*.md")
	snapMatches, _ := filepath.Glob(snapPattern)
	for _, snap := range snapMatches {
		snapData, err := os.ReadFile(snap)
		if err != nil {
			continue
		}
		// Strip frontmatter from snapshot; store body only.
		_, snapBody, err := parseFrontmatter(snapData)
		if err != nil {
			snapBody = snapData
		}
		dst := filepath.Join(histDst, filepath.Base(snap))
		_ = os.WriteFile(dst, snapBody, 0o644)
		// Remove old snapshot from shared history.
		_ = os.Remove(snap)
	}

	// 7. Remove original .md file.
	return os.Remove(mdPath)
}

// MoveFromMachineFolder moves what this host's machine folder holds for cat,
// {root}/{hostname}/{cat.Key}/, to where a Shared cat lays it out, and returns how
// many storables it moved. It is for a category that was Isolated and is Shared
// now; for an Isolated cat the machine folder is its directory and nothing moves.
//
// Each storable directory moves whole, by one rename, with its assets and
// history, to the directory it would be created in under cat (a block onto the
// shelf of its kind). A directory whose .meta cannot be read, that holds no
// content, whose place cannot be derived or whose target already exists stays
// where it is and is logged; nothing is deleted or overwritten, and one failure
// does not stop the rest. The machine folder of cat is removed once it is empty.
// Another host's machine folder is never read.
func (fs *FileStore) MoveFromMachineFolder(cat store.Category) int {
	if cat.Isolation != store.Shared {
		return 0
	}
	return fs.moveDirsIn(filepath.Join(fs.root, fs.hostname, cat.Key), cat)
}

// MoveFolder moves every storable directory in folder of from, {from}/{folder}/,
// to where to lays it out, and returns how many it moved.
//
// Each moves by MoveFromMachineFolder's rule: whole, by one rename, with its
// assets and any .history directory, to the directory it would be created in
// under to; a directory whose .meta cannot be read, that holds no content, whose
// place cannot be derived or whose target already exists stays where it is and is
// logged; nothing is deleted or overwritten, and one failure does not stop the
// rest. The folder is removed once it is empty. A folder that does not name one
// directory, or a from laid out in to's own directory, moves nothing.
func (fs *FileStore) MoveFolder(from store.Category, folder string, to store.Category) int {
	if !fs.isDirName(folder) || fs.categoryDir(from) == fs.categoryDir(to) {
		return 0
	}
	return fs.moveDirsIn(filepath.Join(fs.categoryDir(from), folder), to)
}

// moveDirsIn moves each visible directory in dir into to by moveStorableDir,
// removes dir once it is empty, and returns how many it moved.
func (fs *FileStore) moveDirsIn(dir string, to store.Category) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !os.IsNotExist(err) {
			logger.Warn("filestore: cannot read a directory to move out of", "dir", dir, "err", err)
		}
		return 0
	}
	moved := 0
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if fs.moveStorableDir(filepath.Join(dir, e.Name()), to) {
			moved++
		}
	}
	if err := os.Remove(dir); err == nil {
		logger.Info("filestore: emptied and removed", "dir", dir)
	}
	if moved > 0 {
		logger.Info("filestore: moved storables", "from", dir, "category", to.Key, "moved", moved)
	}
	return moved
}

// moveStorableDir moves the storable directory src into to, reporting whether it
// moved.
func (fs *FileStore) moveStorableDir(src string, to store.Category) bool {
	dm, err := readMetaJSONFromPath(filepath.Join(src, ".meta"))
	if err != nil {
		logger.Warn("filestore: left where it is: unreadable .meta", "dir", src, "err", err)
		return false
	}
	if !fs.holdsContent(dm.Type) {
		logger.Warn("filestore: left where it is: holds no content", "dir", src, "type", dm.Type)
		return false
	}
	key, err := fs.contentDirKey(to, filepath.Base(src), dm.Type, dm.Kind)
	if err != nil {
		logger.Warn("filestore: left where it is", "dir", src, "err", err)
		return false
	}
	dst := fs.docDir(to, key)
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		logger.Warn("filestore: left where it is: target exists", "dir", src, "target", dst, "err", err)
		return false
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		logger.Warn("filestore: left where it is", "dir", src, "err", err)
		return false
	}
	if err := os.Rename(src, dst); err != nil {
		logger.Warn("filestore: left where it is", "dir", src, "err", err)
		return false
	}
	fs.indexDel(dm.UUID)
	return true
}

// Retype makes every storable of type from whose .meta kind is kind, in categories at any folder
// depth, a storable of type to, and returns how many it retyped. It is a migration of the store's
// own, run at startup before anything reads what it retypes; nothing else changes a type.
//
// Each storable is retyped where it lies, one at a time: its content file, and each snapshot of
// it, is renamed to the name to gives it, and then its .meta's type is rewritten. A storable whose
// content file already has to's name and whose .meta still says from, as a retype cut short leaves
// it, has its .meta rewritten alone. A storable already of type to is not listed and is left
// alone. One whose content file cannot be renamed, whose .meta cannot be written, or that holds
// content under both names, keeps its type and is logged, and the rest go on; a block on its
// kind's shelf is never retyped, since only a block is listed from a shelf. A to that holds no
// content retypes nothing.
func (fs *FileStore) Retype(categories []store.Category, from, kind, to string) int {
	if !fs.holdsContent(from) || !fs.holdsContent(to) || from == to {
		return 0
	}
	listed, err := fs.ListFrom(categories, "")
	if err != nil {
		logger.Error("filestore: listing storables to retype", "err", err)
		return 0
	}
	retyped := 0
	for len(listed) > 0 {
		item := listed[0]
		listed = listed[1:]
		if folder, ok := item.(*fileFolderStorable); ok {
			listed = append(listed, folder.owns...)
			continue
		}
		ms, ok := item.(*fileMetaStorable)
		if !ok || ms.contentType != from || ms.meta[store.MetaKeyKind] != kind {
			continue
		}
		if key, err := fs.contentDirKey(ms.category, filepath.Base(ms.path), from, kind); err != nil || key != filepath.Base(ms.path) {
			logger.Warn("filestore: left as it is: a block on its kind's shelf", "uuid", ms.key, "type", from)
			continue
		}
		if err := fs.retype(ms.category, ms.path, to); err != nil {
			logger.Error("filestore: could not retype a storable", "uuid", ms.key, "from", from, "to", to, "err", err)
			continue
		}
		logger.Info("filestore: retyped a storable", "uuid", ms.key, "from", from, "to", to)
		retyped++
	}
	return retyped
}

// retype makes the storable whose directory is key in cat a storable of type to, as Retype does.
func (fs *FileStore) retype(cat store.Category, key, to string) error {
	dm, err := readMetaJSONFromPath(fs.metaPath(cat, key))
	if err != nil {
		return err
	}
	was := fs.contentPath(cat, key, dm.UUID, dm.Type)
	now := fs.contentPath(cat, key, dm.UUID, to)
	_, wasErr := os.Stat(was)
	_, nowErr := os.Stat(now)
	switch {
	case wasErr == nil && nowErr == nil:
		return fmt.Errorf("content under both %s and %s", filepath.Base(was), filepath.Base(now))
	case wasErr == nil:
		if err := os.Rename(was, now); err != nil {
			return err
		}
	case !os.IsNotExist(wasErr):
		return wasErr
	}
	snapshots, _ := filepath.Glob(filepath.Join(fs.historyDir(cat, key), dm.UUID+".*"+fs.contentExtension(dm.Type)))
	for _, snapshot := range snapshots {
		if err := os.Rename(snapshot, strings.TrimSuffix(snapshot, fs.contentExtension(dm.Type))+fs.contentExtension(to)); err != nil {
			return err
		}
	}
	dm.Type = to
	if err := writeMetaJSONToPath(fs.metaPath(cat, key), dm); err != nil {
		return err
	}
	fs.indexDel(dm.UUID)
	return nil
}
