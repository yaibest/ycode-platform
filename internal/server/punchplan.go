package server

import (
	"encoding/json"
	"net"
	"strings"
)

// The planner (nat-traversal.md 7.1, 7.2; signaling.md "punch_start"): both
// sides' profiles in, one round's plan out. A pure function: no clock, no
// locks, no I/O. It knows the whole decision table; which of its strategies
// are executed is the caller's (punchExecutes): in this version S1 (with S0's
// IPv6 candidates and host4 for the same public IP); S2, S3, S4 and S2B are
// planned and deferred (the call stays on the relay, its record says
// "deferred:<strategy>"), for step 4 to switch on.

// natProfile: what the planner reads of a side's nat (signaling.md "公共字段"; libnpf nat.c npf_node_write_nat)
type natProfile struct {
	UDP      bool   `json:"udp"`
	Secure   bool   `json:"secure"`
	Map      string `json:"map"`    // EIM, ADM, APDM, UNKNOWN
	Alloc    string `json:"alloc"`  // PRESERVE, SEQUENTIAL, BLOCK, RANDOM, UNKNOWN
	Delta    int    `json:"delta"`  // SEQUENTIAL's step
	Block    []int  `json:"block"`  // BLOCK's range
	Filter   string `json:"filter"` // EIF, ADF, APDF, UNKNOWN
	Open     bool   `json:"open"`
	IPVaries bool   `json:"ip_varies"`
	Lead     bool   `json:"lead"` // a host firewall: this side sends first, S1 starts at start_at too
	PubIP    string `json:"pub_ip"`
}

// parseNat: a side's profile; an absent or broken one is UDP without anything known (libnpf's old nodes)
func parseNat(raw json.RawMessage) natProfile {
	p := natProfile{UDP: true}
	if len(raw) == 0 || json.Unmarshal(raw, &p) != nil {
		return natProfile{UDP: true, Map: "UNKNOWN", Alloc: "UNKNOWN", Filter: "UNKNOWN"}
	}
	var u struct {
		UDP *bool `json:"udp"`
	}
	if json.Unmarshal(raw, &u) == nil && u.UDP == nil {
		p.UDP = true
	}
	for _, f := range []*string{&p.Map, &p.Alloc, &p.Filter} {
		*f = strings.ToUpper(clip(*f, 16))
		if *f == "" {
			*f = "UNKNOWN"
		}
	}
	if len(p.Block) != 2 {
		p.Block = nil
	}
	return p
}

// the table's classes of a side (7.1's rows and columns)
const (
	clsOpen   = iota // no NAT, or a router's mapping (mapped candidate)
	clsEasy          // EIM
	clsSeq           // ADM / APDM, sequential ports
	clsBlock         // ADM / APDM, a port block
	clsRandom        // ADM / APDM, random ports; UNKNOWN mapping counts as this (7.1's last line)
)

// planSide: one side as the planner sees it
type planSide struct {
	Nat       natProfile
	Mapped    bool // a mapped candidate (PCP / NAT-PMP) passed the checks
	Host6     bool // a host6 candidate passed the checks (S0)
	Cands     int  // its candidates the other side would get (filtered, this call)
	PubOK     bool // its pub_ip is one the platform saw (security.md 11.1): spraying at it allowed
	PubIP     string
	HardAfter bool // a busy round of this side: its later rounds count as hard (signaling.md busy)
}

func (p *planSide) class() int {
	switch {
	case p.Nat.Open || p.Mapped:
		return clsOpen
	case p.Nat.Map == "EIM" && !p.HardAfter:
		return clsEasy
	case p.Nat.Map == "ADM" || p.Nat.Map == "APDM":
		switch p.Nat.Alloc {
		case "SEQUENTIAL":
			return clsSeq
		case "BLOCK":
			return clsBlock
		}
	}
	return clsRandom // UNKNOWN mapping, RANDOM / PRESERVE / UNKNOWN ports: as the table's last line
}

// planHistory: what the call's earlier rounds changed for the next (7.1, 7.3)
type planHistory struct {
	FilterS1Failed bool // an S1 given by filtering failed: the table's own strategy from now on
	Host4Failed    bool // the same-public-IP host4 round failed
}

// plan: one round. Strategy "" with Skip "no_strategy": punch_start's skip; Deferred: a strategy this version
// plans but does not run (no round is sent)
type plan struct {
	Strategy string // S0, S1, S2, S3, S4, S2B
	Easy     int    // S2 / S3 / S4: the side that is easy (S4: the sprayer); -1 none
	Skip     string // no_strategy
	Deferred string // the table's strategy when it is not executed here
	ByFilter bool   // an S1 given by the easy side's filtering (7.1): its failure changes the next plan
	Host4    bool   // the same-public-IP round (host4 first)
	IPv6     bool   // both sides have host6: S0 in parallel
	Lead     bool   // a side has lead: start_at even for S1
	Unverify bool   // a spraying strategy wanted, a side's pub_ip unverified: S1 only (security.md 11.1)
	Why      string // a word for the log and the record
}

