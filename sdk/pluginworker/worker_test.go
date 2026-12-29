package pluginworker

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/solosw/AplaResearch/sdk/workerlock"
)

func TestAtomicHandoff(t *testing.T) {
	w := &Worker{ctx: t.Context(), owner: "initial", retired: map[string]bool{}}
	if !w.Accept("next", false) || w.Accept("initial", false) || w.Accept("initial", true) {
		t.Fatal("retired connection reclaimed session")
	}
	if _, stopped := w.status(command{Owner: "initial", Stop: true}, Info{}); stopped {
		t.Fatal("stale stop accepted")
	}
	if !w.Accept("final", true) || w.Accept("late", false) {
		t.Fatal("cleanup did not reserve shutdown")
	}
	info, _ := w.status(command{}, Info{})
	if info.State != "stopping" || info.Owner != "final" {
		t.Fatal(info)
	}
}

func TestLease(t *testing.T) {
	busy := true
	lease := Lease{Idle: 15 * time.Minute, MaxBusy: 8 * time.Hour, Busy: func() bool { return busy }}
	if lease.next(14*time.Minute) != time.Minute || lease.next(3*time.Hour) != lease.Idle || lease.next(8*time.Hour-time.Second) != time.Second || lease.next(8*time.Hour) != 0 {
		t.Fatal("incorrect busy grace period")
	}
	busy = false
	if lease.next(lease.Idle) != 0 {
		t.Fatal("idle worker survived expiry")
	}
}

// Child mode runs as a separate process, just like a detached plugin. Never
// use an arbitrary PID to terminate it, even to test the crash path.
func TestWorkerProcess(t *testing.T) {
	kind := os.Getenv("APLA_TEST_KIND")
	if kind == "" {
		return
	}
	idle := 5 * time.Second
	if kind == "expire" {
		idle = 200 * time.Millisecond
	}
	err := Run("acp", kind, Lease{Idle: idle, Busy: func() bool { return true }}, func(w *Worker) error {
		w.SetChild(42)
		if err := Ready(os.Getenv("APLA_WORKER_ID")); err != nil {
			return err
		}
		if kind == "crash" {
			os.Exit(23)
		}
		<-w.Context().Done()
		if kind == "failed" {
			return errors.New("worker failure")
		}
		return nil
	})
	if err != nil {
		os.Exit(1)
	}
}

func launchTest(t *testing.T, kind, owner string) string {
	t.Helper()
	t.Setenv("APLA_OWNER", owner)
	var id string
	if err := Start([]string{"APLA_TEST_KIND=" + kind}, nil, &id, "-test.run=^TestWorkerProcess$"); err != nil {
		t.Fatal(err)
	}
	if !validID.MatchString(id) {
		t.Fatal(id)
	}
	return id
}

func TestStopOwnerAndLock(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Data", "acp")
	for _, path := range []string{dir, filepath.Join(root, "Config")} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	guard, err := os.OpenFile(filepath.Join(root, "Config", ".run-acp"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer guard.Close()
	t.Chdir(dir)
	t.Setenv("APLA_WORKSPACE", root)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	defer StopAll(ctx, dir)
	first := launchTest(t, "window", "A")
	second := launchTest(t, "window", "B")
	chat := launchTest(t, "acp", "A")
	if err = workerlock.LockFile(guard, true, true); err == nil {
		t.Fatal("detached worker lost installed version lock")
	}
	before, err := read(dir, first)
	if err != nil {
		t.Fatal(err)
	}
	// A wrong control secret cannot stop the worker or extend its lease.
	conn, err := net.Dial("tcp4", "127.0.0.1:"+strconv.Itoa(before.Port))
	if err != nil {
		t.Fatal(err)
	}
	conn.SetDeadline(time.Now().Add(time.Second))
	json.NewEncoder(conn).Encode(command{ID: first, Secret: rand.Text(), Stop: true})
	if json.NewDecoder(conn).Decode(new(Info)) == nil {
		t.Fatal("wrong control credential accepted")
	}
	conn.Close()
	if err := StopOwner(ctx, dir, "A"); err != nil {
		t.Fatal(err)
	}
	items, err := List(dir)
	if err != nil || len(items) != 3 {
		t.Fatal(items, err)
	}
	for _, i := range items {
		if i.ID == first {
			if i.State != "exited" || i.ExitedAt.IsZero() || !i.LastActive.Equal(before.LastActive) {
				t.Fatal(i)
			}
		} else if i.ID != second && i.ID != chat || i.State != "busy" || i.Workspace != root || i.ChildPID != 42 || i.RSSBytes == 0 {
			t.Fatal(i)
		}
	}
	if err := Stop(ctx, dir, "../bad"); err == nil {
		t.Fatal("accepted invalid id")
	}
	if err := StopAll(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if err := StopAll(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if err = workerlock.LockFile(guard, true, true); err != nil {
		t.Fatal("worker lock not released", err)
	}
	for _, id := range []string{first, second, chat} {
		r, err := read(dir, id)
		if err != nil || r.Secret != "" || r.Port != 0 || r.State != "exited" {
			t.Fatal(r, err)
		}
	}
}

func TestExpireAndCrash(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	defer StopAll(ctx, dir)
	idle := launchTest(t, "expire", "A")
	crash := launchTest(t, "crash", "A")
	failed := launchTest(t, "failed", "B")
	if err := Stop(ctx, dir, failed); err != nil {
		t.Fatal(err)
	}
	for {
		items, err := List(dir)
		if err != nil || len(items) != 3 {
			t.Fatal(items, err)
		}
		done := 0
		for _, item := range items {
			if item.ExitedAt.IsZero() {
				continue
			}
			done++
			switch item.ID {
			case idle:
				if item.State != "exited" {
					t.Fatal(item)
				}
			case crash, failed:
				if item.State != "failed" || item.ExitError == "" {
					t.Fatal(item)
				}
			default:
				t.Fatal(item)
			}
		}
		if done == 3 {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("status probes extended idle timeout", items)
		case <-time.After(25 * time.Millisecond):
		}
	}
}
