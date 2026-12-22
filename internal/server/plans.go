package server

import (
	"strconv"
	"sync"
	"time"
)

// Plans and quotas (ycode platform.md "套餐和额度", libnpf signaling.md "流量额度"):
// levels (0 the free one every account has), a subscription raising an account
// to a level until a date, the relayed bytes billed to the callee host's owner
// per monthly period, and what happens when a period's bytes are used up.

const (
	freeBytesDefault = 200 << 20 // the free level's monthly bytes when the operator defined none
	freeKbpsDefault  = 128
	quotaSlowKbps    = 128              // a session's relay rate once its account's quota is used up
	relayFreeS       = 15               // the first seconds of a call: not billed, not rate limited
	freePerMinuteS   = 30               // free starts an account gets: seconds a minute
	freePerDayS      = 1800             // and a day
	usageHistory     = 12               // past periods kept per account
	subLogMax        = 5000             // subscription records kept; past them the oldest go
	warnAt           = 0.8              // the share of a quota that sends the "warning" event
	periodDays       = 0                // (periods are calendar months from the start: see period)
	quotaRecheck     = 60 * time.Second // (plans are read at each charge; this is for docs)
	modelTermsMax    = 8                // a plan's per-model terms at most (the console refuses more)
)

// ModelTerms: a plan's relay rate and monthly bytes for the hosts of one model (YRemote's picture needs far more than
// ycode's terminal). A model without its own terms shares the plan's; its bytes count on the plan's quota.
type ModelTerms struct {
	MonthlyBytes int64 `json:"monthly_bytes"` // 0: unlimited
	RelayKbps    int   `json:"relay_kbps"`    // 0: unlimited
}

// the free level's terms for YRemote when the operator set none (2026-12-19: 3 Mbit/s is its floor tier, 15–30 fps)
var freeModelTerms = map[string]ModelTerms{"yremote": {MonthlyBytes: 10 << 30, RelayKbps: 3000}}

type Price struct {
	Months   int    `json:"months"`
	Currency string `json:"currency"`
	Amount   int64  `json:"amount"` // the smallest unit (cents)
}

type PlanRec struct {
	Level        int                   `json:"level"`
	Name         string                `json:"name"`
	Desc         string                `json:"desc,omitempty"`
	MonthlyBytes int64                 `json:"monthly_bytes"` // 0: unlimited
	RelayKbps    int                   `json:"relay_kbps"`    // 0: unlimited
	MaxHosts     int                   `json:"max_hosts"`     // 0: unlimited (the platform's own)
	Prices       []Price               `json:"prices,omitempty"`
	Public       bool                  `json:"public"`                 // listed for users (kept with Scope: public)
	Scope        string                `json:"scope,omitempty"`        // public, custom or internal (groups.go; "" before scopes: by Public)
	ForAccounts  []string              `json:"for_accounts,omitempty"` // a custom plan: the accounts it is for (ids)
	ForGroups    []string              `json:"for_groups,omitempty"`   // and the groups
	Off          bool                  `json:"off,omitempty"`
	Tiers        []string              `json:"tiers,omitempty"`  // (before 2026-12-14: relay node tiers; migrated to the nodes' Plans at start, then cleared)
	Models       map[string]ModelTerms `json:"models,omitempty"` // per-model terms (by the host's model); a model not here: the plan's
}

// termsFor: the monthly bytes and relay rate for a host of this model on this plan
func (p PlanRec) termsFor(model string) (int64, int) {
	if t, ok := p.Models[model]; ok && model != "" {
		return t.MonthlyBytes, t.RelayKbps
	}
	return p.MonthlyBytes, p.RelayKbps
}

// billKey: what a relayed side's bytes are owed by: the account, and the host's model when it has terms of its own
// ("acct\x1fmodel"); splitKey takes it apart
func billKey(acct, model string) string {
	if acct == "" || model == "" {
		return acct
	}
	return acct + "\x1f" + model
}

func splitKey(k string) (string, string) {
	for i := 0; i < len(k); i++ {
		if k[i] == 0x1f {
			return k[:i], k[i+1:]
		}
	}
	return k, ""
}