// key: what "the plan changed" compares (signaling.md: not punch_id, punch_key, round, start_at)
func (p plan) key() string {
	return p.Strategy + "|" + p.Skip + "|" + p.Deferred + "|" + string(rune('0'+p.Easy+1)) + "|" +
		map[bool]string{true: "f", false: ""}[p.ByFilter] + map[bool]string{true: "h", false: ""}[p.Host4] +
		map[bool]string{true: "6", false: ""}[p.IPv6]
}

// punchExecutes: the strategies this version runs; the others are planned and deferred (step 4)
func punchExecutes(s string) bool { return s == "S0" || s == "S1" }

// tablePlan: 7.1's cell for a (row) and b (column), with S1 by filtering; Easy is 0 (a) or 1 (b)
func tablePlan(a, b *planSide, h planHistory) plan {
	ca, cb := a.class(), b.class()
	sw := false
	if ca > cb { // the table's upper triangle: a the easier side
		a, b, ca, cb = b, a, cb, ca
		sw = true
	}
	side := func(i int) int { // i: 0 the easier (a here), 1 the other, into the caller's sides
		if sw {
			return 1 - i
		}
		return i
	}
	p := plan{Easy: -1}
	switch {
	case ca == clsOpen:
		// direct (the other side active): both probe the candidates; S1's executor
		p.Strategy, p.Why = "S1", "open"
	case ca == clsEasy && cb == clsEasy:
		p.Strategy, p.Why = "S1", "eim"
	case ca == clsEasy:
		// the easy side's filtering lets the hard side's main socket in: S1 (7.1 "按过滤选 S1")
		if !h.FilterS1Failed && (a.Nat.Filter == "EIF" || a.Nat.Filter == "ADF" && !b.Nat.IPVaries) {
			p.Strategy, p.ByFilter, p.Why = "S1", true, "filter"
			break
		}
		p.Easy = side(0)
		if cb == clsSeq {
			p.Strategy, p.Why = "S2", "sequential"
		} else {
			p.Strategy, p.Why = "S3", map[int]string{clsBlock: "block", clsRandom: "random"}[cb]
		}
	default: // both hard
		eif := a.Nat.Filter == "EIF" || b.Nat.Filter == "EIF"
		adf := a.Nat.Filter == "ADF" || b.Nat.Filter == "ADF"
		known := a.Nat.Filter != "UNKNOWN" && b.Nat.Filter != "UNKNOWN"
		switch {
		case eif && !h.FilterS1Failed:
			p.Strategy, p.ByFilter, p.Why = "S1", true, "filter"
		case eif || adf:
			p.Strategy, p.Why = "S4", "filter"
			// the sprayer: the side whose peer's filter lets it in (the other's EIF / ADF)
			if b.Nat.Filter == "EIF" || b.Nat.Filter == "ADF" {
				p.Easy = side(0)
			} else {
				p.Easy = side(1)
			}
		case ca == clsSeq && cb == clsSeq:
			p.Strategy, p.Why = "S2B", "sequential"
		case !known:
			// the filtering not measured (an old node): S1 as before
			p.Strategy, p.Why = "S1", "unknown filter"
		default:
			p.Skip, p.Why = "no_strategy", "both hard"
		}
	}
	return p
}

// planRound: the next round's plan (7.1 with S0 and the same public IP); a, b: caller, callee
func planRound(a, b *planSide, sameIP bool, h planHistory) plan {
	p := tablePlan(a, b, h)
	p.IPv6 = a.Host6 && b.Host6
	p.Lead = a.Nat.Lead || b.Nat.Lead
	// spraying needs the target's pub_ip seen (security.md 11.1): else only S1 this round
	if p.Strategy != "" && !punchExecutes(p.Strategy) && !(a.PubOK && b.PubOK) {
		p.Strategy, p.Easy, p.ByFilter, p.Unverify, p.Why = "S1", -1, false, true, "unverified"
	}
	if p.Strategy != "" && !punchExecutes(p.Strategy) {
		p.Deferred, p.Strategy = p.Strategy, ""
	}
	// the same public IP: one NAT, host4 first (7.1 "同一公网 IP"); a round even where the table defers
	if sameIP && !h.Host4Failed && p.Strategy == "" {
		p = plan{Strategy: "S1", Easy: -1, Host4: true, IPv6: p.IPv6, Lead: p.Lead, Why: "same public IP", Deferred: p.Deferred,
			Skip: ""}
	} else if sameIP && !h.Host4Failed {
		p.Host4 = true
	}
	// S0: IPv6 in every strategy; where IPv4 has nothing to run, an IPv6 round of its own
	if p.Strategy == "" && p.IPv6 {
		p.Strategy, p.Skip, p.Why = "S0", "", "ipv6"
	}
	return p
}

// pubIPOf: the side's public IPv4 for the same-public-IP test (a seen one only)
func sameIPs(a, b []net.IP) bool {
	for _, x := range a {
		for _, y := range b {
			if x.Equal(y) {
				return true
			}
		}
	}
	return false
}
