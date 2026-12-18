package server

import (
	"net/http"
	"strings"
)

// This server's own relay (the UDP relay on --udp, the WS relay on /relay) as one of the relays a call may go on,
// managed in the console like a relay server (Servers › This platform):
//   - mode on: a choice like the relay servers (the account's choice "platform", the nearest by the callee's
//     measurement, the most room); fallback: only when no relay server can take the call (offline, full, not in
//     the plan), never chosen; off: never. When nothing may take a call it goes on without relays (punching only),
//     logged; the calls already on it keep their relays (a side's relay_switch stays beside its other side).
//   - plans: the plan levels whose calls may use it (none: every plan), in each mode.
//   - capacity: its allocations at most (2 a call; the relay servers' capacity counts the same way); full, it is not
//     taken. 0: no limit, in fallback only (on needs a capacity: its load is what it is chosen by).
//   - region: shown to users beside it (the regions library).
//   - not set in the console: from --relay-capacity (above 0: on with that capacity; 0: fallback with no limit, as
//     before this setting). Its UDP port stays open whatever the mode: the NAT probe's E1 answers there.

const (
	localOn       = "on"
	localFallback = "fallback"
	localOff      = "off"
	localCapMax   = 1 << 20
)

// localDefault: the setting --relay-capacity stands for
func localDefault(capacity int) LocalRelay {
	if capacity > 0 {
		return LocalRelay{Mode: localOn, Capacity: capacity}
	}
	return LocalRelay{Mode: localFallback}
}

// setLocal: the console's setting (nil: --relay-capacity's)
func (r *Relay) setLocal(l *LocalRelay) {
	v := localDefault(0)
	if h, ok := r.host.(*Server); ok {
		v = localDefault(h.cfg.LocalRelayCap)
	}
	if l != nil {
		v = *l
		v.Plans = append([]int(nil), l.Plans...)
	}
	r.mu.Lock()
	r.local = v
	r.mu.Unlock()
}

// localSnap: the setting and the allocations on this server (r.mu held)
func (r *Relay) localSnap() (LocalRelay, int) { return r.local, len(r.byHint) }

// localNow: the same, locking
func (r *Relay) localNow() (LocalRelay, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.localSnap()
}

// localFor: whether a new call of a plan at level may go on this server: as a choice (last false: mode on), or as
// the last resort (last: on or fallback); within its plans and its capacity
func (r *Relay) localFor(level int, last bool) bool {
	if !r.hasLocal() {
		return false
	}
	l, allocs := r.localNow()
	switch {
	case l.Mode == localOff, l.Mode == localFallback && !last, l.Mode != localOn && l.Mode != localFallback:
		return false
	}
	return planIn(l.Plans, level) && (l.Capacity == 0 && l.Mode == localFallback || allocs < l.Capacity)
}

// localLoad: this server's load as a choice among the relay servers (allocations / capacity); ok false when it is
// not one (not on, not in the plan, no capacity)
func (r *Relay) localLoad(level int) (float64, bool) {
	if !r.hasLocal() {
		return 0, false
	}
	l, allocs := r.localNow()
	if l.Mode != localOn || l.Capacity <= 0 || !planIn(l.Plans, level) {
		return 0, false
	}
	return float64(allocs) / float64(l.Capacity), true
}

// localRow: the console's row for this server's relay
func (s *Server) localRow() obj {
	l, allocs := s.relay.localNow()
	plans := l.Plans
	if plans == nil {
		plans = []int{}
	}
	return obj{"allocs": allocs, "udp": s.relayUDP(), "ws": s.relayWS(), "has": s.relay.hasLocal(), "mode": l.Mode,
		"plans": plans, "capacity": l.Capacity, "region": l.Region, "default_capacity": s.cfg.LocalRelayCap,
		"set": s.localSet()}
}

// localSet: whether the console has set it (else --relay-capacity's)
func (s *Server) localSet() bool {
	set := false
	s.store.Do(func(st *State) bool { set = st.Settings.LocalRelay != nil; return false })
	return set
}

// POST /api/admin/local-relay {mode, plans, capacity, region}: this server's relay; {reset: true} back to
// --relay-capacity's. New calls follow at once; the ones on it keep their relays.
func (w *web) adminLocalRelay(q *req) {
	var d struct {
		Mode     string `json:"mode"`
		Plans    []int  `json:"plans"`
		Capacity int    `json:"capacity"`
		Region   string `json:"region"`
		Reset    bool   `json:"reset"`
	}
	if !q.body(&d) {
		return
	}
	var set *LocalRelay
	if !d.Reset {
		d.Mode = strings.TrimSpace(d.Mode)
		switch {
		case d.Mode != localOn && d.Mode != localFallback && d.Mode != localOff:
			q.fail(http.StatusBadRequest, "err_bad_request")
			return
		case d.Capacity < 0 || d.Capacity > localCapMax, d.Mode == localOn && d.Capacity == 0:
			q.fail(http.StatusBadRequest, "err_local_capacity")
			return
		}
		set = &LocalRelay{Mode: d.Mode, Capacity: d.Capacity}
	}
	w.s.store.Do(func(st *State) bool {
		if set != nil {
			set.Plans = cleanPlans(st, d.Plans)
			set.Region = ensureRegion(st, d.Region)
		}
		st.Settings.LocalRelay = set
		return true
	})
	w.s.relay.setLocal(set)
	what := "reset"
	if set != nil {
		what = set.Mode
	}
	w.did(q, "local_relay", what)
	q.ok(w.s.localRow())
}
