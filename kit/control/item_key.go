package control

import (
	"fmt"
	"reflect"
)

// itemMatcher compares items of a [T any] control. ItemKey wins when set;
// otherwise a comparable T uses ==. The comparability decision is made once per
// controller (see itemComparable) and cached, never per item per frame.
type itemMatcher[T any] struct {
	key        func(T) string
	comparable bool
}

// itemComparable reports whether T supports ==. It panics when T is not
// comparable and no ItemKey is supplied, naming the control and option to set.
func itemComparable[T any](control string, hasKey bool) bool {
	ok := reflect.TypeFor[T]().Comparable()
	if !ok && !hasKey {
		panic(fmt.Sprintf("control.%s: item type %v is not comparable; set ItemKey", control, reflect.TypeFor[T]()))
	}
	return ok
}

func (m itemMatcher[T]) equal(a, b T) bool {
	if m.key != nil {
		return m.key(a) == m.key(b)
	}
	if m.comparable {
		return any(a) == any(b)
	}
	return false
}

func (m itemMatcher[T]) index(items []T, v T) int {
	for i := range items {
		if m.equal(items[i], v) {
			return i
		}
	}
	return -1
}
