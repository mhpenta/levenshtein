package levenshtein

import (
	"math/rand"
	"strings"
	"sync"
	"testing"
)

func checkOracle(t *testing.T, a, b string) {
	t.Helper()
	want := referenceRuneDistance(a, b)
	if got := Distance(a, b); got != want {
		t.Fatalf("Distance(%q, %q) = %d, want %d", a, b, got, want)
	}
	if got := Distance(b, a); got != want {
		t.Fatalf("Distance(%q, %q) = %d, want %d", b, a, got, want)
	}
}

func TestDistanceMatchesReference(t *testing.T) {
	const loggedRune = "\U000e0189"
	tests := []struct {
		name string
		a, b string
	}{
		{"empty both", "", ""},
		{"empty left", "", "hello"},
		{"empty unicode", "", "é中" + loggedRune},
		{"identical", "hello", "hello"},
		{"transposition", "ab", "ba"},
		{"kitten", "kitten", "sitting"},
		{"shared prefix", "difference", "distance"},
		{"shared suffix", "levenshtein", "frankenstein"},
		{"shared both ends", "the quick brown fox", "the quiet brown fox"},
		{"accents", "resumé and café", "resumés and cafés"},
		{"nordic", "Hafþór Júlíus Björnsson", "Hafþor Julius Bjornsson"},
		{"tibetan", "།་གམ་འས་པ་་མ།", "།་གམའས་པ་་མ"},
		{"tibetan pua", "།་གམ་འས་པ་་མ།", "།་གམའས་པ་་མ"},
		{"supplementary", loggedRune + "a", loggedRune + "b"},
		{"maximum code point", "\U0010ffffa", "\U0010ffffb"},
		{"bmp boundary", "\uffff", "\U00010000"},
		{"invalid utf8", "\xff\xfe", ""},
		{"invalid continuation", "\xc3\xa9", "\xc3x"},
		{"long vs short ascii", strings.Repeat("a", 200) + "xyz", "aaab"},
		{"long vs short unicode", strings.Repeat("😀", 200) + "xyz", "😀b"},
		{"long both ascii", strings.Repeat("abcde", 60), strings.Repeat("abdce", 60)},
		{"long both unicode", strings.Repeat("中é😀", 60), strings.Repeat("中e😀", 60)},
		{"long shared prefix", strings.Repeat("z", 300) + "abc", strings.Repeat("z", 300) + "abd"},
		{"single block boundary", strings.Repeat("a", 64), strings.Repeat("b", 64)},
		{"over single block", strings.Repeat("a", 65), strings.Repeat("b", 65)},
		{"mixed scripts", "héllo wörld 中文 😀", "hello world 中国 😀"},
		{"long single block supplementary", strings.Repeat("a", 65) + loggedRune, "a"},
		{"long early block supplementary", strings.Repeat(loggedRune, 64) + "ab", strings.Repeat(loggedRune, 64) + "ac"},
		{"long block clearing", strings.Repeat(loggedRune, 64) + strings.Repeat("a", 65), strings.Repeat("a", 129)},
		{"long repeated supplementary", strings.Repeat(loggedRune, 129), strings.Repeat(loggedRune, 128)},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			checkOracle(t, tt.a, tt.b)
		})
	}
}

// TestDistanceBlockBoundaries sweeps the 64-code-point block edges of both
// the bit vector and the carry words, in ASCII and mixed-width alphabets.
func TestDistanceBlockBoundaries(t *testing.T) {
	alphabets := map[string][]rune{
		"ascii":  []rune("aabcx"),
		"latin1": []rune("aéþö"),
		"mixed":  []rune("aabé中\uffff\U00010000\U000e0189😀\U0010ffff"),
		"wide":   []rune("中文😀\U0010ffff"),
	}
	lengths := []int{0, 1, 2, 15, 16, 17, 63, 64, 65, 127, 128, 129, 191, 192, 193}
	for name, alphabet := range alphabets {
		alphabet := alphabet
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rng := rand.New(rand.NewSource(7))
			makeString := func(n int) string {
				runes := make([]rune, n)
				for i := range runes {
					runes[i] = alphabet[rng.Intn(len(alphabet))]
				}
				return string(runes)
			}
			for _, n := range lengths {
				for _, m := range lengths {
					checkOracle(t, makeString(n), makeString(m))
				}
			}
		})
	}
}

