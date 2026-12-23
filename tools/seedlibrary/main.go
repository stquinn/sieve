// Command seedlibrary fills a Sieve library with folders, notes, buffers and chats, through the
// services Sieve writes them with. The library is made when the folder is empty. It asks no AI: a
// note is filed as a filing's recommendation has it filed.
//
//	echo '[{"kind":"note","folder":"projects/go","name":"Generics","text":"words"}]' \
//	  | go run ./tools/seedlibrary /tmp/library
//
// It prints the uuid of each item in the order given, "" for a folder, as a JSON list. Run it on a
// throwaway library, never on one in use.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"sieve/config"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/services"
)

// folderKind is the kind of an item that is a folder: Name is its path.
const folderKind = "folder"

// item is one thing to make.
type item struct {
	// Kind is a container kind (note, buffer or chat) or folderKind.
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Folder is the path a note is filed in, "" for the library itself.
	Folder string `json:"folder"`
	// Text is a document's body, as markdown.
	Text string `json:"text"`
	// Summary and Tags are what a note's filing says of it.
	Summary string   `json:"summary"`
	Tags    []string `json:"tags"`
	// Files are kept beside a note, buffer or chat: their bytes, base64 in the JSON, by name.
	Files map[string][]byte `json:"files"`
}

// noRecents keeps no list of libraries.
type noRecents struct{}

func (noRecents) Recent() []services.Library { return nil }
func (noRecents) AddRecent(services.Library) {}
func (noRecents) LastUsed() string           { return "" }
func (noRecents) SetLastUsed(string)         {}

// seeder makes items in one open library.
type seeder struct {
	documents *services.DocumentService
	chats     *services.ChatService
	assets    *services.AssetService
}

// newSeeder is the seeder of lib.
func newSeeder(lib services.Library) (*seeder, error) {
	registry := block.NewRegistry()
	registry.Register(processors.NewProseProcessor(registry))
	documents, err := services.NewDocumentService(lib.Store(), block.NewDocumentCodec(registry), nil)
	if err != nil {
		return nil, err
	}
	chats, err := services.NewChatService(lib.Store(), block.NewChatCodec(registry), nil)
	if err != nil {
		return nil, err
	}
	return &seeder{documents: documents, chats: chats, assets: services.NewAssetService(lib.Store(), "")}, nil
}

// make makes i and returns its uuid.
func (s *seeder) make(i item) (string, error) {
	switch i.Kind {
	case folderKind:
		return "", s.documents.NewFolder(i.Name)
	case string(domain.ChatKind):
		chat, err := s.chats.New(domain.ChatKind)
		if err != nil {
			return "", err
		}
		_, err = s.chats.Rename(chat.UUID(), i.Name)
		return chat.UUID(), err
	case string(domain.KindBuffer), string(domain.KindNote):
		return s.document(i)
	default:
		return "", fmt.Errorf("no such kind %q", i.Kind)
	}
}

// document makes the buffer i, and files it when i is a note.
func (s *seeder) document(i item) (string, error) {
	made, err := s.documents.New(domain.KindBuffer)
	if err != nil {
		return "", err
	}
	uuid := made.UUID()
	if i.Text != "" {
		doc, err := s.documents.LoadByUUID(uuid)
		if err != nil {
			return "", err
		}
		doc.SetBody([]byte(i.Text))
		if _, err := s.documents.Save(doc); err != nil {
			return "", err
		}
	}
	if _, err := s.documents.Rename(uuid, i.Name); err != nil {
		return "", err
	}
	if i.Kind == string(domain.KindBuffer) {
		return uuid, nil
	}
	filing := &domain.FilingRecommendation{Keep: true, Title: i.Name, Filename: i.Name, Folder: i.Folder, Summary: i.Summary, Tags: i.Tags}
	if _, err := s.documents.UpdateAiMetadata(uuid, filing, "seedlibrary"); err != nil {
		return "", err
	}
	_, err = s.documents.File(uuid)
	return uuid, err
}

// keep keeps files beside container uuid.
func (s *seeder) keep(uuid string, files map[string][]byte) error {
	for name, data := range files {
		if _, err := s.assets.Mint(uuid, name, data); err != nil {
			return fmt.Errorf("file %q: %w", name, err)
		}
	}
	return nil
}

// run makes the items in reads in the library at path and writes their uuids to out.
func run(path string, in io.Reader, out io.Writer) error {
	var items []item
	if err := json.NewDecoder(in).Decode(&items); err != nil {
		return fmt.Errorf("items: %w", err)
	}
	lib, err := services.NewLibraryService(noRecents{}, config.Recorder{}.ValidateStore).Open(path)
	if err != nil {
		return err
	}
	defer lib.Close()
	s, err := newSeeder(lib)
	if err != nil {
		return err
	}
	uuids := make([]string, 0, len(items))
	for _, i := range items {
		uuid, err := s.make(i)
		if err == nil {
			err = s.keep(uuid, i.Files)
		}
		if err != nil {
			return fmt.Errorf("%s %q: %w", i.Kind, i.Name, err)
		}
		uuids = append(uuids, uuid)
	}
	return json.NewEncoder(out).Encode(uuids)
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: seedlibrary <library folder> < items.json")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "seedlibrary:", err)
		os.Exit(1)
	}
}
