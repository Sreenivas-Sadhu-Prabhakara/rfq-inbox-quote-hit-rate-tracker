package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/sreenivas-sadhu-prabhakara/rfq-inbox-quote-hit-rate-tracker/internal/rfq"
)

// Store keeps the book in memory and in one JSON file, with the drawings in a
// folder beside it.
type Store struct {
	mu   sync.RWMutex
	path string
	book *rfq.Book
	disk []byte // the file as this program last read or wrote it
}

// OpenStore loads the data file, or starts an empty book if there is none yet.
// A file that is there but cannot be read is an error, never an empty book.
func OpenStore(path string) (*Store, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("data file %s: %w", path, err)
	}
	s := &Store{path: absolute, book: rfq.New()}
	raw, err := os.ReadFile(absolute)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not read the data file: %w", err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, fmt.Errorf("the data file %s is empty: put back a backup copy, or delete it to start again", absolute)
	}
	book := new(rfq.Book)
	if err := json.Unmarshal(raw, book); err != nil {
		return nil, fmt.Errorf("the data file %s is damaged: %w", absolute, err)
	}
	if book.Version != 1 {
		return nil, fmt.Errorf("the data file %s is not from this version of the tool", absolute)
	}
	s.book, s.disk = book, raw
	return s, nil
}

// Path is where the data file lives.
func (s *Store) Path() string { return s.path }

// FilesDir is where the drawings live.
func (s *Store) FilesDir() string { return strings.TrimSuffix(s.path, ".json") + "-files" }

// Read runs fn on the book. fn must not change it.
func (s *Store) Read(fn func(b *rfq.Book)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s.book)
}

// Write runs fn on a copy of the book and keeps the copy only once it is safely
// on disk, so a full disk cannot leave the screen showing something that was
// never saved.
func (s *Store) Write(fn func(b *rfq.Book) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := json.Marshal(s.book)
	if err != nil {
		return err
	}
	next := new(rfq.Book)
	if err := json.Unmarshal(raw, next); err != nil {
		return err
	}
	if err := fn(next); err != nil {
		return err
	}
	if err := s.save(next); err != nil {
		return &saveError{err}
	}
	s.book = next
	return nil
}

// saveError marks a failure of the disk, as opposed to a refused entry.
type saveError struct{ err error }

func (e *saveError) Error() string { return "NOT SAVED: " + e.err.Error() }
func (e *saveError) Unwrap() error { return e.err }

func (s *Store) save(b *rfq.Book) error {
	now, err := os.ReadFile(s.path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if !bytes.Equal(now, s.disk) {
		return errors.New("the data file was changed or removed by something else. Is a second copy of the tool running? Close this one and start it again")
	}
	raw, err := json.MarshalIndent(b, "", " ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(s.path)+".tmp-*") // created readable by its owner only
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // harmless once the rename has happened
	if err := finish(tmp, bytes.NewReader(raw)); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		return err
	}
	s.disk = raw
	return nil
}

// finish writes, flushes and closes, reporting the first thing that fails.
func finish(f *os.File, from io.Reader) error {
	_, err := io.Copy(f, from)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

// SaveFile stores one drawing under a random name with its original ending.
func (s *Store) SaveFile(from io.Reader, ext string) (string, error) {
	if err := os.MkdirAll(s.FilesDir(), 0o700); err != nil {
		return "", &saveError{err}
	}
	var id [12]byte
	_, _ = rand.Read(id[:])
	name := hex.EncodeToString(id[:]) + ext
	f, err := os.OpenFile(filepath.Join(s.FilesDir(), name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", &saveError{err}
	}
	if err := finish(f, from); err != nil {
		s.DropFile(name)
		return "", &saveError{err}
	}
	return name, nil
}

// DropFile removes a drawing whose enquiry was not saved.
func (s *Store) DropFile(name string) { _ = os.Remove(filepath.Join(s.FilesDir(), name)) }

// Missing says whether a drawing is gone from the folder or cut short.
func (s *Store) Missing(f rfq.File) bool {
	info, err := os.Stat(filepath.Join(s.FilesDir(), f.Stored))
	return err != nil || info.Size() != f.Size
}