// SubRec: one change of an account's subscription
type SubRec struct {
	At     int64  `json:"at"`
	Acct   string `json:"account"`
	Level  int    `json:"level"`
	Start  int64  `json:"start"`
	Until  int64  `json:"until"`  // 0: for ever
	Source string `json:"source"` // manual (the console), payment (later), expired
	Order  string `json:"order,omitempty"`
	By     string `json:"by,omitempty"` // the admin's account
	Note   string `json:"note,omitempty"`
}

type UsagePeriod struct {
	Start   int64            `json:"start"`
	End     int64            `json:"end"`
	Level   int              `json:"level"`
	Used    int64            `json:"used"`               // every model's bytes
	ByModel map[string]int64 `json:"by_model,omitempty"` // the bytes of hosts by model (those a host's model named)
}

type UsageRec struct {
	Cur    UsagePeriod       `json:"cur"`
	State  string            `json:"state,omitempty"`  // "", warning, exhausted: the last event sent (the plan's own quota)
	States map[string]string `json:"states,omitempty"` // the same for a model with terms of its own
	Hist   []UsagePeriod     `json:"hist,omitempty"`   // newest first
}

// usedFor: the bytes that count on the quota a host of this model uses: its model's own, or the rest (every model
// without its own terms)
func usedFor(u *UsageRec, p PlanRec, model string) int64 {
	if _, own := p.Models[model]; own && model != "" {
		return u.Cur.ByModel[model]
	}
	n := u.Cur.Used
	for m := range p.Models {
		n -= u.Cur.ByModel[m]
	}
	return n
}

func exhaustedFor(u *UsageRec, p PlanRec, model string) bool {
	q, _ := p.termsFor(model)
	return q > 0 && usedFor(u, p, model) >= q
}

func stateOf(u *UsageRec, p PlanRec, model string) string {
	if _, own := p.Models[model]; own && model != "" {
		return u.States[model]
	}
	return u.State
}

func setState(u *UsageRec, p PlanRec, model, s string) {
	if _, own := p.Models[model]; own && model != "" {
		if u.States == nil {
			u.States = map[string]string{}
		}
		u.States[model] = s
		return
	}
	u.State = s
}

func freePlan() PlanRec {
	m := map[string]ModelTerms{}
	for k, v := range freeModelTerms {
		m[k] = v
	}
	return PlanRec{Level: 0, Name: "Free", MonthlyBytes: freeBytesDefault, RelayKbps: freeKbpsDefault, Public: true, Models: m}
}

// migrateModelTerms: an operator's free level from before per-model terms gets the default ones once (a later removal
// in the console stays removed)
func migrateModelTerms(st *State) bool {
	if st.ModelTermsSet {
		return false
	}
	st.ModelTermsSet = true
	if p := st.Plans["0"]; p != nil {
		if p.Models == nil {
			p.Models = map[string]ModelTerms{}
		}
		for k, v := range freeModelTerms {
			if _, ok := p.Models[k]; !ok {
				p.Models[k] = v
			}
		}
	}
	return true
}

// planOf: the account's plan now and its level's start (the free level counts from the account's creation)
func planOf(st *State, a *AccountRec, now int64) (PlanRec, int64) {
	if a != nil && a.Level > 0 && (a.LevelUntil == 0 || a.LevelUntil > now) {
		if p := st.Plans[strconv.Itoa(a.Level)]; p != nil {
			return *p, a.LevelStart
		}
	}
	p := freePlan()
	if x := st.Plans["0"]; x != nil {
		p = *x
	}
	start := int64(0)
	if a != nil {
		start = a.Created
	}
	return p, start
}

// period: the monthly period holding now that began at start's day of the month (31 → the month's last day)
func period(start, now int64) (int64, int64) {
	if start <= 0 || start > now {
		start = now
	}
	s := time.Unix(start, 0).UTC()
	n := time.Unix(now, 0).UTC()
	months := (n.Year()-s.Year())*12 + int(n.Month()-s.Month())
	at := func(m int) time.Time {
		y, mo := s.Year(), s.Month()+time.Month(m)
		first := time.Date(y, mo, 1, s.Hour(), s.Minute(), s.Second(), 0, time.UTC)
		last := first.AddDate(0, 1, -1).Day()
		d := s.Day()
		if d > last {
			d = last
		}
		return time.Date(first.Year(), first.Month(), d, s.Hour(), s.Minute(), s.Second(), 0, time.UTC)
	}
	b := at(months)
	if b.After(n) {
		months--
		b = at(months)
	}
	return b.Unix(), at(months + 1).Unix()
}

