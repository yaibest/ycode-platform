package server

import (
	"encoding/hex"
	"net/http"
	"sort"
	"strings"

	"ycode-platform/internal/npf"
)

// User groups and custom plans (ycode platform.md "运营的第二轮"): a group is a name, a note and its accounts. A plan's
// scope is public (the pricing page and every user's plan page), custom (only the accounts and groups it names: their
// plan page shows it as offered to them, nowhere else) or internal (the console only). There is no payment: the
// console assigns plans; a custom plan given to an account it is not for asks first (force).

const (
	groupsMax       = 200  // groups kept; a new one past it refused (err_full)
	groupMembersMax = 5000 // accounts a group holds
	planForMax      = 500  // accounts a custom plan names directly (more: a group)

	scopePublic   = "public"
	scopeCustom   = "custom"
	scopeInternal = "internal"
)

type GroupRec struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Note    string   `json:"note,omitempty"`
	Members []string `json:"members,omitempty"` // account ids
	Created int64    `json:"created"`
}

// planScope: the plan's scope ("" from before scopes: by its Public)
func planScope(p *PlanRec) string {
	switch p.Scope {
	case scopePublic, scopeCustom, scopeInternal:
		return p.Scope
	}
	if p.Public {
		return scopePublic
	}
	return scopeInternal
}

// planFor: whether a custom plan names the account, itself or by a group it is in
func planFor(st *State, p *PlanRec, acct string) bool {
	if acct == "" {
		return false
	}
	for _, a := range p.ForAccounts {
		if a == acct {
			return true
		}
	}
	for _, g := range p.ForGroups {
		if x := st.Groups[g]; x != nil {
			for _, m := range x.Members {
				if m == acct {
					return true
				}
			}
		}
	}
	return false
}

// planView: a plan as a user sees it (custom: offered to them)
type planView struct {
	PlanRec
	Custom bool `json:"custom,omitempty"`
}

