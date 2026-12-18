package server

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Regions (ycode platform.md "运营的第二轮"): a library the console keeps (a code, a name in English and in Chinese, an
// order); a relay node's region is picked from it or typed, and a typed one not there goes into it when the node is
// saved (the code made from the text, the text its name). Case and the spaces around do not make another one. A
// region a node is in cannot be deleted.

const regionsMax = 500 // regions kept; past it a typed new one is refused (err_full)

type RegionRec struct {
	Code    string `json:"code"`
	NameEn  string `json:"name_en,omitempty"`
	NameZh  string `json:"name_zh,omitempty"`
	Sort    int    `json:"sort,omitempty"`
	Created int64  `json:"created"`
}

// regionCode: a region's code from what was typed: trimmed, lower case, spaces and underscores as dashes, only letters
// (any script), digits and dashes, 40 at most
func regionCode(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	dash := false
	for _, r := range s {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			dash = false
		case (r == ' ' || r == '-' || r == '_') && !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.TrimSuffix(b.String(), "-")
	if r := []rune(out); len(r) > 40 {
		out = string(r[:40])
	}
	return out
}

func hasHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// ensureRegion: the code of the region typed ("" none): one in the library by its code or either name (case and
// spaces aside), else a new one made from it (the name in the language it was typed in)
func ensureRegion(st *State, typed string) string {
	typed = strings.TrimSpace(typed)
	code := regionCode(typed)
	if code == "" {
		return ""
	}
	if st.Regions == nil {
		st.Regions = map[string]*RegionRec{}
	}
	if st.Regions[code] != nil {
		return code
	}
	for c, r := range st.Regions {
		if strings.EqualFold(r.NameEn, typed) || r.NameZh == typed {
			return c
		}
	}
	if len(st.Regions) >= regionsMax {
		return ""
	}
	r := &RegionRec{Code: code, Created: nowS(), Sort: len(st.Regions) * 10}
	if hasHan(typed) {
		r.NameZh = clipText(typed, 40)
	} else {
		r.NameEn = clipText(typed, 40)
	}
	st.Regions[code] = r
	return code
}

type regionRow struct {
	RegionRec
	Nodes []string `json:"nodes"` // the names of the relay nodes in it
}

// GET /api/admin/regions: the library, in its order, with the nodes in each (a small list: regionsMax at most)
func (w *web) adminRegions(q *req) {
	var rows []regionRow
	w.s.store.Do(func(st *State) bool {
		in := map[string][]string{}
		for _, n := range st.RelayNodes {
			if n.Region != "" {
				in[n.Region] = append(in[n.Region], n.Name)
			}
		}
		for _, r := range st.Regions {
			x := regionRow{RegionRec: *r, Nodes: in[r.Code]}
			sort.Strings(x.Nodes)
			if x.Nodes == nil {
				x.Nodes = []string{}
			}
			rows = append(rows, x)
		}
		return false
	})
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Sort != rows[j].Sort {
			return rows[i].Sort < rows[j].Sort
		}
		return rows[i].Code < rows[j].Code
	})
	if rows == nil {
		rows = []regionRow{}
	}
	q.ok(obj{"rows": rows})
}

// POST /api/admin/regions {code, name_en, name_zh, sort}: a new region or its names and order changed (the code stays)
func (w *web) adminRegionSave(q *req) {
	var d struct {
		Code   string `json:"code"`
		NameEn string `json:"name_en"`
		NameZh string `json:"name_zh"`
		Sort   int    `json:"sort"`
	}
	if !q.body(&d) {
		return
	}
	code := regionCode(d.Code)
	if code == "" {
		code = regionCode(d.NameEn)
	}
	if code == "" {
		q.fail(http.StatusBadRequest, "err_bad_request")
		return
	}
	full := false
	w.s.store.Do(func(st *State) bool {
		if st.Regions == nil {
			st.Regions = map[string]*RegionRec{}
		}
		r := st.Regions[code]
		if r == nil {
			if len(st.Regions) >= regionsMax {
				full = true
				return false
			}
			r = &RegionRec{Code: code, Created: nowS()}
			st.Regions[code] = r
		}
		r.NameEn, r.NameZh, r.Sort = clipText(strings.TrimSpace(d.NameEn), 40), clipText(strings.TrimSpace(d.NameZh), 40), d.Sort
		return true
	})
	if full {
		q.fail(http.StatusConflict, "err_full")
		return
	}
	w.did(q, "region_save", code)
	q.ok(obj{"ok": true, "code": code})
}

// POST /api/admin/regions/{code}/delete: refused while a node is in it (the nodes named)
func (w *web) adminRegionDelete(q *req) {
	code := q.r.PathValue("code")
	var used []string
	found := false
	w.s.store.Do(func(st *State) bool {
		if st.Regions[code] == nil {
			return false
		}
		found = true
		for _, n := range st.RelayNodes {
			if n.Region == code {
				used = append(used, n.Name)
			}
		}
		if l := st.Settings.LocalRelay; l != nil && l.Region == code { // (this server's own relay, localrelay.go)
			used = append(used, w.s.keys.Name)
		}
		if len(used) > 0 {
			return false
		}
		delete(st.Regions, code)
		return true
	})
	switch {
	case !found:
		q.fail(http.StatusNotFound, "err_not_found")
	case len(used) > 0:
		sort.Strings(used)
		jsonOut(q.w, http.StatusConflict, obj{"error": "err_region_used", "detail": strings.Join(used, ", ")})
	default:
		w.did(q, "region_delete", code)
		q.ok(obj{"ok": true})
	}
}

func (w *web) regionRoutes(h func(string, func(*req))) {
	h("GET /api/admin/regions", w.admin(w.adminRegions))
	h("POST /api/admin/regions", w.admin(w.adminRegionSave))
	h("POST /api/admin/regions/{code}/delete", w.admin(w.adminRegionDelete))
}

// migrateNodes (once, at start; 2026-12-14): tiers become plans: a node's plans are the plans that named its tier (or
// named none: they took every tier), nothing when that is every plan; a node's free-typed region goes into the
// library. The tiers are cleared after.
func migrateNodes(st *State) bool {
	changed := false
	var levels []int
	for k := range st.Plans {
		if l, err := strconv.Atoi(k); err == nil {
			levels = append(levels, l)
		}
	}
	sort.Ints(levels)
	for _, n := range st.RelayNodes {
		if n.Tier != "" {
			tier := n.Tier
			var plans []int
			for _, l := range levels {
				p := st.Plans[strconv.Itoa(l)]
				if len(p.Tiers) == 0 {
					plans = append(plans, l)
					continue
				}
				for _, t := range p.Tiers {
					if t == tier {
						plans = append(plans, l)
						break
					}
				}
			}
			switch {
			case len(plans) == len(levels):
				plans = nil // (every plan)
			case len(plans) == 0:
				plans = []int{-1} // (no plan named its tier: still none may use it, until the console ticks some)
			}
			n.Plans, n.Tier = plans, ""
			changed = true
		}
		if n.Region != "" && (st.Regions == nil || st.Regions[n.Region] == nil) {
			if code := ensureRegion(st, n.Region); code != n.Region {
				n.Region = code
			}
			changed = true
		}
	}
	for _, p := range st.Plans {
		if len(p.Tiers) > 0 {
			p.Tiers, changed = nil, true
		}
	}
	return changed
}
