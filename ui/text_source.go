package ui

import (
	"sync"

	"github.com/ekesti/etch/gfx/text"
)

type textSourceSub struct {
	view   *View
	target uint64
}

// TextSource wraps a piecewise B+ tree text.Source with main-thread coalesced
// leaf notifications so multi-megabyte documents edit in O(log P) with zero
// whole-string copies and zero parent scope rebuilds.
type TextSource struct {
	*text.Source
	mu     sync.Mutex
	leaves []textSourceSub
}

// NewTextSource constructs a piecewise reactive TextSource seeded with initial.
func NewTextSource(initial string) *TextSource {
	return &TextSource{Source: text.NewSource(initial)}
}

// Touch wakes all TextDocument leaves attached to s after one or more in-place
// Edits without rebuilding parent UI scopes or copying the full document.
func (s *TextSource) Touch() {
	if s == nil {
		return
	}
	s.mu.Lock()
	var stack [8]textSourceSub
	var subs []textSourceSub
	if len(s.leaves) <= len(stack) {
		n := copy(stack[:], s.leaves)
		subs = stack[:n]
	} else {
		subs = make([]textSourceSub, len(s.leaves))
		copy(subs, s.leaves)
	}
	s.mu.Unlock()

	for _, sub := range subs {
		if sub.view != nil {
			sub.view.enqueueText(sub.target)
		}
	}
}

func (s *TextSource) attachLeaf(v *View, target uint64) {
	if s == nil || v == nil {
		return
	}
	s.mu.Lock()
	for _, sub := range s.leaves {
		if sub.view == v && sub.target == target {
			s.mu.Unlock()
			return
		}
	}
	s.leaves = append(s.leaves, textSourceSub{view: v, target: target})
	s.mu.Unlock()
}

func (s *TextSource) detachLeaf(v *View, target uint64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	for i := 0; i < len(s.leaves); i++ {
		if s.leaves[i].view == v && s.leaves[i].target == target {
			last := len(s.leaves) - 1
			s.leaves[i] = s.leaves[last]
			s.leaves[last] = textSourceSub{}
			s.leaves = s.leaves[:last]
			break
		}
	}
	s.mu.Unlock()
}
