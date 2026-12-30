package store

import (
	"fmt"
	"testing"
)

func TestOAChangeScopeAndLogin(t *testing.T) {
	s, e := Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	c := t.Context()
	for i := range 105 {
		r := OAChange{Request: fmt.Sprint(i), Actor: "employee", Ticket: "A", Target: "a", Operation: "membership", Summary: "add team"}
		owner := "oa"
		if i == 104 {
			owner = "another"
		}
		if e = s.BeginOAChange(c, owner, r); e != nil {
			t.Fatal(e)
		}
		if i == 102 {
			r.Outcome = "partial"
			if e = s.EndOAChange(c, r); e != nil {
				t.Fatal(e)
			}
		}
	}
	q := OAHistoryFilter{Actor: "employee", Ticket: "A", Target: "a"}
	page, e := s.OAHistory(c, "oa", q)
	if e != nil || len(page) != 101 || page[0].Outcome != "uncertain" || page[1].Outcome != "partial" || page[0].Request != "103" {
		t.Fatal(e, len(page))
	}
	q.Before = page[99].Seq
	if p, e := s.OAHistory(c, "oa", q); e != nil || len(p) != 4 {
		t.Fatal(p, e)
	}
	q.Ticket = "other"
	if p, e := s.OAHistory(c, "oa", q); e != nil || len(p) != 0 {
		t.Fatal(p, e)
	}
	for _, ms := range []int64{500, 400} {
		if e = s.RememberLogin(c, "a", "nfm", ms); e != nil {
			t.Fatal(e)
		}
	}
	if ms, _, err := s.LastLogin(c, "a"); err != nil || ms != 500 {
		t.Fatal(ms, err)
	}
	if ms, _, err := s.LastLogin(c, "b"); err != nil || ms != 0 {
		t.Fatal(ms, err)
	}
}
