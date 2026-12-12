package engine

import (
	"context"
	"errors"
	"log"
	"maps"
	"slices"
	"sync"
	"time"

	"vibeq/internal/config"
	"vibeq/internal/store"
)

// One pool belongs to the project's worker, including the independent
// merge and publication slots. The same program can work, review, plan
// and repair. All of those roles share its limit.
type assistantPoolKey struct{}
type assistantPool struct {
	st      *store.Store
	mu      sync.Mutex
	limits  config.AssistantLimits
	busy    map[string]int
	waiting map[string][]*callSlot
}

type callSlot struct {
	ready   chan struct{}
	minutes int
}

func newPool(st *store.Store) *assistantPool {
	return &assistantPool{st: st, busy: map[string]int{}, waiting: map[string][]*callSlot{}}
}

// Decreasing a limit leaves existing calls alone. Increasing it wakes the
// next callers in arrival order, even if no current job has returned.
func (p *assistantPool) update(limits config.AssistantLimits) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if maps.Equal(limits, p.limits) {
		return
	}
	p.limits = maps.Clone(limits)
	for key := range p.waiting {
		p.grant(key)
	}
}

// Caller holds p.mu. Closing ready transfers a reserved slot to its owner.
func (p *assistantPool) grant(key string) {
	limits := p.limits[key]
	for len(p.waiting[key]) > 0 && (limits.Parallel == 0 || p.busy[key] < limits.Parallel) {
		next := p.waiting[key][0]
		p.waiting[key] = p.waiting[key][1:]
		if len(p.waiting[key]) == 0 {
			delete(p.waiting, key)
		}
		p.busy[key]++
		next.minutes = limits.TimeoutMinutes()
		close(next.ready)
	}
}

func (p *assistantPool) request(key string) *callSlot {
	slot := &callSlot{ready: make(chan struct{})}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.waiting[key] = append(p.waiting[key], slot)
	p.grant(key)
	return slot
}

// A cancellation may arrive just as another call releases its slot.
// Check under the same mutex whether this waiter was already admitted.
func (p *assistantPool) release(key string, slot *callSlot) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if i := slices.Index(p.waiting[key], slot); i >= 0 {
		p.waiting[key] = slices.Delete(p.waiting[key], i, i+1)
		if len(p.waiting[key]) == 0 {
			delete(p.waiting, key)
		}
	} else {
		p.busy[key]--
		if p.busy[key] == 0 {
			delete(p.busy, key)
		}
	}
	p.grant(key)
}

func (p *assistantPool) record(call store.AssistantCall) {
	if p.st != nil {
		if err := p.st.RecordCall(call); err != nil {
			log.Printf("record assistant activity for %s: %v", call.Task, err)
		}
	}
}

func (p *assistantPool) acquire(ctx context.Context, call store.AssistantCall) (int, func(), error) {
	slot := p.request(call.Name)
	release := func() {
		if p.st != nil {
			if err := p.st.EndCall(call.Task); err != nil {
				log.Printf("clear assistant activity for %s: %v", call.Task, err)
			}
		}
		p.release(call.Name, slot)
	}
	select {
	case <-slot.ready:
	default:
		p.record(call)
		select {
		case <-slot.ready:
		case <-ctx.Done():
			release()
			return 0, nil, ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		release()
		return 0, nil, err
	}
	call.StartedAt, call.Minutes = store.Now(), slot.minutes
	p.record(call)
	return slot.minutes, release, nil
}

// Start the deadline only after a slot is granted. Waiting for capacity
// cannot consume any of the assistant's time to answer.
func beginAssistant(ctx context.Context, task, program, step string) (context.Context, func(error) error, error) {
	key := config.AssistantKey(program)
	minutes := config.DefaultCallMinutes
	release := func() {}
	if pool, _ := ctx.Value(assistantPoolKey{}).(*assistantPool); pool != nil && key != "" {
		var err error
		minutes, release, err = pool.acquire(ctx, store.AssistantCall{Task: task, Name: key, Step: step, QueuedAt: store.Now()})
		if err != nil {
			return nil, nil, err
		}
	}
	call, cancel := context.WithTimeout(ctx, time.Duration(minutes)*time.Minute)
	return call, func(err error) error {
		timedOut := call.Err() == context.DeadlineExceeded && ctx.Err() == nil
		cancel()
		release()
		if timedOut {
			return store.CallTimeout{Name: key, Minutes: minutes}
		}
		return err
	}, nil
}

func assistantProblem(err error, fallback string) string {
	var timeout store.CallTimeout
	if errors.As(err, &timeout) {
		return timeout.Error()
	}
	return fallback
}