// usageOf: the account's usage record, rolled to the current period (under the store's lock)
func usageOf(st *State, acct string, now int64) (*UsageRec, PlanRec) {
	a := st.Accounts[acct]
	p, start := planOf(st, a, now)
	ps, pe := period(start, now)
	u := st.Usage[acct]
	if u == nil {
		u = &UsageRec{}
		st.Usage[acct] = u
	}
	if u.Cur.Start != ps || u.Cur.Level != p.Level {
		if u.Cur.Start != 0 && u.Cur.Used > 0 {
			u.Hist = append([]UsagePeriod{u.Cur}, u.Hist...)
			if len(u.Hist) > usageHistory {
				u.Hist = u.Hist[:usageHistory]
			}
		}
		u.Cur = UsagePeriod{Start: ps, End: pe, Level: p.Level}
		u.State, u.States = "", nil
	}
	return u, p
}

func exhausted(u *UsageRec, p PlanRec) bool { return exhaustedFor(u, p, "") }

// ---- free starts (in memory: a restart gives them back) ----

type freeCount struct {
	minute, day   int64 // the minute's and the day's start
	minuteS, dayS int
}

type quotas struct {
	mu   sync.Mutex
	free map[string]*freeCount
	ex   map[string]bool // accounts whose quota is used up now (for the relay's fast path)
}

func newQuotas() *quotas { return &quotas{free: map[string]*freeCount{}, ex: map[string]bool{}} }

// takeFree: whether the account gets a free start for a new call (and counts it)
func (q *quotas) takeFree(acct string, now int64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	f := q.free[acct]
	if f == nil {
		f = &freeCount{}
		q.free[acct] = f
	}
	if now-f.minute >= 60 {
		f.minute, f.minuteS = now, 0
	}
	if now-f.day >= 86400 {
		f.day, f.dayS = now, 0
	}
	if f.minuteS+relayFreeS > freePerMinuteS || f.dayS+relayFreeS > freePerDayS {
		return false
	}
	f.minuteS += relayFreeS
	f.dayS += relayFreeS
	return true
}

func (q *quotas) exhausted(acct string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.ex[acct]
}

// ---- the policy at a call ----

type relayTerms struct {
	allow     bool
	billTo    string // the callee's owner ("" none: not billed)
	key       string // what its relayed bytes are owed by (billKey: the owner, and the host's model with its own terms)
	kbps      int    // 0: unlimited
	freeUntil time.Time
	reason    string // quota, owner (relays need an owner)
	level     int    // the billed account's plan level (the relay nodes its plan may use: nodes.go)
	pref      string // the billed account's relay node choice ("" automatic)
}

// relayPolicy: whether a call to this callee gets relays, and on what terms
func (s *Server) relayPolicy(callee uint64) relayTerms {
	t := relayTerms{allow: true}
	now := nowS()
	s.store.Do(func(st *State) bool {
		r := st.Nodes[strconv.FormatUint(callee, 10)]
		model := ""
		if r != nil {
			model = r.Model
		}
		if r == nil || r.Owner == "" || st.Accounts[r.Owner] == nil {
			if s.cfg.RelayNeedsOwner {
				t.allow, t.reason = false, "owner"
			} else {
				p := freePlan() // (no account to bill: the free level's rate, for the host's model)
				if x := st.Plans["0"]; x != nil {
					p = *x
				}
				_, t.kbps = p.termsFor(model)
			}
			return false
		}
		u, p := usageOf(st, r.Owner, now)
		_, kbps := p.termsFor(model)
		if _, own := p.Models[model]; !own {
			model = "" // (its bytes count on the plan's own quota)
		}
		t.billTo, t.key, t.kbps, t.level, t.pref = r.Owner, billKey(r.Owner, model), kbps, p.Level, st.Accounts[r.Owner].RelayPref
		if exhaustedFor(u, p, model) {
			t.allow, t.reason = false, "quota"
		}
		return false
	})
	if t.allow && t.billTo != "" && s.quota.takeFree(t.billTo, now) {
		t.freeUntil = time.Now().Add(relayFreeS * time.Second)
	} else if t.allow && t.billTo == "" {
		t.freeUntil = time.Now().Add(relayFreeS * time.Second)
	}
	return t
}

