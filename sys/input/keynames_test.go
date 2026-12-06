package input

import "testing"

func TestKeyNameRoundTrip(t *testing.T) {
	for k, want := range keyNames {
		gotName, ok := k.Name()
		if !ok || gotName != want {
			t.Fatalf("Key(%d).Name() = (%q, %v), want (%q, true)", k, gotName, ok, want)
		}
		gotKey, ok := KeyNamed(want)
		if !ok || gotKey != k {
			t.Fatalf("KeyNamed(%q) = (%d, %v), want (%d, true)", want, gotKey, ok, k)
		}
	}
	if _, ok := KeyUnknown.Name(); ok {
		t.Fatal("expected KeyUnknown.Name() == false")
	}
	if _, ok := KeyNamed(""); ok {
		t.Fatal("expected KeyNamed(\"\") == false")
	}
}
