//go:build !unix && !windows

package proto

// SHMRing falls back to inline socket transfers on non-Unix hosts.
type SHMRing struct{}

func CreateSHM(string, int) (*SHMRing, error) { return nil, ErrUnsupported }
func OpenSHM(string, int) (*SHMRing, error)   { return nil, ErrUnsupported }
func (*SHMRing) SlotSize() int                { return 0 }
func (*SHMRing) Path() string                 { return "" }
func (*SHMRing) SlotBytes(int) []byte         { return nil }
func (*SHMRing) Close()                       {}
