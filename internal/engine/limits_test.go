package engine

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"vibeq/internal/config"
	"vibeq/internal/store"
)

func TestLiveLimitsFairAcrossRolesAndAdjustable(t *testing.T) {
	p := newPool(nil)
	set := func(n int) { p.update(config.AssistantLimits{"writer": {Parallel: n, Minutes: n + 9}}) }
	started := func(slot *callSlot) bool {
		select {
		case <-slot.ready:
			return true
		default:
			return false
		}
	}
	set(1)
	first := p.request("writer")
	second := p.request("writer")
	third := p.request("writer")
	fourth := p.request("writer")
	other := p.request("designer")
	if !started(first) || !started(other) || started(second) || started(third) || started(fourth) {
		t.Fatal("initial slots")
	}
	set(2)
	if !started(second) || started(third) || first.minutes != 10 || second.minutes != 11 {
		t.Fatal("raising limit changed running calls or skipped waiters")
	}
	p.release("writer", third) // cancelled in line
	set(1)
	p.release("writer", first)
	if started(fourth) {
		t.Fatal("lowered limit ignored")
	}
	p.release("writer", second)
	if !started(fourth) || fourth.minutes != 10 {
		t.Fatal("did not wake after release")
	}
	fifth := p.request("writer")
	if started(fifth) {
		t.Fatal("exceeded one")
	}
	p.update(nil)
	if !started(fifth) || fifth.minutes != config.DefaultCallMinutes {
		t.Fatal("removing a limit did not wake pending calls")
	}
	p.release("writer", fifth)
	p.release("writer", fourth)
	p.release("designer", other)
	if len(p.busy) != 0 || len(p.waiting) != 0 {
		t.Fatal("leaked slots")
	}
}

func TestAssistantLimitsCancellationAndCapacity(t *testing.T) {
	p := newPool(nil)
	p.update(config.AssistantLimits{"codex": {Parallel: 3, Minutes: 5}})
	ctx := context.WithValue(t.Context(), assistantPoolKey{}, p)
	var wg sync.WaitGroup
	var busy atomic.Int32
	for i := range 240 {
		wg.Go(func() {
			caller, cancel := context.WithCancel(ctx)
			defer cancel()
			if i%4 == 0 {
				cancel()
			}
			active, finish, err := beginAssistant(caller, "test", "/tmp/bin/codex", "work")
			if i%4 == 0 {
				if !errors.Is(err, context.Canceled) {
					t.Error(err)
				}
				return
			}
			if err != nil {
				t.Error(err)
				return
			}
			if n := busy.Add(1); n > 3 {
				t.Errorf("busy %d", n)
			}
			if deadline, ok := active.Deadline(); !ok || time.Until(deadline) > 5*time.Minute {
				t.Error("wrong timeout")
			}
			time.Sleep(time.Millisecond)
			busy.Add(-1)
			if err := finish(nil); err != nil || active.Err() != context.Canceled {
				t.Error(err, active.Err())
			}
		})
	}
	wg.Wait()
	if len(p.busy) > 0 || len(p.waiting) > 0 {
		t.Fatal("leaked a slot")
	}
}

func TestLimitNoticeIsActionableAndHidesRawOutput(t *testing.T) {
	err := store.CallTimeout{Name: "writer", Minutes: 5}
	in := store.InputRequest{Phase: "work", Summary: assistantProblem(err, "failed"), Evidence: "private command output"}
	for _, turn := range []store.Turn{{Role: "notice", Message: "could not answer"}, {Role: "assistant", Message: "Retry?"}} {
		in.Discussion = []store.Turn{turn}
		got := in.Question()
		if !strings.Contains(got, "writer · 5 min") || !strings.Contains(got, "/limits") || strings.Contains(got, "private") {
			t.Fatal(got)
		}
	}
	if got := assistantProblem(errors.New("private details"), "failed"); got != "failed" {
		t.Fatal(got)
	}
}
