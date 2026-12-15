package services

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"sieve/logger"
	"sieve/sieve/domain"
	"sieve/store"
)

// stateValue is what a state file holds: a value that copies itself whole and
// encodes itself as the file's body.
type stateValue[T any] interface {
	Clone() T
	Marshal() ([]byte, error)
}

// stateFile is one file in the State category and the value parsed from it,
// held once read. The held value is never changed in place: update replaces it,
// and only after the file is written, so it is always what the file holds.
type stateFile[T stateValue[T]] struct {
	st  store.Store
	key string
	// parse reads a body; nil is a missing file, and answers the default.
	parse func([]byte) T
	// seed is whether a missing file is written with the default when first read.
	seed bool
	// written hears each write update makes, with the value stored before it and
	// the value stored now; nil hears none.
	written func(before, after T)

	// writes is held across update's read, change and write.
	writes sync.Mutex
	// mu guards held.
	mu   sync.RWMutex
	held *T
}

// load is the value as stored, the caller's own. A file that cannot be read is
// logged and answered as the default.
func (f *stateFile[T]) load() T {
	v, err := f.stored()
	if err != nil {
		logger.Error("StateService: could not read state", "key", f.key, "err", err)
		return f.parse(nil)
	}
	return v.Clone()
}

// update runs edit on a copy of the value as stored and, when edit changed it,
// writes the file and then holds what was written, all under writes, and then
// tells written. It answers the value as stored afterwards, the caller's own. A
// failed write changes nothing held, tells nothing and answers the zero value
// with the error.
func (f *stateFile[T]) update(edit func(*T)) (T, error) {
	before, after, err := f.write(edit)
	if err != nil || before == nil {
		return after, err
	}
	if f.written != nil {
		f.written(*before, after.Clone())
	}
	return after, nil
}

// write is update's change under writes: the value stored before, which is nil
// when edit changed nothing and nothing was written, and the value stored now.
func (f *stateFile[T]) write(edit func(*T)) (*T, T, error) {
	var zero T
	f.writes.Lock()
	defer f.writes.Unlock()
	current, err := f.stored()
	if err != nil {
		return nil, zero, err
	}
	before, err := current.Marshal()
	if err != nil {
		return nil, zero, fmt.Errorf("state %s: %w", f.key, err)
	}
	changed := current.Clone()
	edit(&changed)
	data, err := changed.Marshal()
	if err != nil {
		return nil, zero, fmt.Errorf("state %s: %w", f.key, err)
	}
	if bytes.Equal(before, data) {
		return nil, current.Clone(), nil
	}
	if _, err := f.st.CreateText(domain.State, f.key, data); err != nil {
		return nil, zero, fmt.Errorf("state %s: write: %w", f.key, err)
	}
	written := f.parse(data)
	f.mu.Lock()
	f.held = &written
	f.mu.Unlock()
	was := current.Clone()
	return &was, written.Clone(), nil
}

// stored is the held value, reading the file the first time. The answer is
// shared with every other caller and must not be changed. A missing file is
// the default, written first when seed is set; a file that cannot be read is
// an error and is not held, so the next call reads it again.
func (f *stateFile[T]) stored() (T, error) {
	f.mu.RLock()
	if f.held != nil {
		defer f.mu.RUnlock()
		return *f.held, nil
	}
	f.mu.RUnlock()

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.held != nil {
		return *f.held, nil
	}
	item, err := f.st.Load(domain.State, f.key)
	switch {
	case err == nil:
		v := f.parse(item.Body())
		f.held = &v
	case f.missing(err):
		v := f.parse(nil)
		if f.seed {
			f.writeDefault(v)
		}
		f.held = &v
	default:
		var zero T
		return zero, fmt.Errorf("state %s: read: %w", f.key, err)
	}
	return *f.held, nil
}

// writeDefault writes v as the file's first body; a failure is logged, since a
// missing file already reads as the default it would have held.
func (f *stateFile[T]) writeDefault(v T) {
	data, err := v.Marshal()
	if err == nil {
		_, err = f.st.CreateText(domain.State, f.key, data)
	}
	if err != nil {
		logger.Warn("StateService: could not write the default state", "key", f.key, "err", err)
	}
}

// missing reports whether err is the store's answer for a file that does not exist.
func (f *stateFile[T]) missing(err error) bool {
	return errors.Is(err, os.ErrNotExist) || strings.Contains(err.Error(), "not found")
}
