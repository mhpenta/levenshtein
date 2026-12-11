// Package levenshtein computes Unicode Levenshtein edit distance using Myers'
// bit-parallel algorithm with pooled, cache-friendly state.
//
// It is an optimized, thread-safe, full-Unicode evolution of
// https://github.com/ka-weihe/fast-levenshtein.
package levenshtein

import (
	"sync"
	"unicode/utf8"
	"unsafe"
)

const (
	// eqSlots is the capacity of the overflow table. A bit vector covers at
	// most 64 code points, so a 128-entry table never exceeds half load and
	// never grows.
	eqSlots = 128

	// Pool retention caps prevent a single huge outlier input from pinning
	// multi-megabyte backing slices in sync.Pool indefinitely.
	maxPooledRunes = 4096 // 16 KiB per rune buffer
	maxPooledWords = 128  // 1 KiB per carry buffer (covers up to 8,192 code points)
)

// Distance returns the Levenshtein edit distance between a and b in Unicode
// code points. Invalid UTF-8 bytes are treated as replacement characters
// (U+FFFD), matching []rune conversion.
//
// Distance is safe for concurrent use by multiple goroutines and allocates zero
// bytes on the steady-state hot path.
func Distance(a, b string) int {
	if a == b {
		return 0
	}
	if len(a) == 0 {
		return utf8.RuneCountInString(b)
	}
	if len(b) == 0 {
		return utf8.RuneCountInString(a)
	}
	// One Get/Put pair with no early return between them: this goroutine owns
	// the state for the whole call and always hands it back cleanly cleared.
	st := statePool.Get().(*state)
	d := st.distance(a, b)
	putState(st)
	return d
}

// Matrix returns the symmetric pairwise Levenshtein distance matrix for values,
// where result[i][j] == Distance(values[i], values[j]).
//
// Only the upper triangle is computed and mirrored, and a single pooled state
// is reused across all pairs.
func Matrix(values []string) [][]int {
	n := len(values)
	mat := make([][]int, n)
	if n == 0 {
		return mat
	}
	// Allocate backing storage in one contiguous slice to minimize allocations.
	flat := make([]int, n*n)
	for i := range mat {
		mat[i] = flat[i*n : (i+1)*n]
	}
	if n == 1 {
		return mat
	}

	st := statePool.Get().(*state)
	defer putState(st)

	for i := 0; i < n; i++ {
		ai := values[i]
		for j := i + 1; j < n; j++ {
			bj := values[j]
			if ai == bj {
				continue
			}
			var d int
			switch {
			case len(ai) == 0:
				d = utf8.RuneCountInString(bj)
			case len(bj) == 0:
				d = utf8.RuneCountInString(ai)
			default:
				d = st.distance(ai, bj)
			}
			mat[i][j] = d
			mat[j][i] = d
		}
	}
	return mat
}

// state holds every buffer a Distance call needs so that repeated calls
// allocate nothing.
type state struct {
	eq eqTable
	ph []uint64
	mh []uint64
	ra []rune
	rb []rune
}

var statePool = sync.Pool{New: func() any { return new(state) }}

func putState(st *state) {
	if cap(st.ra) > maxPooledRunes {
		st.ra = nil
	}
	if cap(st.rb) > maxPooledRunes {
		st.rb = nil
	}
	if cap(st.ph) > maxPooledWords || cap(st.mh) > maxPooledWords {
		st.ph = nil
		st.mh = nil
	}
	statePool.Put(st)
}

// distance does the work on state the calling goroutine owns exclusively.
func (st *state) distance(a, b string) int {
	if asciiOnly(a) && asciiOnly(b) {
		// For ASCII, bytes and code points coincide, so trimming and length
		// comparisons can work on the bytes directly.
		a, b = trimCommonBytes(a, b)
		switch {
		case len(a) == 0:
			return len(b)
		case len(b) == 0:
			return len(a)
		}
		if len(b) > len(a) {
			a, b = b, a
		}
		if len(b) <= 64 {
			return m64(byteView(b), byteView(a), &st.eq)
		}
		return mx(byteView(a), byteView(b), st)
	}

	st.ra = appendRunes(st.ra, a)
	st.rb = appendRunes(st.rb, b)
	ra, rb := trimCommonRunes(st.ra, st.rb)
	switch {
	case len(ra) == 0:
		return len(rb)
	case len(rb) == 0:
		return len(ra)
	}
	if len(rb) > len(ra) {
		ra, rb = rb, ra
	}
	if len(rb) <= 64 {
		return m64(rb, ra, &st.eq)
	}
	return mx(ra, rb, st)
}

