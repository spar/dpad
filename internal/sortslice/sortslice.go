// Package sortslice sorts slices of structs without growing the binary.
//
// slices.SortFunc and slices.SortStableFunc compile their sort code again for
// every element type with its own memory layout: 9 to 12 functions and 10 to
// 30 KiB per struct type. These wrappers go through sort.Slice and
// sort.SliceStable instead, so every type shares one copy and only a small
// closure is generated per type. Use slices for strings, numbers and
// pointers, whose sort code is shared already.
package sortslice

import "sort"

// Func sorts s in the order cmp gives, like slices.SortFunc.
func Func[T any](s []T, cmp func(a, b T) int) {
	sort.Slice(s, func(i, j int) bool { return cmp(s[i], s[j]) < 0 })
}

// Stable sorts s in the order cmp gives, keeping equal elements in their
// original order, like slices.SortStableFunc.
func Stable[T any](s []T, cmp func(a, b T) int) {
	sort.SliceStable(s, func(i, j int) bool { return cmp(s[i], s[j]) < 0 })
}