// TestDistanceMatchesReferenceRandom checks random strings with shared prefixes
// and suffixes across ASCII and mixed-width Unicode alphabets.
func TestDistanceMatchesReferenceRandom(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	alphabets := []string{"ab", "abcdefghij", "aé中😀", "abcé\U000e0189"}
	for i := 0; i < 3000; i++ {
		alphabet := []rune(alphabets[rng.Intn(len(alphabets))])
		makeString := func(n int) string {
			runes := make([]rune, n)
			for j := range runes {
				runes[j] = alphabet[rng.Intn(len(alphabet))]
			}
			return string(runes)
		}
		prefix := makeString(rng.Intn(80))
		suffix := makeString(rng.Intn(80))
		a := prefix + makeString(rng.Intn(100)) + suffix
		b := prefix + makeString(rng.Intn(100)) + suffix
		want := referenceRuneDistance(a, b)
		if got := Distance(a, b); got != want {
			t.Fatalf("Distance(%q, %q) = %d, want %d", a, b, got, want)
		}
	}
}

func TestMatrix(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		got := Matrix(nil)
		if len(got) != 0 {
			t.Fatalf("len(Matrix(nil)) = %d, want 0", len(got))
		}
	})

	t.Run("single", func(t *testing.T) {
		got := Matrix([]string{"hello"})
		if len(got) != 1 || len(got[0]) != 1 || got[0][0] != 0 {
			t.Fatalf("Matrix(single) = %v, want [[0]]", got)
		}
	})

	t.Run("mixed", func(t *testing.T) {
		inputs := []string{
			"",
			"kitten",
			"sitting",
			"kitten",
			"résumé",
			"resume",
			"😀a",
			"😀b",
		}
		got := Matrix(inputs)
		if len(got) != len(inputs) {
			t.Fatalf("len(Matrix) = %d, want %d", len(got), len(inputs))
		}
		for i := range inputs {
			if len(got[i]) != len(inputs) {
				t.Fatalf("len(Matrix[%d]) = %d, want %d", i, len(got[i]), len(inputs))
			}
			for j := range inputs {
				want := referenceRuneDistance(inputs[i], inputs[j])
				if got[i][j] != want {
					t.Fatalf("Matrix[%d][%d] (%q, %q) = %d, want %d", i, j, inputs[i], inputs[j], got[i][j], want)
				}
			}
		}
	})
}

// assertEqTableEmpty checks the invariant that makes the shared pool safe: a
// finished call leaves no equality-vector bits behind, so the next call, which
// may run on another goroutine, cannot read them.
func assertEqTableEmpty(t *testing.T, eq *eqTable) {
	t.Helper()
	for i, mask := range eq.low {
		if mask != 0 {
			t.Fatalf("eqTable.low[%d] = %#x, want 0", i, mask)
		}
	}
	for i, slot := range eq.slots {
		if slot != (eqSlot{}) {
			t.Fatalf("eqTable.slots[%d] = %+v, want empty", i, slot)
		}
	}
	if eq.nTouch != 0 {
		t.Fatalf("eqTable.nTouch = %d, want 0", eq.nTouch)
	}
}

// TestStateReusesCleanly drives one state through unrelated inputs the way the
// pool hands a single state to unrelated calls.
func TestStateReusesCleanly(t *testing.T) {
	const loggedRune = "\U000e0189"
	pairs := [][2]string{
		{"kitten", "sitting"},
		{"résumé and café", "resume and cafe"},
		{"།་གམ་འས་པ་་མ།", "།་གམའས་པ་་མ"},
		{loggedRune + "a", loggedRune + "b"},
		{strings.Repeat("abcde", 40), "abcdeabd"},
		{strings.Repeat("abcde", 40), strings.Repeat("abdce", 40)},
		{strings.Repeat(loggedRune, 70) + "ab", strings.Repeat(loggedRune, 70) + "ac"},
		{strings.Repeat("中é😀", 50), strings.Repeat("中e😀", 50)},
		{"abc", "abc"},
		{"prefix", "prefixsuffix"},
	}
	st := new(state)
	for round := 0; round < 4; round++ {
		for i := range pairs {
			p := pairs[(i*7+round)%len(pairs)]
			want := referenceRuneDistance(p[0], p[1])
			if got := st.distance(p[0], p[1]); got != want {
				t.Fatalf("round %d: distance(%q, %q) = %d, want %d", round, p[0], p[1], got, want)
			}
			assertEqTableEmpty(t, &st.eq)
			if got := st.distance(p[1], p[0]); got != want {
				t.Fatalf("round %d: distance(%q, %q) = %d, want %d", round, p[1], p[0], got, want)
			}
			assertEqTableEmpty(t, &st.eq)
		}
	}
}