type eqSlot struct {
	key  int32 // code point + 1; zero means the slot is empty
	mask uint64
}

// eqTable maps a code point to the bit mask of its positions in the current bit
// vector. Latin-1 code points, which cover ASCII and the accented letters that
// dominate real input, index low directly; the rest live in slots.
type eqTable struct {
	low     [256]uint64
	slots   [eqSlots]eqSlot
	touched [eqSlots]uint8
	nTouch  int
}

func (t *eqTable) add(c rune, mask uint64) {
	if uint32(c) < uint32(len(t.low)) {
		t.low[uint8(c)] |= mask
		return
	}
	t.addSlow(c, mask)
}

func (t *eqTable) addSlow(c rune, mask uint64) {
	key := int32(c) + 1
	for i := eqIndex(c); ; i = (i + 1) & (eqSlots - 1) {
		switch t.slots[i].key {
		case key:
			t.slots[i].mask |= mask
			return
		case 0:
			t.slots[i].key = key
			t.slots[i].mask = mask
			t.touched[t.nTouch] = uint8(i)
			t.nTouch++
			return
		}
	}
}

func (t *eqTable) get(c rune) uint64 {
	if uint32(c) < uint32(len(t.low)) {
		return t.low[uint8(c)]
	}
	return t.getSlow(c)
}

func (t *eqTable) getSlow(c rune) uint64 {
	key := int32(c) + 1
	for i := eqIndex(c); ; i = (i + 1) & (eqSlots - 1) {
		switch t.slots[i].key {
		case key:
			return t.slots[i].mask
		case 0:
			return 0
		}
	}
}

func eqIndex(c rune) uint32 {
	return (uint32(c) * 2654435761) >> (32 - 7)
}

// eqClear returns the table to its empty state after a bit vector is done with
// it. Latin-1 entries are zeroed one by one from the vector that set them, and
// the overflow slots are dropped as a group: removing single keys from a
// linear-probe table would break the probe chains of the keys still present.
func eqClear[E seqElem](t *eqTable, vec []E) {
	for i := 0; i < len(vec); i++ {
		if c := uint32(vec[i]); c < uint32(len(t.low)) {
			t.low[uint8(c)] = 0
		}
	}
	for i := 0; i < t.nTouch; i++ {
		t.slots[t.touched[i]] = eqSlot{}
	}
	t.nTouch = 0
}

// seqElem covers the two element types the algorithms run over: bytes for the
// ASCII path and runes for everything else. Both instantiations index plain
// slices, so neither pays for an interface call in the inner loop.
type seqElem interface {
	~uint8 | ~int32
}

// m64 is Myers' bit-parallel edit distance with the whole bit vector in one
// word. vec must hold 1..64 elements; txt may be any length.
func m64[E seqElem](vec, txt []E, eq *eqTable) int {
	n := len(vec)
	for i := 0; i < n; i++ {
		eq.add(rune(vec[i]), uint64(1)<<uint(i))
	}
	pv := ^uint64(0)
	mv := uint64(0)
	sc := n
	last := uint(n - 1)
	for _, c := range txt {
		eqv := eq.get(rune(c))
		xv := eqv | mv
		eqv |= ((eqv & pv) + pv) ^ pv
		mv |= ^(eqv | pv)
		pv &= eqv
		sc += int((mv >> last) & 1)
		sc -= int((pv >> last) & 1)
		mv = (mv << 1) | 1
		pv = (pv << 1) | ^(xv | mv)
		mv &= xv
	}
	eqClear(eq, vec)
	return sc
}

