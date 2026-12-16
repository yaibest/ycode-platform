package server

import (
	"sort"
	"strconv"
)

// A round's numbers per side (signaling.md punch_start; nat-traversal.md 7.3–7.8, 8), as libnpf's executors read
// them (src/call/call_punch.c call_on_punch_start, src/punch/punch_ev.c): S2, S3 and S4 run on the S3 executor, the
// "easy" side spraying from its main socket at the peer's public IP (range, m_total, pps; S2's easy side also
// peer_delta and peer_n for the ports after the hard side's measured q0), the "hard" side opening n_sockets fresh
// sockets that probe the easy side's srflx; S2B both sides alike (peer_delta: the other's step, window, passes).
// A pure function of the plan and the sides; the limits of section 8 are applied here and asserted by the tests.

const (
	sprayM        = 2000 // S2 / S3 / S4: probes the sprayer sends (7.4: 2000; section 8: at most 2000 a round)
	sprayPPS      = 200  // their rate (section 8: at most 200 a second)
	hardN         = 256  // the hard side's fresh sockets (7.4; section 8: at most 256)
	blockNMin     = 16   // a port block's side opens 1/8 of the block, in [16, 256] (7.4)
	sprayLeadMs   = 150  // S2 / S3 / S4's timeout: 150 ms + M / rate + 1.5 s (7.4)
	sprayTailMs   = 1500 //
	s1TimeoutMs   = 8000 // S1 and S0 (7.2)
	s2bTimeoutMs  = 12000
	s2bWindow     = 32 // S2B's W and passes (7.6): each side takes at most 4W + 5 = 133 mappings (section 8)
	s2bPasses     = 4
	s2bMappingMax = 4*s2bWindow + 5
	blockWiden    = 256  // a measured port block widened by this on each side (its few samples underestimate it)
	seenWiden     = 256  // a range seen in rounds widened by this on each side (7.8 "略为放宽")
	seenSpanMax   = 4096 // the seen ports make a range only within fewer ports than this (7.8)
	seenOneHalf   = 512  // one seen port outside the measured block: the range around it (7.8)
	portLow       = 1024 // libnpf sprays no port below this
)

// sidePar: one side's part of punch_start
type sidePar struct {
	Side      string // "easy" (S1, S0, S2B too), "hard" (S2 / S3: the socket opener; S4: the receiver)
	Range     []int  // the spray's [lo, hi] (lo > hi wraps past 65535); nil every port
	M, PPS    int    // the spray's total and rate (the sprayer only)
	N         int    // n_sockets (the hard side only)
	PeerDelta int    // S2's easy side: the hard side's step; S2B: the other side's
	PeerN     int    // S2's easy side: the hard side's sockets
	Early     bool   // starts 100 ms before start_at (the hard side of S2 / S3 / S4: its mappings first)
}

// roundPar: both sides' numbers and the round's
type roundPar struct {
	S         [2]sidePar
	Window    int // S2B
	Passes    int
	TimeoutMs int
	Synced    bool // start_at for both (S2, S3, S4, S2B; S1 and S0 only with lead)
	Guessed   bool // a guessed range is sprayed (the probe's block, S2's pred): its failure means every port (7.3)
}

func (r roundPar) key() string {
	k := strconv.Itoa(r.TimeoutMs) + "/" + strconv.Itoa(r.Window) + "/" + strconv.Itoa(r.Passes)
	for _, s := range r.S {
		k += "|" + s.Side + ":" + strconv.Itoa(s.M) + ":" + strconv.Itoa(s.N) + ":" + strconv.Itoa(s.PeerDelta) + ":" +
			strconv.Itoa(s.PeerN)
		for _, x := range s.Range {
			k += ":" + strconv.Itoa(x)
		}
	}
	return k
}

// hardSide: the side opening fresh sockets (S2 / S3's hard side, S4's receiver), -1 none
func (r roundPar) hardSide() int {
	for i := range r.S {
		if r.S[i].Side == "hard" {
			return i
		}
	}
	return -1
}

// planParams: the numbers of plan p's round (sides: caller, callee)
func planParams(p plan, sides [2]*planSide, h planHistory) roundPar {
	r := roundPar{TimeoutMs: s1TimeoutMs, Synced: p.Lead}
	r.S[0].Side, r.S[1].Side = "easy", "easy"
	switch p.Strategy {
	case "S2", "S3", "S4":
		if p.Easy < 0 || p.Easy > 1 {
			return r
		}
		e, x := p.Easy, 1-p.Easy // the sprayer, the socket opener
		hard := sides[x]
		es := &r.S[e]
		r.S[x].Side, r.S[x].Early = "hard", true
		es.M, es.PPS = sprayM, sprayPPS
		// what is sprayed: a range seen (7.8: kept after a guessed one missed), else a guess unless one missed (7.3)
		if hard.Learned != nil {
			es.Range = hard.Learned
		} else if !h.RangeMissed {
			switch {
			case p.Strategy == "S2" && hard.Pred > 0:
				d := delta(hard.Nat)
				es.Range = ring(hard.Pred, hard.Pred+4*hardN*d)
			case p.Strategy != "S2" && hard.Nat.Alloc == "BLOCK":
				es.Range = widened(hard.Nat.Block, blockWiden)
			}
			r.Guessed = es.Range != nil
		}
		r.S[x].N = hardN
		if bs := blockSpan(hard.Nat); bs > 0 { // a port block: 1/8 of it (7.4)
			if n := bs / 8; n < hardN {
				r.S[x].N = max(n, blockNMin)
			}
		}
		if p.Strategy == "S2" {
			es.PeerDelta, es.PeerN = delta(hard.Nat), r.S[x].N
		}
		// S4's sprayer is hard too: every probe a new mapping; a port block's at most half the block (section 8)
		if p.Strategy == "S4" && sides[e].Nat.Alloc == "BLOCK" {
			if half := max(measuredSpan(sides[e].Nat)/2, 1); half < es.M {
				es.M = half
			}
		}
		r.TimeoutMs = sprayLeadMs + (es.M*1000+es.PPS-1)/es.PPS + sprayTailMs
		r.Synced = true
	case "S2B":
		r.Window, r.Passes, r.TimeoutMs, r.Synced = s2bWindow, s2bPasses, s2bTimeoutMs, true
		r.S[0].PeerDelta, r.S[1].PeerDelta = delta(sides[1].Nat), delta(sides[0].Nat)
	}
	return limited(r)
}