// hostsAllowed: whether the account may own one more host (its plan's max_hosts); num is the node asking
func (s *Server) hostsAllowed(st *State, acct string, num uint64) bool {
	a := st.Accounts[acct]
	p, _ := planOf(st, a, nowS())
	if p.MaxHosts <= 0 {
		return true
	}
	n := 0
	for _, r := range st.Nodes {
		if r.Owner == acct && r.Number != num && r.Kind != kindDesk { // (a computer's desk node is not another computer)
			n++
		}
	}
	return n < p.MaxHosts
}

// ---- metering: called by the sweep with each account's new billed bytes ----

func (s *Server) charge(bytes map[string]int64) {
	if len(bytes) == 0 {
		return
	}
	now := nowS()
	type ev struct {
		acct, state string
		data        obj
	}
	var evs []ev
	s.store.Do(func(st *State) bool {
		for key, n := range bytes {
			acct, model := splitKey(key)
			if st.Accounts[acct] == nil || n <= 0 {
				continue
			}
			u, p := usageOf(st, acct, now)
			u.Cur.Used += n
			if model != "" {
				if u.Cur.ByModel == nil {
					u.Cur.ByModel = map[string]int64{}
				}
				u.Cur.ByModel[model] += n
			}
			q, _ := p.termsFor(model)
			state := ""
			switch {
			case exhaustedFor(u, p, model):
				state = "exhausted"
			case q > 0 && float64(usedFor(u, p, model)) >= warnAt*float64(q):
				state = "warning"
			}
			if state != stateOf(u, p, model) && state != "" {
				setState(u, p, model, state)
				evs = append(evs, ev{key, state, quotaEventFor(state, p, u, model)})
			}
		}
		return true
	})
	for _, e := range evs { // (e.acct: the bill key)
		acct, model := splitKey(e.acct)
		if e.state == "exhausted" {
			s.quota.mu.Lock()
			s.quota.ex[e.acct] = true
			s.quota.mu.Unlock()
			s.relay.slowAccount(e.acct)
			s.logf("quota: account %s used its period's bytes%s: relays slowed, new calls get none", acct, map[bool]string{true: " for " + model, false: ""}[model != ""])
		}
		s.notifyAccount(acct, e.data)
	}
}

func quotaEvent(state string, p PlanRec, u *UsageRec) obj { return quotaEventFor(state, p, u, "") }

func quotaEventFor(state string, p PlanRec, u *UsageRec, model string) obj {
	q, _ := p.termsFor(model)
	o := obj{"state": state, "level": p.Level, "plan": p.Name, "quota": q, "used": usedFor(u, p, model), "period_end": u.Cur.End}
	if model != "" {
		o["model"] = model
	}
	return o
}

// notifyAccount: a quota event to the account's connections here (and its hosts')
func (s *Server) notifyAccount(acct string, data obj) {
	owned := map[uint64]bool{}
	s.store.Do(func(st *State) bool {
		for _, r := range st.Nodes {
			if r.Owner == acct {
				owned[r.Number] = true
			}
		}
		return false
	})
	var cs []*Conn
	s.mu.Lock()
	for _, c := range s.nodes {
		if c.account == acct || owned[c.number] {
			cs = append(cs, c)
		}
	}
	for _, c := range s.clients {
		if c.account == acct {
			cs = append(cs, c)
		}
	}
	s.mu.Unlock()
	for _, c := range cs {
		c.event("quota", data)
	}
}

// planCheck: once a minute: subscriptions that ended go back to the free level (an event, a record); accounts whose
// period rolled over get relays back
func (s *Server) planCheck() {
	now := nowS()
	type ev struct {
		acct string
		data obj
	}
	var evs []ev
	var back []string
	s.store.Do(func(st *State) bool {
		changed := false
		for _, a := range st.Accounts {
			if a.Level > 0 && a.LevelUntil != 0 && a.LevelUntil <= now {
				st.SubLog = appendSub(st.SubLog, SubRec{At: now, Acct: a.ID, Level: 0, Start: now, Source: "expired"})
				a.Level, a.LevelUntil, a.LevelStart = 0, 0, now
				changed = true
				u, p := usageOf(st, a.ID, now)
				evs = append(evs, ev{a.ID, quotaEvent("no_public", p, u)})
			}
		}
		s.quota.mu.Lock()
		for key := range s.quota.ex {
			acct, model := splitKey(key)
			if a := st.Accounts[acct]; a == nil {
				delete(s.quota.ex, key)
			} else if u, p := usageOf(st, acct, now); !exhaustedFor(u, p, model) {
				delete(s.quota.ex, key)
				back = append(back, key)
				setState(u, p, model, "")
				changed = true
				evs = append(evs, ev{acct, quotaEventFor("ok", p, u, model)})
			}
		}
		s.quota.mu.Unlock()
		return changed
	})
	for _, acct := range back {
		s.relay.unslowAccount(acct)
	}
	for _, e := range evs {
		s.notifyAccount(e.acct, e.data)
	}
}

