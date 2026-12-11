package ui

import (
	"fmt"
	"reflect"
)

// Key scopes all child nodes, ui.Use/ui.UseState/ui.UseRef slots, animations,
// and ui.Presence calls within fn under key k relative to the active parent path.
func Key[K comparable](c *Ctx, k K, fn func()) {
	if fn == nil {
		return
	}
	if c == nil || c.v == nil || len(c.buildFrames) == 0 {
		fn()
		return
	}
	idx := len(c.buildFrames) - 1
	fr := &c.buildFrames[idx]
	prevHash := fr.pathHash
	prevDepth := fr.keyDepth
	prevKeyOrd := fr.keyOrd
	prevUseOrd := fr.useOrd
	prevMotionOrd := fr.motionOrd

	fr.pathHash = mixComparableHash(prevHash, k)
	fr.keyDepth = prevDepth + 1
	fr.keyOrd = 0
	fr.useOrd = 0
	fr.motionOrd = 0

	fn()

	fr = &c.buildFrames[idx]
	fr.pathHash = prevHash
	fr.keyDepth = prevDepth
	fr.keyOrd = prevKeyOrd
	fr.useOrd = prevUseOrd
	fr.motionOrd = prevMotionOrd
}

const (
	fnvOffset64 uint64 = 14695981039346656037
	fnvPrime64  uint64 = 1099511628211
)

func fnvMixByte(h uint64, b byte) uint64 {
	return (h ^ uint64(b)) * fnvPrime64
}

func fnvMixU32(h uint64, v uint32) uint64 {
	h = (h ^ uint64(byte(v))) * fnvPrime64
	h = (h ^ uint64(byte(v>>8))) * fnvPrime64
	h = (h ^ uint64(byte(v>>16))) * fnvPrime64
	h = (h ^ uint64(byte(v>>24))) * fnvPrime64
	return h
}

func fnvMixU64(h, v uint64) uint64 {
	for i := range 8 {
		h = (h ^ uint64(byte(v>>(8*i)))) * fnvPrime64
	}
	return h
}

func fnvMixStr(h uint64, s string) uint64 {
	for i := 0; i < len(s); i++ {
		h = (h ^ uint64(s[i])) * fnvPrime64
	}
	return h
}

func mixAnyHash(h uint64, key any) uint64 {
	rt := reflect.TypeOf(key)
	if rt != nil {
		h = fnvMixByte(h, 15)
		h = fnvMixStr(h, rt.PkgPath())
		h = fnvMixStr(h, rt.Name())
		if rt.Kind() == reflect.Pointer {
			return fnvMixU64(h, uint64(reflect.ValueOf(key).Pointer()))
		}
	}
	if st, ok := key.(interface{ String() string }); ok {
		return fnvMixStr(h, st.String())
	}
	return fnvMixStr(h, fmt.Sprint(key))
}

func mixComparableHash[K comparable](base uint64, key K) uint64 {
	if base == 0 {
		base = fnvOffset64
	}
	switch p := any(&key).(type) {
	case *int:
		return fnvMixU64(fnvMixByte(base, 2), uint64(*p))
	case *string:
		return fnvMixStr(fnvMixByte(base, 1), *p)
	case *uint64:
		return fnvMixU64(fnvMixByte(base, 3), *p)
	case *int64:
		return fnvMixU64(fnvMixByte(base, 5), uint64(*p))
	case *uint32:
		return fnvMixU32(fnvMixByte(base, 10), *p)
	case *int32:
		return fnvMixU32(fnvMixByte(base, 6), uint32(*p))
	case *int16:
		return fnvMixU32(fnvMixByte(base, 7), uint32(uint16(*p)))
	case *int8:
		return fnvMixByte(fnvMixByte(base, 8), byte(*p))
	case *uint:
		return fnvMixU64(fnvMixByte(base, 9), uint64(*p))
	case *uint16:
		return fnvMixU32(fnvMixByte(base, 11), uint32(*p))
	case *uint8:
		return fnvMixByte(fnvMixByte(base, 12), *p)
	case *uintptr:
		return fnvMixU64(fnvMixByte(base, 13), uint64(*p))
	case *bool:
		if *p {
			return fnvMixByte(fnvMixByte(base, 14), 1)
		}
		return fnvMixByte(fnvMixByte(base, 14), 0)
	case *NodeKey:
		return fnvMixU64(fnvMixByte(base, 4), uint64(*p))
	default:
		return mixAnyHash(base, key)
	}
}

func maskNodeKey(h uint64, keyed bool) NodeKey {
	if keyed {
		h &^= uint64(1) << 63
		if h == 0 {
			h = 1
		}
	} else {
		h |= uint64(1) << 63
	}
	return NodeKey(h)
}

func derivePathKey(pathHash uint64, kind uint8, ord uint32, keyed bool) NodeKey {
	return maskNodeKey(fnvMixU32(fnvMixByte(pathHash, kind), ord), keyed)
}

func derivePathSlotKey(pathHash uint64, domain uint8, ord uint32, keyed bool) NodeKey {
	return derivePathKey(pathHash, 0x80|domain, ord, keyed)
}

func deriveDuplicateSlotKey(nk NodeKey, occ uint32) NodeKey {
	return maskNodeKey(fnvMixU32(fnvMixByte(uint64(nk), 0x7f), occ), uint64(nk)&(uint64(1)<<63) == 0)
}

func derivePathComparableKey[K comparable](pathHash uint64, key K) NodeKey {
	return maskNodeKey(mixComparableHash(pathHash, key), true)
}