// TestPoolDropsOversizedBuffers verifies that putState releases oversized
// scratch slices while keeping normal-sized ones pooled.
func TestPoolDropsOversizedBuffers(t *testing.T) {
	st := new(state)
	smallA := strings.Repeat("é", 128)
	smallB := strings.Repeat("e", 128)
	if got := st.distance(smallA, smallB); got != 128 {
		t.Fatalf("small distance = %d, want 128", got)
	}
	putState(st)
	if st.ra == nil || st.rb == nil || st.ph == nil || st.mh == nil {
		t.Fatalf("expected normal-sized buffers to be retained, got ra=%v rb=%v ph=%v mh=%v",
			st.ra != nil, st.rb != nil, st.ph != nil, st.mh != nil)
	}

	st = new(state)
	hugeA := strings.Repeat("é", maxPooledRunes+500)
	hugeB := strings.Repeat("e", maxPooledWords*64+500)
	if got := st.distance(hugeA, hugeB); got <= 0 {
		t.Fatalf("huge distance = %d, want > 0", got)
	}
	putState(st)
	if st.ra != nil || st.rb != nil || st.ph != nil || st.mh != nil {
		t.Fatalf("expected oversized buffers to be dropped, got caps ra=%d rb=%d ph=%d mh=%d",
			cap(st.ra), cap(st.rb), cap(st.ph), cap(st.mh))
	}
}

// TestDistanceParallelStress hammers the pool from many goroutines with every
// input shape at once, so states move between goroutines under contention.
func TestDistanceParallelStress(t *testing.T) {
	const loggedRune = "\U000e0189"
	sharedPrefix := strings.Repeat("Total net revenues attributable to ", 10)
	pairs := [][2]string{
		{"levenshtein", "frankenstein"},
		{"résumé and café", "resumés and cafés"},
		{"།་གམ་འས་པ་་མ།", "།་གམའས་པ་་མ"},
		{strings.Repeat(loggedRune, 70) + "ab", strings.Repeat(loggedRune, 70) + "ac"},
		{strings.Repeat("abcde", 40), strings.Repeat("abdce", 40)},
		{strings.Repeat("abcde", 40), "abcdeabd"},
		{sharedPrefix + "the Americas segment", sharedPrefix + "the Americas region"},
		{strings.Repeat("中é😀", 50), strings.Repeat("中e😀", 50)},
	}
	want := make([]int, len(pairs))
	for i, p := range pairs {
		want[i] = referenceRuneDistance(p[0], p[1])
	}

	const goroutines = 16
	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 3000; i++ {
				k := (i + g) % len(pairs)
				if got := Distance(pairs[k][0], pairs[k][1]); got != want[k] {
					t.Errorf("Distance(%q, %q) = %d, want %d", pairs[k][0], pairs[k][1], got, want[k])
					return
				}
			}
		}(g)
	}
	wg.Wait()
}

