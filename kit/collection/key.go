package collection

import (
	"fmt"
	"reflect"

	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

func isPlainKey(ev *ui.InputEvent, key input.Key) bool {
	return ev != nil && ev.Key == key && ev.Mods&(input.ModCtrl|input.ModSuper|input.ModAlt) == 0
}

// isPlainActivateKey reports whether ev is Enter or Space without shortcut
// modifiers (Ctrl, Super, or Alt) so modified presses reach window shortcuts.
func isPlainActivateKey(ev *ui.InputEvent) bool {
	return isPlainKey(ev, input.KeyEnter) || isPlainKey(ev, input.KeySpace)
}

// itemKeys decides how a widget identifies items of T.
//
// Design: a widget's ui.Use controller computes isComparable[T]() exactly once.
// Every frame it builds an itemKeys from the (possibly fresh) ItemKey closure:
// with ItemKey set, items are identified by their string key; otherwise
// comparable T is identified by value via an inline any(a) == any(b) that never
// escapes and therefore never allocates. Non-comparable T without ItemKey
// panics once with a message naming the option to set. No reflection happens
// per item or per frame.
type itemKeys[T any] struct {
	key func(T) string
}

func isStrictlyComparable(t reflect.Type) bool {
	if t == nil || !t.Comparable() {
		return false
	}
	switch t.Kind() {
	case reflect.Interface:
		return false
	case reflect.Array:
		return isStrictlyComparable(t.Elem())
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			if !isStrictlyComparable(t.Field(i).Type) {
				return false
			}
		}
		return true
	default:
		return true
	}
}

func isComparable[T any]() bool {
	return isStrictlyComparable(reflect.TypeFor[T]())
}

func newItemKeys[T any](widget, option string, comparable bool, key func(T) string) itemKeys[T] {
	if key == nil && !comparable {
		panic(fmt.Sprintf("collection.%s: item type %v is not comparable; set %s", widget, reflect.TypeFor[T](), option))
	}
	return itemKeys[T]{key: key}
}

func (k itemKeys[T]) eq(a, b T) bool {
	if k.key != nil {
		return k.key(a) == k.key(b)
	}
	return any(a) == any(b)
}

func (k itemKeys[T]) indexOf(items []T, target T) int {
	for i := range items {
		if k.eq(items[i], target) {
			return i
		}
	}
	return -1
}

// mapKey returns the identity used as a map key. Callers keep the result
// local to a map index expression so the conversion stays on the stack.
func (k itemKeys[T]) mapKey(item T) any {
	if k.key != nil {
		return k.key(item)
	}
	return item
}
