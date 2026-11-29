package apply

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/gofrs/flock"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/path"
)

// StateVersion is the on-disk state schema version.
const StateVersion = 1

// EntryState is what dotctl remembers about a target it wrote.
type EntryState struct {
	Target    string    `json:"target"`
	Kind      string    `json:"kind"`
	Mode      string    `json:"mode,omitempty"`
	SHA256    string    `json:"sha256,omitempty"`
	Link      string    `json:"link,omitempty"`
	LinkStrat string    `json:"link_strategy,omitempty"`
	SourceID  string    `json:"source_id"`
	AppliedAt time.Time `json:"applied_at"`
}

// State is the persistent store contents.
type State struct {
	Version     int                          `json:"version"`
	Machine     string                       `json:"machine,omitempty"`
	GeneratedAt time.Time                    `json:"generated_at"`
	Entries     map[string]EntryState        `json:"entries"`
	Packages    map[string]map[string]string `json:"packages,omitempty"`
	Scripts     map[string]string            `json:"scripts,omitempty"`
}

// NewState returns an empty state.
func NewState() *State {
	return &State{
		Version:  StateVersion,
		Entries:  map[string]EntryState{},
		Packages: map[string]map[string]string{},
		Scripts:  map[string]string{},
	}
}

// Store reads and writes state.json under an exclusive lock.
type Store struct {
	path  path.AbsPath
	f     fs.FS
	lock  *flock.Flock
	state *State
}

// ErrLocked means another process holds the state lock.
var ErrLocked = errors.New("apply: another dotctl process is running (state lock held)")

// OpenState acquires the lock and loads (or initialises) state.
func OpenState(ctx context.Context, f fs.FS, dir path.AbsPath) (*Store, error) {
	if err := f.MkdirAll(ctx, dir, 0o700); err != nil {
		return nil, fmt.Errorf("create state directory: %w", err)
	}
	lockPath := dir.Join("state.lock")
	fl := flock.New(lockPath.Native())
	lockCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ok, err := fl.TryLockContext(lockCtx, 100*time.Millisecond)
	if err != nil {
		return nil, fmt.Errorf("lock state: %w", err)
	}
	if !ok {
		return nil, ErrLocked
	}
	s := &Store{path: dir.Join("state.json"), f: f, lock: fl}
	st, err := s.load(ctx)
	if err != nil {
		if uerr := fl.Unlock(); uerr != nil {
			return nil, fmt.Errorf("unlock state: %w (load: %v)", uerr, err)
		}
		return nil, err
	}
	s.state = st
	return s, nil
}

// OpenStateReadOnly loads state without taking the lock or creating the
// directory. It is used by dry runs and `status`, which must not block a real
// apply and must not write anything.
func OpenStateReadOnly(ctx context.Context, f fs.FS, dir path.AbsPath) (*Store, error) {
	s := &Store{path: dir.Join("state.json"), f: f}
	st, err := s.load(ctx)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, err
	}
	s.state = st
	return s, nil
}

// Close releases the lock.
func (s *Store) Close() error {
	if s.lock == nil {
		return nil
	}
	return s.lock.Unlock()
}

// State returns the loaded state (mutable).
func (s *Store) State() *State { return s.state }

func (s *Store) load(ctx context.Context) (*State, error) {
	data, ok, err := fs.ReadFileIfExists(ctx, s.f, s.path)
	if err != nil {
		return nil, fmt.Errorf("read state: %w", err)
	}
	if !ok {
		return NewState(), nil
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("state %s is corrupt: %w", s.path, err)
	}
	if st.Version > StateVersion {
		return nil, fmt.Errorf("state %s has version %d, newer than supported %d", s.path, st.Version, StateVersion)
	}
	if st.Entries == nil {
		st.Entries = map[string]EntryState{}
	}
	if st.Packages == nil {
		st.Packages = map[string]map[string]string{}
	}
	if st.Scripts == nil {
		st.Scripts = map[string]string{}
	}
	st.Version = StateVersion
	return &st, nil
}

// Save persists the current state atomically.
func (s *Store) Save(ctx context.Context) error {
	s.state.Version = StateVersion
	s.state.GeneratedAt = time.Now().UTC()
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode state: %w", err)
	}
	data = append(data, '\n')
	return s.f.WriteFile(ctx, s.path, data, fs.WriteOptions{Mode: 0o600, Overwrite: true})
}

// Entry returns the remembered state for an entry id.
func (s *Store) Entry(id string) (EntryState, bool) {
	e, ok := s.state.Entries[id]
	return e, ok
}

// Record stores an entry's state.
func (s *Store) Record(id string, e EntryState) {
	if s.state.Entries == nil {
		s.state.Entries = map[string]EntryState{}
	}
	e.AppliedAt = time.Now().UTC()
	s.state.Entries[id] = e
}

// Forget removes an entry from state.
func (s *Store) Forget(id string) {
	delete(s.state.Entries, id)
}

// RecordPackage remembers an installed package version.
func (s *Store) RecordPackage(manager, name, version string) {
	if s.state.Packages == nil {
		s.state.Packages = map[string]map[string]string{}
	}
	if s.state.Packages[manager] == nil {
		s.state.Packages[manager] = map[string]string{}
	}
	s.state.Packages[manager][name] = version
}
