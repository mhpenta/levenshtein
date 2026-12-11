# levenshtein

Fast, zero-allocation, thread-safe Unicode Levenshtein edit distance for Go.

```go
go get github.com/mhpenta/levenshtein
```

This package is an optimized, concurrent, full-Unicode evolution of [github.com/ka-weihe/fast-levenshtein](https://github.com/ka-weihe/fast-levenshtein), based on Gene Myers' bit-parallel edit-distance algorithm (1999).

## Usage

```go
package main

import (
	"fmt"

	"github.com/mhpenta/levenshtein"
)

func main() {
	fmt.Println(levenshtein.Distance("kitten", "sitting")) // 3
	fmt.Println(levenshtein.Distance("résumé", "resume"))  // 2

	mat := levenshtein.Matrix([]string{"kitten", "sitting", "bitten"})
	fmt.Println(mat) // [[0 3 1] [3 0 2] [1 2 0]]
}
```

## Semantics

- Distances are measured in **Unicode code points** across the full Unicode range (`U+0000`–`U+10FFFF`, including supplementary planes and emoji).
- Invalid UTF-8 bytes are treated as replacement characters (`U+FFFD`), matching Go's `[]rune(s)` conversion.
- Safe for concurrent use by multiple goroutines.
- Zero external dependencies (Go standard library only).

## Key Optimizations (vs. `ka-weihe/fast-levenshtein`)

1. **Thread-safe & pooled state (`sync.Pool`):** Eliminates both the unsynchronized package-global table and the 512 KB per-call heap allocation, with retention caps so single huge outlier inputs do not pin oversized buffers in the pool.
2. **L1-cache-friendly equality table:** Uses a 256-entry direct array for Latin-1 code points plus a 128-slot open-addressed overflow table (~4 KB total instead of 512 KB), clearing only touched entries between calls.
3. **Full Unicode support:** Handles code points above `U+FFFF` without panicking or allocating maps.
4. **Common prefix & suffix trimming:** Strips shared prefixes and suffixes before running Myers' recurrence.
5. **Shorter-operand bit vector:** Drives the bit vector from the shorter input so the single-word `m64` fast path covers any pair whose shorter side fits in 64 code points.
6. **SWAR ASCII fast path:** Detects pure-ASCII inputs 8 bytes at a time and operates directly on byte views without rune decoding; hoists horizontal carry words out of the inner loop in the multi-word `mx` path.
7. **Symmetric `Matrix` helper:** Computes only the upper triangle (`n*(n-1)/2` pairs), mirrors results into one contiguous backing slice, and reuses a single pooled state across all pairs.

## Benchmarks

Measured on Apple M2 Max (`darwin/arm64`, Go `benchmem`) against a standard Wagner-Fischer dynamic programming reference (`dp_ref`):

| Case | `levenshtein.Distance` | `dp_ref` | Speedup | Allocs (`fast`) |
|---|---:|---:|---:|---:|
| `ASCII` (`levenshtein` vs `frankenstein`) | `51.3 ns/op` | `236.1 ns/op` | **4.6×** | `0 B/op, 0 allocs` |
| `French` (`resumé and café`) | `89.2 ns/op` | `472.6 ns/op` | **5.3×** | `0 B/op, 0 allocs` |
| `Nordic` (`Hafþór Júlíus Björnsson`) | `118.7 ns/op` | `1,048 ns/op` | **8.8×** | `0 B/op, 0 allocs` |
| `Tibetan` | `132.6 ns/op` | `601.7 ns/op` | **4.5×** | `0 B/op, 0 allocs` |
| `long_string` (~45 chars) | `56.1 ns/op` | `5,154 ns/op` | **92×** | `0 B/op, 0 allocs` |
| `shared_affixes` (~370 chars) | `303.8 ns/op` | `415,553 ns/op` | **1,368×** | `0 B/op, 0 allocs` |
| `long_ASCII` (~600 chars) | `21.8 µs/op` | `1,146 µs/op` | **53×** | `0 B/op, 0 allocs` |
| `long_Unicode` (~340 runes) | `9.4 µs/op` | `350.5 µs/op` | **37×** | `0 B/op, 0 allocs` |
| `Parallel` (12 cores, `ASCII`) | `5.95 ns/op` | — | — | `0 B/op, 0 allocs` |
| `Matrix` (16×16 financial labels) | `17.0 µs/op` | — | — | `2,433 B/op, 2 allocs` |

## License

MIT — see [LICENSE](LICENSE).