// plansFor: the plans an account may see: the public ones, the custom ones for it, and its own (even when off or
// internal); "" account (the pricing page): the public ones. The lowest level first.
func plansFor(st *State, acct string, mine int) []planView {
	var out []planView
	seen0 := false
	for _, p := range st.Plans {
		if p.Level == 0 {
			seen0 = true
		}
		sc := planScope(p)
		v := planView{PlanRec: *p, Custom: sc == scopeCustom}
		v.ForAccounts, v.ForGroups = nil, nil // (whom else it is for: not the user's business)
		switch {
		case p.Level == mine:
			out = append(out, v)
		case p.Off:
		case sc == scopePublic, sc == scopeCustom && planFor(st, p, acct):
			out = append(out, v)
		}
	}
	if !seen0 {
		out = append(out, planView{PlanRec: freePlan()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Level < out[j].Level })
	return out
}

// ---- the console ----

type groupRow struct {
	GroupRec
	Count  int      `json:"count"`
	Plans  []string `json:"plans"` // the custom plans naming it
	Logins []string `json:"logins,omitempty"`
}

// GET /api/admin/groups: every group (a small list: groupsMax at most), its member count and the plans naming it;
// ?id= one with its members' logins
func (w *web) adminGroups(q *req) {
	one := q.r.URL.Query().Get("id")
	rows := []groupRow{}
	w.s.store.Do(func(st *State) bool {
		for _, g := range st.Groups {
			if one != "" && g.ID != one {
				continue
			}
			x := groupRow{GroupRec: *g, Count: len(g.Members), Plans: []string{}}
			x.Members = nil
			for _, p := range st.Plans {
				for _, id := range p.ForGroups {
					if id == g.ID {
						x.Plans = append(x.Plans, p.Name)
					}
				}
			}
			sort.Strings(x.Plans)
			if one != "" {
				for _, m := range g.Members {
					if a := st.Accounts[m]; a != nil {
						x.Logins = append(x.Logins, a.Login)
					}
				}
				sort.Strings(x.Logins)
			}
			rows = append(rows, x)
		}
		return false
	})
	sort.Slice(rows, func(i, j int) bool { return strings.ToLower(rows[i].Name) < strings.ToLower(rows[j].Name) })
	q.ok(obj{"rows": rows})
}

// POST /api/admin/groups {id?, name, note, logins?}: a new group or its name and note changed; logins (when given):
// its members, by login or e-mail, one per entry (the ones not found are said back)
func (w *web) adminGroupSave(q *req) {
	var d struct {
		ID     string    `json:"id"`
		Name   string    `json:"name"`
		Note   string    `json:"note"`
		Logins *[]string `json:"logins"`
	}
	if !q.body(&d) {
		return
	}
	d.Name = clipText(strings.TrimSpace(d.Name), 60)
	if d.Name == "" {
		q.fail(http.StatusBadRequest, "err_bad_request")
		return
	}
	var missing []string
	full, gone := false, false
	id := d.ID
	w.s.store.Do(func(st *State) bool {
		if st.Groups == nil {
			st.Groups = map[string]*GroupRec{}
		}
		g := st.Groups[id]
		if id != "" && g == nil {
			gone = true
			return false
		}
		if g == nil {
			if len(st.Groups) >= groupsMax {
				full = true
				return false
			}
			var b [6]byte
			npf.Random(b[:])
			id = "g" + hex.EncodeToString(b[:])
			g = &GroupRec{ID: id, Created: nowS()}
			st.Groups[id] = g
		}
		g.Name, g.Note = d.Name, clipText(strings.TrimSpace(d.Note), 200)
		if d.Logins != nil {
			var ms []string
			seen := map[string]bool{}
			for _, l := range *d.Logins {
				l = strings.TrimSpace(l)
				if l == "" {
					continue
				}
				a := accountByLogin(st, l)
				if a == nil {
					missing = append(missing, l)
					continue
				}
				if !seen[a.ID] && len(ms) < groupMembersMax {
					seen[a.ID] = true
					ms = append(ms, a.ID)
				}
			}
			g.Members = ms
		}
		return true
	})
	switch {
	case gone:
		q.fail(http.StatusNotFound, "err_not_found")
	case full:
		q.fail(http.StatusConflict, "err_full")
	default:
		w.did(q, "group_save", id)
		if missing == nil {
			missing = []string{}
		}
		q.ok(obj{"ok": true, "id": id, "missing": missing})
	}
}

// POST /api/admin/groups/{id}/delete: gone from the plans naming it too (their members keep the plans they have)
func (w *web) adminGroupDelete(q *req) {
	id := q.r.PathValue("id")
	ok := false
	w.s.store.Do(func(st *State) bool {
		if st.Groups[id] == nil {
			return false
		}
		delete(st.Groups, id)
		for _, p := range st.Plans {
			p.ForGroups = without(p.ForGroups, id)
		}
		ok = true
		return true
	})
	if !ok {
		q.fail(http.StatusNotFound, "err_not_found")
		return
	}
	w.did(q, "group_delete", id)
	q.ok(obj{"ok": true})
}

// POST /api/admin/accounts/{id}/groups {groups: [ids]}: the groups the account is in
func (w *web) adminAccountGroups(q *req) {
	var d struct {
		Groups []string `json:"groups"`
	}
	if !q.body(&d) {
		return
	}
	acct := q.r.PathValue("id")
	ok := false
	w.s.store.Do(func(st *State) bool {
		if st.Accounts[acct] == nil {
			return false
		}
		want := map[string]bool{}
		for _, g := range d.Groups {
			want[g] = true
		}
		for gid, g := range st.Groups {
			in := false
			for _, m := range g.Members {
				if m == acct {
					in = true
				}
			}
			switch {
			case want[gid] && !in && len(g.Members) < groupMembersMax:
				g.Members = append(g.Members, acct)
			case !want[gid] && in:
				g.Members = without(g.Members, acct)
			}
		}
		ok = true
		return true
	})
	if !ok {
		q.fail(http.StatusNotFound, "err_not_found")
		return
	}
	w.did(q, "account_groups", acct)
	q.ok(obj{"ok": true})
}

// groupsOf: the ids of the groups the account is in
func groupsOf(st *State, acct string) []string {
	out := []string{}
	for id, g := range st.Groups {
		for _, m := range g.Members {
			if m == acct {
				out = append(out, id)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

// accountByLogin: by login or e-mail, case aside
func accountByLogin(st *State, l string) *AccountRec {
	for _, a := range st.Accounts {
		if strings.EqualFold(a.Login, l) || a.Email != "" && strings.EqualFold(a.Email, l) || a.ID == l {
			return a
		}
	}
	return nil
}

func without(xs []string, x string) []string {
	out := xs[:0]
	for _, y := range xs {
		if y != x {
			out = append(out, y)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// dropAccountEverywhere: an account deleted: out of its groups and of the plans naming it (web_ops.go)
func dropAccountEverywhere(st *State, acct string) {
	for _, g := range st.Groups {
		g.Members = without(g.Members, acct)
	}
	for _, p := range st.Plans {
		p.ForAccounts = without(p.ForAccounts, acct)
	}
}

// planScopeSave: a plan's scope and whom a custom one is for, as saved (logins resolved; the ones not found said back)
func planScopeSave(st *State, p *PlanRec, logins []string) []string {
	p.Scope = planScope(p)
	p.Public = p.Scope == scopePublic
	var missing []string
	if p.Scope != scopeCustom {
		p.ForAccounts, p.ForGroups = nil, nil
		return missing
	}
	var ids []string
	seen := map[string]bool{}
	for _, l := range logins {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		a := accountByLogin(st, l)
		if a == nil {
			missing = append(missing, l)
			continue
		}
		if !seen[a.ID] && len(ids) < planForMax {
			seen[a.ID] = true
			ids = append(ids, a.ID)
		}
	}
	p.ForAccounts = ids
	var gs []string
	for _, g := range p.ForGroups {
		if st.Groups[g] != nil && !seen["g:"+g] {
			seen["g:"+g] = true
			gs = append(gs, g)
		}
	}
	p.ForGroups = gs
	return missing
}

// forLogins: a custom plan's accounts by login (the console's form)
func forLogins(st *State, p *PlanRec) []string {
	var out []string
	for _, id := range p.ForAccounts {
		if a := st.Accounts[id]; a != nil {
			out = append(out, a.Login)
		}
	}
	sort.Strings(out)
	return out
}

func (w *web) groupRoutes(h func(string, func(*req))) {
	h("GET /api/admin/groups", w.admin(w.adminGroups))
	h("POST /api/admin/groups", w.admin(w.adminGroupSave))
	h("POST /api/admin/groups/{id}/delete", w.admin(w.adminGroupDelete))
	h("POST /api/admin/accounts/{id}/groups", w.admin(w.adminAccountGroups))
}
