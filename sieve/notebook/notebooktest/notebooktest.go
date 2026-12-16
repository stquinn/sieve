// Package notebooktest stores notebooks for tests outside package notebook. A notebook is made only
// when a tablet's note first syncs, which such a test does not run, so it stores one as that sync
// would and reads it back through the notebook service.
package notebooktest

import (
	"fmt"
	"maps"

	"sieve/ident"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/notebook"
	"sieve/store"
)

// Create stores in st a notebook of no pages, in domain.DigitalInk, whose .meta holds its uuid, the
// facts facts returns for that uuid (domain.NotebookFacts.Meta) and the counts of its pages, and
// returns it as notebooks loads it. notebooks is a service over st, which has prepared
// domain.DigitalInk. Nobody is told of the write.
func Create(st store.Store, notebooks notebook.NotebookService, facts func(uuid string) map[string]string) (*domain.Notebook, error) {
	id := ident.New()
	body, err := block.NewNotebookCodec().Encode(nil)
	if err != nil {
		return nil, err
	}
	meta := map[string]string{}
	maps.Copy(meta, facts(id))
	maps.Copy(meta, domain.NewNotebook(nil, nil, nil).PageCounts())
	meta["uuid"] = id
	if _, err := st.CreateTyped(domain.DigitalInk, id, store.TypeNotebook, meta, body); err != nil {
		return nil, err
	}
	return notebooks.Load(id)
}

// Describe writes d into the stored .meta of notebook uuid as its description of its tablet's log
// at seq, keeping its name when who names it is Kept, as the namer's description is kept, and
// returns the notebook as notebooks loads it. notebooks is a service over st. Nobody is told of the
// write.
func Describe(st store.Store, notebooks notebook.NotebookService, uuid string, d domain.NoteMetadata, seq uint32) (*domain.Notebook, error) {
	cached, err := st.LoadByUUID(uuid)
	if err != nil {
		return nil, err
	}
	loaded, err := st.Load(cached.Category(), uuid)
	if err != nil {
		return nil, err
	}
	ms, ok := loaded.(store.MetaStorable)
	if !ok {
		return nil, fmt.Errorf("%s holds no .meta", uuid)
	}
	meta := maps.Clone(ms.Meta())
	d.WriteTo(domain.NewDocumentMeta(meta, func(map[string]string) {}), domain.NotebookMeta(meta).NamedBy().Kept(), uint64(seq))
	ms.SetMeta(meta)
	if _, err := st.SaveMeta(ms); err != nil {
		return nil, err
	}
	return notebooks.Load(uuid)
}
