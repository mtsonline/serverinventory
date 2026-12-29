package privacy

import (
	"cmp"
	"math/rand/v2"
	"testing"
)

// TestSortTop: the first ones are the same as with everything sorted, and nothing gets lost.
func TestSortTop(t *testing.T) {
	order := func(a, b *Thing) int { return cmp.Compare(a.ID, b.ID) }
	for _, n := range []int{0, 1, 7, 100, 900, 1000} {
		list := make([]*Thing, 1000)
		for i, id := range rand.Perm(1000) {
			list[i] = &Thing{ID: int64(id)}
		}
		sortTop(list, n, order)
		seen := map[int64]bool{}
		for i, x := range list {
			seen[x.ID] = true
			if i < n && x.ID != int64(i) {
				t.Fatalf("top %d: %d at %d", n, x.ID, i)
			}
		}
		if len(seen) != 1000 {
			t.Fatalf("top %d: %d are left", n, len(seen))
		}
	}
}