func FuzzDistance(f *testing.F) {
	f.Add("", "")
	f.Add("kitten", "sitting")
	f.Add("\U000e0189", "")
	f.Add("\uffff", "\U00010000")
	f.Add("\xff\xfe", "\ufffd\ufffd")
	f.Add("\xc3\xa9", "\xc3x")
	for _, n := range []int{63, 64, 65, 127, 128, 129} {
		f.Add(strings.Repeat("a", n)+"\U000e0189", strings.Repeat("a", n))
		f.Add(strings.Repeat("😀", n)+"ab", strings.Repeat("😀", n)+"ac")
		f.Add(strings.Repeat("ab", n), strings.Repeat("ba", n))
	}
	f.Fuzz(func(t *testing.T, a, b string) {
		if len(a) > 1024 || len(b) > 1024 {
			t.Skip()
		}
		want := referenceRuneDistance(a, b)
		if got := Distance(a, b); got != want {
			t.Fatalf("Distance(%q, %q) = %d, want %d", a, b, got, want)
		}
		if got := Distance(b, a); got != want {
			t.Fatalf("Distance(%q, %q) = %d, want %d", b, a, got, want)
		}
	})
}

// referenceRuneDistance is the standard Wagner-Fischer dynamic-programming
// recurrence used as an independent correctness oracle.
func referenceRuneDistance(a, b string) int {
	x, y := []rune(a), []rune(b)
	row := make([]int, len(y)+1)
	for j := range row {
		row[j] = j
	}
	for i, c := range x {
		diagonal := row[0]
		row[0] = i + 1
		for j, d := range y {
			previous := row[j+1]
			cost := 0
			if c != d {
				cost = 1
			}
			row[j+1] = min(previous+1, row[j]+1, diagonal+cost)
			diagonal = previous
		}
	}
	return row[len(y)]
}

// Benchmarks
// -----------------------------------------------------------------------------

var sink int
var sinkMatrix [][]int

func BenchmarkDistance(b *testing.B) {
	longASCII := strings.Repeat("quarterly revenue by segment; ", 20)
	longASCIIEdit := strings.Repeat("quarterly revenue by segments; ", 20)
	longUnicode := strings.Repeat("résumé café 中文 😀 ", 20)
	longUnicodeEdit := strings.Repeat("resume café 中文 😀 ", 20)
	sharedPrefix := strings.Repeat("Total net revenues attributable to ", 10)

	cases := []struct {
		name string
		a, b string
	}{
		{"ASCII", "levenshtein", "frankenstein"},
		{"French", "resumé and café", "resumés and cafés"},
		{"Nordic", "Hafþór Júlíus Björnsson", "Hafþor Julius Bjornsson"},
		{"long_string", "a very long string that is meant to exceed", "another very long string that is meant to exceed"},
		{"Tibetan", "།་གམ་འས་པ་་མ།", "།་གམའས་པ་་མ"},
		{"long_ASCII", longASCII, longASCIIEdit},
		{"long_Unicode", longUnicode, longUnicodeEdit},
		{"long_vs_short", strings.Repeat("abcde", 40), "abcdeabd"},
		{"shared_affixes", sharedPrefix + "the Americas segment", sharedPrefix + "the Americas region"},
	}

	for _, tc := range cases {
		b.Run(tc.name+"/fast", func(b *testing.B) {
			b.ReportAllocs()
			tmp := 0
			for n := 0; n < b.N; n++ {
				tmp = Distance(tc.a, tc.b)
			}
			sink = tmp
		})
		b.Run(tc.name+"/dp_ref", func(b *testing.B) {
			b.ReportAllocs()
			tmp := 0
			for n := 0; n < b.N; n++ {
				tmp = referenceRuneDistance(tc.a, tc.b)
			}
			sink = tmp
		})
	}
}

func BenchmarkDistanceParallel(b *testing.B) {
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		tmp := 0
		for pb.Next() {
			tmp = Distance("levenshtein", "frankenstein")
		}
		sink = tmp
	})
}

func BenchmarkMatrix(b *testing.B) {
	labels := []string{
		"Total net revenues",
		"Total operating revenues",
		"Cost of revenues",
		"Cost of goods sold",
		"Gross profit",
		"Gross margin",
		"Research and development",
		"Sales and marketing",
		"General and administrative",
		"Total operating expenses",
		"Operating income",
		"Net income attributable to common stockholders",
		"Diluted earnings per share",
		"Cash and cash equivalents",
		"Accounts receivable, net",
		"Total current assets",
	}
	b.ReportAllocs()
	for n := 0; n < b.N; n++ {
		sinkMatrix = Matrix(labels)
	}
}