// mx is the multi-word form: vec is processed in 64-element blocks, and the
// horizontal carries for txt are kept in bit words across blocks.
func mx[E seqElem](txt, vec []E, st *state) int {
	n := len(txt)
	m := len(vec)
	hsize := 1 + (n-1)/64
	vsize := 1 + (m-1)/64
	if cap(st.ph) < hsize {
		st.ph = make([]uint64, hsize)
		st.mh = make([]uint64, hsize)
	}
	phc := st.ph[:hsize]
	mhc := st.mh[:hsize]
	for i := range phc {
		phc[i] = ^uint64(0)
		mhc[i] = 0
	}

	eq := &st.eq
	sc := uint64(m)
	scoreShift := uint((m - 1) & 63)
	for j := 0; j < vsize; j++ {
		start := j * 64
		end := start + 64
		if end > m {
			end = m
		}
		for k := start; k < end; k++ {
			eq.add(rune(vec[k]), uint64(1)<<uint(k&63))
		}

		// Only the final block carries the score, and masking it costs less in
		// the inner loop than a branch on a loop-invariant condition.
		scoreMask := uint64(0)
		if j == vsize-1 {
			scoreMask = 1
		}
		pv := ^uint64(0)
		mv := uint64(0)
		// Walk txt one carry word at a time so the loads, stores and bounds
		// checks for phc and mhc happen once per 64 elements, not per element.
		for w := 0; w < hsize; w++ {
			base := w * 64
			lim := n - base
			if lim > 64 {
				lim = 64
			}
			// Consume the old carry bits from the low end and collect the new
			// ones at the high end, so the loop only ever shifts by one and
			// needs no variable shift amounts.
			phIn := phc[w]
			mhIn := mhc[w]
			phOut := uint64(0)
			mhOut := uint64(0)
			for _, c := range txt[base : base+lim] {
				eqv := eq.get(rune(c))
				pb := phIn & 1
				mb := mhIn & 1
				phIn >>= 1
				mhIn >>= 1
				xv := eqv | mv
				xh := ((((eqv | mb) & pv) + pv) ^ pv) | eqv | mb
				ph := mv | ^(xh | pv)
				mh := pv & xh
				sc += (ph >> scoreShift) & scoreMask
				sc -= (mh >> scoreShift) & scoreMask
				phOut = (phOut >> 1) | (ph & (1 << 63))
				mhOut = (mhOut >> 1) | (mh & (1 << 63))
				ph = (ph << 1) | pb
				mh = (mh << 1) | mb
				pv = mh | ^(xv | ph)
				mv = ph & xv
			}
			// Bits above lim are never read back, so the shift that realigns
			// bit zero can leave them clear.
			phc[w] = phOut >> (64 - uint(lim))
			mhc[w] = mhOut >> (64 - uint(lim))
		}
		eqClear(eq, vec[start:end])
	}
	return int(sc)
}

func asciiOnly(s string) bool {
	i := 0
	for ; i+8 <= len(s); i += 8 {
		w := uint64(s[i]) | uint64(s[i+1])<<8 | uint64(s[i+2])<<16 | uint64(s[i+3])<<24 |
			uint64(s[i+4])<<32 | uint64(s[i+5])<<40 | uint64(s[i+6])<<48 | uint64(s[i+7])<<56
		if w&0x8080808080808080 != 0 {
			return false
		}
	}
	var bits byte
	for ; i < len(s); i++ {
		bits |= s[i]
	}
	return bits < utf8.RuneSelf
}

// byteView reads a string's bytes without copying them. The result is only ever
// read, never written or retained.
func byteView(s string) []byte {
	return unsafe.Slice(unsafe.StringData(s), len(s))
}

// trimCommonBytes drops the shared prefix and suffix of two ASCII strings. The
// distance between the remainders equals the distance between the originals.
func trimCommonBytes(a, b string) (string, string) {
	n := min(len(a), len(b))
	i := 0
	for i < n && a[i] == b[i] {
		i++
	}
	a, b = a[i:], b[i:]
	n -= i
	j := 0
	for j < n && a[len(a)-1-j] == b[len(b)-1-j] {
		j++
	}
	return a[:len(a)-j], b[:len(b)-j]
}

// trimCommonRunes is trimCommonBytes for decoded input, where a shared byte
// prefix would not be a shared code point prefix: in "é" the byte 0xc3 opens a
// two-byte rune, while in the invalid "\xc3x" it stands alone as U+FFFD.
func trimCommonRunes(a, b []rune) ([]rune, []rune) {
	n := min(len(a), len(b))
	i := 0
	for i < n && a[i] == b[i] {
		i++
	}
	a, b = a[i:], b[i:]
	n -= i
	j := 0
	for j < n && a[len(a)-1-j] == b[len(b)-1-j] {
		j++
	}
	return a[:len(a)-j], b[:len(b)-j]
}

// appendRunes decodes s into dst, reusing its capacity. Invalid bytes decode to
// one replacement character each, matching []rune(s).
func appendRunes(dst []rune, s string) []rune {
	if cap(dst) < len(s) {
		dst = make([]rune, 0, len(s))
	}
	dst = dst[:0]
	for _, r := range s {
		dst = append(dst, r)
	}
	return dst
}
