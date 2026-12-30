# `utils`

The `pkg/utils` package provides small, zero-dependency Go generic helpers used across `zsync`.

## Slice Helpers (`generics.go`)

| Function | Signature | Description |
| --- | --- | --- |
| `Chunk` | `Chunk[T any](items []T, size int) [][]T` | Splits `items` into slices of at most `size` elements. Returns `nil` if `size <= 0` or `items` is empty. |
| `ExtractKeys` | `ExtractKeys[T any, K comparable](items []T, selector func(T) K) []K` | Projects a slice of objects to a slice of keys. |
| `Filter` | `Filter[T any](items []T, predicate func(T) bool) []T` | Returns elements matching `predicate`. |
| `Map` | `Map[T any, R any](items []T, transform func(T) R) []R` | Transforms each element of `items` using `transform`. |

## Generic Set (`set.go`)

`Set[T comparable]` wraps `map[T]struct{}` and provides nil-safe read/set operations:

- Construction: `NewSet[T](items ...T) *Set[T]`
- Mutation: `Add(items ...T)`, `Remove(items ...T)`
- Queries: `Contains(item T) bool`, `Len() int`, `Slice() []T`, `Equal(other *Set[T]) bool`
- Algebraic ops: `Clone()`, `Union(other)`, `Intersect(other)`, `Difference(other)`

`Intersect` iterates over the smaller set for efficiency.
