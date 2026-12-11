package sortslice

import (
	"cmp"
	"slices"
	"testing"
)

type item struct {
	key   int
	order int
	name  string
}

func TestFuncMatchesSlices(t *testing.T) {
	items := []item{{3, 0, "c"}, {1, 1, "a"}, {2, 2, "b"}, {1, 3, "a2"}, {5, 4, "e"}}
	byKeyName := func(a, b item) int { return cmp.Or(cmp.Compare(a.key, b.key), cmp.Compare(a.name, b.name)) }
	got, want := slices.Clone(items), slices.Clone(items)
	Func(got, byKeyName)
	slices.SortFunc(want, byKeyName)
	if !slices.Equal(got, want) {
		t.Fatalf("Func = %v, want %v", got, want)
	}
}

func TestStableKeepsOrderOfEqualElements(t *testing.T) {
	var items []item
	for i := range 50 {
		items = append(items, item{key: i % 3, order: i})
	}
	byKey := func(a, b item) int { return cmp.Compare(a.key, b.key) }
	got, want := slices.Clone(items), slices.Clone(items)
	Stable(got, byKey)
	slices.SortStableFunc(want, byKey)
	if !slices.Equal(got, want) {
		t.Fatalf("Stable = %v, want %v", got, want)
	}
}

func BenchmarkFunc(b *testing.B) {
	items := make([]item, 1000)
	for i := range items {
		items[i] = item{key: (i * 7919) % 1000, order: i}
	}
	s := make([]item, len(items))
	byKey := func(a, b item) int { return cmp.Compare(a.key, b.key) }
	b.Run("sortslice", func(b *testing.B) {
		for b.Loop() {
			copy(s, items)
			Stable(s, byKey)
		}
	})
	b.Run("slices", func(b *testing.B) {
		for b.Loop() {
			copy(s, items)
			slices.SortStableFunc(s, byKey)
		}
	})
}
