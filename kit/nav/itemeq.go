package nav

import (
	"fmt"
	"reflect"
)

// itemEq resolves item identity for generic nav widgets whose item type T may
// be non-comparable. comparable is computed once per widget instance (in the
// ui.Use controller) so no reflection runs per item or per frame.
type itemEq[T any] struct {
	key        func(T) string
	comparable bool
}

// itemComparable reports whether T supports ==; call once per controller.
func itemComparable[T any]() bool {
	return reflect.TypeFor[T]().Comparable()
}

// check panics with a descriptive message when T is not comparable and no
// ItemKey was supplied.
func (e itemEq[T]) check(widget, optsField string) {
	if e.key == nil && !e.comparable {
		panic(fmt.Sprintf("nav.%s: T=%v is not comparable; set %s.ItemKey", widget, reflect.TypeFor[T](), optsField))
	}
}

func (e itemEq[T]) equal(a, b T) bool {
	if e.key != nil {
		return e.key(a) == e.key(b)
	}
	return any(a) == any(b)
}

func (e itemEq[T]) indexOf(items []T, target T) int {
	if e.key != nil {
		k := e.key(target)
		for i := range items {
			if e.key(items[i]) == k {
				return i
			}
		}
		return -1
	}
	for i := range items {
		if any(items[i]) == any(target) {
			return i
		}
	}
	return -1
}
