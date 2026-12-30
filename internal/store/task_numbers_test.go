package store

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDailyNumberRolloverAndRollback(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	day := time.Date(2026, 12, 24, 23, 59, 59, 0, time.Local)
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i := 1; i <= 1001; i++ {
		n, err := nextTaskNumber(ctx, tx, "M", day.UnixMilli())
		if err != nil || n != fmt.Sprintf("M1224%03d-2026", i) {
			t.Fatal(n, err)
		}
	}
	for _, category := range []string{"F", "U", "I"} {
		n, err := nextTaskNumber(ctx, tx, category, day.UnixMilli())
		if err != nil || n != category+"1224001-2026" {
			t.Fatal(n, err)
		}
	}
	if n, err := nextTaskNumber(ctx, tx, "M", day.Add(time.Second).UnixMilli()); err != nil || n != "M1225001-2026" {
		t.Fatal(n, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if n, err := db.NewScanNumber(ctx, day.UnixMilli()); err != nil || n != "I1224001-2026" {
		t.Fatal(n, err)
	}
}

func TestNumberAtomicReplayAndRestart(t *testing.T) {
	d := t.TempDir()
	db, err := Open(d)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	submit := func(k string) Job {
		j, _, e := db.Submit(ctx, Job{Owner: "one", Kind: "copy", Request: []byte("{}")}, k, k, 100)
		if e != nil || !strings.HasPrefix(j.TaskNumber, "F") {
			t.Errorf("submit %s: %s %v", k, j.TaskNumber, e)
		}
		return j
	}
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Go(func() { submit(fmt.Sprint(i % 16)) })
	}
	wg.Wait()
	jobs, err := db.ListJobs(ctx, "one")
	if err != nil || len(jobs) != 16 {
		t.Fatal(err, len(jobs))
	}
	all := map[string]bool{}
	for _, j := range jobs {
		if all[j.TaskNumber] {
			t.Fatal(j.TaskNumber)
		}
		all[j.TaskNumber] = true
	}
	first := submit("0")
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(d)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if submit("0").TaskNumber != first.TaskNumber {
		t.Fatal("replay got new number")
	}
	if _, err = db.db.Exec("DELETE FROM jobs"); err != nil {
		t.Fatal(err)
	}
	if all[submit("new").TaskNumber] {
		t.Fatal("reused number after pruning")
	}
}

func TestPlacementRetryReusesLogicalNumber(t *testing.T) {
	d, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := t.Context()
	request := Job{Owner: "reader", RootRevision: "rev", Request: []byte(`{"root_id":"library","media_id":"video","source_version":"src","media_version":"result"}`)}
	submit := func(retry string) (Job, bool) {
		job, fresh, err := d.SubmitMediaPlacement(ctx, request, "library", "video", retry, "fingerprint", 30)
		if err != nil {
			t.Fatal(err)
		}
		return job, fresh
	}
	initial, created := submit("")
	if !created || !strings.HasPrefix(initial.TaskNumber, "M") {
		t.Fatal(initial)
	}
	if _, err := d.db.Exec("UPDATE jobs SET state='failed' WHERE id=?", initial.ID); err != nil {
		t.Fatal(err)
	}
	next, created := submit(initial.ID)
	if !created || next.ID == initial.ID || next.TaskNumber != initial.TaskNumber {
		t.Fatal(next)
	}
	repeat, created := submit(initial.ID)
	if created || repeat.ID != next.ID || repeat.TaskNumber != initial.TaskNumber {
		t.Fatal(repeat)
	}
	var count int
	if err := d.db.QueryRow("SELECT sum(last) FROM daily_task_counters WHERE category='M'").Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
}
