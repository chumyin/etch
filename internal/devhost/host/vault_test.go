package host

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"testing"
)

func TestStateVaultBudgetAccountingAndIsolation(t *testing.T) {
	t.Parallel()
	v := NewStateVault(16, 24)

	if err := v.Put("", []byte("x")); !errors.Is(err, ErrVaultKeyEmpty) {
		t.Fatalf("expected ErrVaultKeyEmpty, got %v", err)
	}
	if err := v.Put("tooBig", make([]byte, 17)); !errors.Is(err, ErrVaultTooLarge) {
		t.Fatalf("expected ErrVaultTooLarge on value > maxValueBytes, got %v", err)
	}

	orig := []byte("0123456789") // 10 B
	if err := v.Put("a", orig); err != nil {
		t.Fatalf("Put a: %v", err)
	}
	orig[0] = 'X' // mutate caller slice

	got, ok := v.Get("a")
	if !ok || string(got) != "0123456789" {
		t.Fatalf("expected defensive copy on Put, got=%q ok=%v", got, ok)
	}
	got[0] = 'Y' // mutate returned slice
	got2, _ := v.Get("a")
	if string(got2) != "0123456789" {
		t.Fatalf("expected defensive copy on Get, got=%q", got2)
	}

	if err := v.Put("b", []byte("abcdefghij")); err != nil { // +10 B => 20 B
		t.Fatalf("Put b: %v", err)
	}
	if err := v.Put("c", []byte("12345")); !errors.Is(err, ErrVaultTooLarge) { // 20+5 > 24
		t.Fatalf("expected ErrVaultTooLarge on total budget, got %v", err)
	}
	// Overwriting "a" with smaller payload frees budget for "c".
	if err := v.Put("a", []byte("1234")); err != nil { // 20-10+4 = 14 B
		t.Fatalf("Put shrink a: %v", err)
	}
	if err := v.Put("c", []byte("1234567890")); err != nil { // 14+10 = 24 B exact
		t.Fatalf("Put c after shrink: %v", err)
	}
	keys, total := v.Stats()
	if keys != 3 || total != 24 {
		t.Fatalf("unexpected stats: keys=%d total=%d, want 3/24", keys, total)
	}

	v.Delete("b")
	keys, total = v.Stats()
	if keys != 2 || total != 14 {
		t.Fatalf("unexpected stats after Delete: keys=%d total=%d, want 2/14", keys, total)
	}

	all := v.GetAll()
	if len(all) != 2 {
		t.Fatalf("GetAll count=%d, want 2", len(all))
	}
	for i := range all {
		all[i].Value[0] ^= 0xff
	}
	gotA, _ := v.Get("a")
	if !bytes.Equal(gotA, []byte("1234")) {
		t.Fatalf("expected defensive copy in GetAll, got %q", gotA)
	}

	v.Clear()
	keys, total = v.Stats()
	if keys != 0 || total != 0 {
		t.Fatalf("expected zeroed stats after Clear, got %d/%d", keys, total)
	}
}

func TestStateVaultConcurrentRace(t *testing.T) {
	t.Parallel()
	v := NewStateVault(1024, 1024*1024)
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := range 50 {
				k := fmt.Sprintf("k-%d-%d", gid, i%5)
				_ = v.Put(k, []byte(fmt.Sprintf("val-%d-%d", gid, i)))
				_, _ = v.Get(k)
				if i%10 == 0 {
					_ = v.GetAll()
					v.Delete(k)
				}
			}
		}(g)
	}
	wg.Wait()
}