func appendSub(log []SubRec, r SubRec) []SubRec {
	log = append(log, r)
	if len(log) > subLogMax {
		log = log[len(log)-subLogMax:]
	}
	return log
}

// setSubscription: the console's: the account at this level until then (0 for ever; level 0: back to free)
func (s *Server) setSubscription(acct string, level int, until int64, by, note string) error {
	now := nowS()
	var err error
	ok := false
	s.store.Do(func(st *State) bool {
		a := st.Accounts[acct]
		if a == nil {
			err = errNoAccount
			return false
		}
		if level > 0 && st.Plans[strconv.Itoa(level)] == nil {
			err = errNoPlan
			return false
		}
		if a.Level != level {
			a.LevelStart = now // (a new level counts from now)
		}
		a.Level, a.LevelUntil = level, until
		if level == 0 {
			a.LevelUntil = 0
		}
		st.SubLog = appendSub(st.SubLog, SubRec{At: now, Acct: acct, Level: level, Start: now, Until: until, Source: "manual", By: by, Note: clip(note, 200)})
		ok = true
		return true
	})
	if ok {
		s.planCheck() // (a quota that was used up may be back)
		var data obj
		s.store.Do(func(st *State) bool {
			u, p := usageOf(st, acct, now)
			data = quotaEvent("ok", p, u)
			if exhausted(u, p) {
				data["state"] = "exhausted"
			}
			return false
		})
		s.notifyAccount(acct, data)
	}
	return err
}

// ---- what libnpf asks: plan_list, account_get's plan ----

func planObj(p PlanRec) obj {
	prices := []obj{}
	if !p.Off {
		for _, x := range p.Prices {
			prices = append(prices, obj{"months": x.Months, "currency": x.Currency, "amount": x.Amount})
		}
	}
	o := obj{"level": p.Level, "name": p.Name, "monthly_bytes": p.MonthlyBytes, "relay_kbps": p.RelayKbps, "public_max": 0,
		"public_kbps": 0, "choose_port": false, "public_hours": 0, "prices": prices, "max_hosts": p.MaxHosts}
	if p.Off {
		o["off"] = true
	}
	return o
}

func (s *Server) planData(acct string) obj {
	now := nowS()
	var d obj
	s.store.Do(func(st *State) bool {
		a := st.Accounts[acct]
		u, p := usageOf(st, acct, now)
		d = obj{"level": p.Level, "name": p.Name, "quota": p.MonthlyBytes, "used": u.Cur.Used, "period_start": u.Cur.Start,
			"period_end": u.Cur.End, "relay_kbps": p.RelayKbps, "public_max": 0, "public_kbps": 0, "choose_port": false,
			"max_hosts": p.MaxHosts, "expires": int64(0)}
		if a != nil && a.Level > 0 {
			d["expires"] = a.LevelUntil
		}
		return false
	})
	return d
}

func (s *Server) onPlanList(c *Conn, m *Msg) {
	level := 0
	var plans []obj
	sub := obj(nil)
	s.store.Do(func(st *State) bool {
		a := st.Accounts[c.account]
		p, start := planOf(st, a, nowS())
		level = p.Level
		for _, x := range plansFor(st, c.account, level) {
			plans = append(plans, planObj(x.PlanRec))
		}
		if a != nil && a.Level > 0 {
			sub = obj{"level": a.Level, "start": start, "expires": a.LevelUntil}
		}
		return false
	})
	c.reply(m, obj{"plans": plans, "level": level, "sub": sub, "pay": false})
}
