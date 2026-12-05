package host

import (
	"errors"
	"sync"

	"github.com/ekesti/etch/internal/devhost/proto"
)

var (
	// ErrVaultKeyEmpty indicates an empty key was passed to StateVault.Put.
	ErrVaultKeyEmpty = errors.New("devhost/host: empty state vault key")
	// ErrVaultTooLarge indicates a value or aggregate vault size exceeded configured budget.
	ErrVaultTooLarge = errors.New("devhost/host: state vault memory budget exceeded")
)

// StateVault is a bounded, concurrency-safe in-memory key/value store owned by
// Process A that survives Process B reloads and Tier 2 window recreates.
type StateVault struct {
	mu            sync.RWMutex
	entries       map[string][]byte
	totalBytes    int
	maxValueBytes int
	maxTotalBytes int
}

// NewStateVault creates a StateVault bounded by maxValueBytes per entry and
// maxTotalBytes across all entries. Zero or negative limits use proto defaults.
func NewStateVault(maxValueBytes, maxTotalBytes int) *StateVault {
	if maxValueBytes <= 0 {
		maxValueBytes = proto.DefaultMaxVaultValueBytes
	}
	if maxTotalBytes <= 0 {
		maxTotalBytes = proto.DefaultMaxVaultTotalBytes
	}
	return &StateVault{
		entries:       make(map[string][]byte, 32),
		maxValueBytes: maxValueBytes,
		maxTotalBytes: maxTotalBytes,
	}
}

// Put stores a defensive copy of val under key if it fits within budget.
func (v *StateVault) Put(key string, val []byte) error {
	if key == "" {
		return ErrVaultKeyEmpty
	}
	if len(val) > v.maxValueBytes {
		return ErrVaultTooLarge
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	oldLen := len(v.entries[key])
	nextTotal := v.totalBytes - oldLen + len(val)
	if nextTotal > v.maxTotalBytes {
		return ErrVaultTooLarge
	}
	var cp []byte
	if len(val) > 0 {
		cp = make([]byte, len(val))
		copy(cp, val)
	}
	v.entries[key] = cp
	v.totalBytes = nextTotal
	return nil
}

// Delete removes key from the vault and reclaims its byte budget.
func (v *StateVault) Delete(key string) {
	if key == "" {
		return
	}
	v.mu.Lock()
	if cur, ok := v.entries[key]; ok {
		v.totalBytes -= len(cur)
		delete(v.entries, key)
	}
	v.mu.Unlock()
}

// Get returns a defensive copy of the bytes stored at key.
func (v *StateVault) Get(key string) ([]byte, bool) {
	if key == "" {
		return nil, false
	}
	v.mu.RLock()
	cur, ok := v.entries[key]
	if !ok {
		v.mu.RUnlock()
		return nil, false
	}
	var cp []byte
	if len(cur) > 0 {
		cp = make([]byte, len(cur))
		copy(cp, cur)
	}
	v.mu.RUnlock()
	return cp, true
}

// GetAll returns defensive copies of every key/value entry in the vault.
func (v *StateVault) GetAll() []proto.StateEntry {
	v.mu.RLock()
	defer v.mu.RUnlock()
	if len(v.entries) == 0 {
		return nil
	}
	out := make([]proto.StateEntry, 0, len(v.entries))
	for k, cur := range v.entries {
		var cp []byte
		if len(cur) > 0 {
			cp = make([]byte, len(cur))
			copy(cp, cur)
		}
		out = append(out, proto.StateEntry{Key: k, Value: cp})
	}
	return out
}

// Clear removes all entries and resets totalBytes to zero.
func (v *StateVault) Clear() {
	v.mu.Lock()
	clear(v.entries)
	v.totalBytes = 0
	v.mu.Unlock()
}

// Stats returns the current number of stored keys and total payload bytes.
func (v *StateVault) Stats() (keys, totalBytes int) {
	v.mu.RLock()
	keys = len(v.entries)
	totalBytes = v.totalBytes
	v.mu.RUnlock()
	return keys, totalBytes
}