// limited: section 8's limits on whatever the numbers came to (sockets, probes, rate; S2B's mappings)
func limited(r roundPar) roundPar {
	for i := range r.S {
		s := &r.S[i]
		s.N = min(max(s.N, 0), hardN)
		s.M = min(max(s.M, 0), sprayM)
		if s.PPS > sprayPPS {
			s.PPS = sprayPPS
		}
	}
	if r.Window*r.Passes+r.Passes+1 > s2bMappingMax { // W·passes destinations, a spacer a pass, the measuring one
		r.Window, r.Passes = s2bWindow, s2bPasses
	}
	return r
}

// delta: a sequential NAT's step (1 when unknown: libnpf's own default), in [1, 64]
func delta(n natProfile) int {
	if n.Delta < 1 || n.Delta > 64 {
		return 1
	}
	return n.Delta
}

// ring: [lo, hi] on the port circle (lo > hi wraps past 65535), 0 kept out
func ring(lo, hi int) []int {
	l, h := ((lo%65536)+65536)%65536, ((hi%65536)+65536)%65536
	if l == 0 {
		l = 1
	}
	if h == 0 {
		h = 65535
	}
	return []int{l, h}
}

// span: the ports in [lo, hi] on the circle
func span(lo, hi int) int { return ((hi-lo)%65536+65536)%65536 + 1 }

// measuredSpan: a BLOCK profile's ports as measured, 0 none
func measuredSpan(n natProfile) int {
	if n.Alloc != "BLOCK" || len(n.Block) != 2 || n.Block[0] < 1 || n.Block[1] < 1 || n.Block[0] > 65535 || n.Block[1] > 65535 {
		return 0
	}
	return span(n.Block[0], n.Block[1])
}

// blockSpan: a BLOCK profile's ports after widening, 0 none
func blockSpan(n natProfile) int {
	if measuredSpan(n) == 0 {
		return 0
	}
	w := widened(n.Block, blockWiden)
	if w == nil {
		return 65536 - portLow
	}
	return span(w[0], w[1])
}

// widened: [lo, hi] w more on each side; nil when that is about every port
func widened(b []int, w int) []int {
	if len(b) != 2 || b[0] < 1 || b[1] < 1 || b[0] > 65535 || b[1] > 65535 {
		return nil
	}
	if span(b[0], b[1])+2*w >= 65536-portLow {
		return nil
	}
	return ring(b[0]-w, b[1]+w)
}

// inRange: port within r (nil: every port)
func inRange(r []int, port int) bool {
	if r == nil {
		return true
	}
	return span(r[0], port) <= span(r[0], r[1])
}

// learnRange (7.8): what the ports a side saw of the other's NAT (its mappings toward this side) say of the range
// that NAT gives toward it: two or more within fewer than 4096 ports: that range (widened); one when the NAT was
// measured as a port block and the port is outside what was sprayed at it (the block widened): 512 around it. Nil
// when it says nothing (random, or one port that could be anywhere)
func learnRange(seen []int, n natProfile) []int {
	ps := map[int]bool{}
	for _, p := range seen {
		if p >= 1 && p <= 65535 {
			ps[p] = true
		}
	}
	if len(ps) == 0 {
		return nil
	}
	xs := make([]int, 0, len(ps))
	for p := range ps {
		xs = append(xs, p)
	}
	sort.Ints(xs)
	if len(xs) == 1 {
		if n.Alloc == "BLOCK" && measuredSpan(n) > 0 && !inRange(widened(n.Block, blockWiden), xs[0]) {
			return ring(xs[0]-seenOneHalf, xs[0]+seenOneHalf-1)
		}
		return nil
	}
	// the smallest circular range holding them: the complement of the largest gap
	gap, at := -1, 0
	for i := range xs {
		g := span(xs[i], xs[(i+1)%len(xs)]) - 1
		if g > gap {
			gap, at = g, i
		}
	}
	lo, hi := xs[(at+1)%len(xs)], xs[at]
	if span(lo, hi) >= seenSpanMax {
		return nil
	}
	return widened([]int{lo, hi}, seenWiden)
}
