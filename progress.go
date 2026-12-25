package progress

import (
	"context"
	"errors"
	"io"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/acarl005/stripansi"
	"github.com/marcuoli/go-textoutput/display"
)

type state uint8

const (
	running state = iota
	completed
	warning
	failed
	skipped
	waiting
	cancelled
	info
)

// Display serializes rendering and state changes. Its methods are safe for
// concurrent callers. Do not write back into a Display from its output writer.
type Display struct {
	mu         sync.Mutex
	ctx        context.Context
	cfg        config
	screen     screen
	overall    *Task
	active     []*Task
	start      time.Time
	counts     [8]int
	closed     bool
	err        error
	stop, done chan struct{}
	dirty      bool
}

// Task is a stable operation handle. Display labels are never used as keys.
type Task struct {
	d                *Display
	parent           *Task
	name, detail     string
	start, step      time.Time
	timeout          time.Duration
	total, current   int64
	bytes, estimated bool
	state            state
	milestone        int
}

// New starts a display. Cancellation settles outstanding tasks as cancelled.
// Always call Close to join the renderer and check output errors.
func New(ctx context.Context, opts ...Option) *Display {
	if ctx == nil {
		ctx = context.Background()
	}
	d := &Display{ctx: ctx, cfg: settings(opts), start: time.Now(), stop: make(chan struct{}), done: make(chan struct{})}
	d.screen = setup(&d.cfg)
	go d.loop()
	return d
}

func (d *Display) loop() {
	defer close(d.done)
	var frames, clocks <-chan time.Time
	if d.cfg.mode == Interactive {
		ticker := time.NewTicker(d.cfg.refresh)
		defer ticker.Stop()
		frames = ticker.C
		if d.cfg.elapsed {
			clock := time.NewTicker(d.cfg.clock)
			defer clock.Stop()
			clocks = clock.C
		}
	}
	for {
		select {
		case <-d.stop:
			return
		case <-d.ctx.Done():
			d.mu.Lock()
			d.shutdown()
			d.mu.Unlock()
			return
		case <-frames:
			d.tick(true)
		case <-clocks:
			d.tick(false)
		}
	}
}

// An elapsed-only wakeup never advances a spinner or flushes queued counters.
// This keeps a short clock interval from overriding a slower frame cadence.
func (d *Display) tick(animation bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || len(d.active) == 0 {
		return
	}
	if animation {
		if !d.hasAnimation() && !d.dirty {
			return
		}
		d.screen.bars.Advance()
	} else if !d.cfg.elapsed || d.dirty {
		return
	}
	d.paint("")
}

func (d *Display) hasAnimation() bool {
	for _, t := range d.active {
		if t.state == running {
			return true
		}
	}
	return false
}

// Close is idempotent. It flushes final outcomes, restores the console and
// returns writer or restoration errors. Context errors remain on the context.
func (d *Display) Close() error {
	d.mu.Lock()
	d.shutdown()
	err := d.err
	d.mu.Unlock()
	<-d.done
	return err
}

func (d *Display) shutdown() {
	if d.closed {
		return
	}
	d.closed = true
	close(d.stop)
	for len(d.active) > 0 {
		d.active[len(d.active)-1].finish(cancelled, "")
	}
	if d.screen.restore != nil {
		d.err = errors.Join(d.err, d.screen.restore())
	}
}

// Bar creates a count-based task. Nonpositive totals are unknown.
func (d *Display) Bar(name string, total int64) *Task { return d.add(nil, name, total, false) }

// Overall creates an explicit counter below the active rows. Only one such
// counter is pinned. Earlier counters remain visible as ordinary tasks.
func (d *Display) Overall(name string, total int64) *Task {
	t := d.Bar(name, total)
	d.mu.Lock()
	defer d.mu.Unlock()
	if !t.ended() {
		d.overall = t
		d.dirty = true
	}
	return t
}

// Task creates an activity with no known total.
func (d *Display) Task(name string) *Task { return d.Bar(name, 0) }

// Spinner creates an activity without a percentage.
func (d *Display) Spinner(name string) *Task { return d.Task(name) }

// Bytes tracks a transfer using binary units.
func (d *Display) Bytes(name string, total int64) *Task { return d.add(nil, name, total, true) }

// Child adds a nested task. The caller controls parent counters explicitly.
func (t *Task) Child(name string, total int64) *Task { return t.d.add(t, name, total, false) }

func (d *Display) add(parent *Task, name string, total int64, bytes bool) *Task {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	t := &Task{d: d, parent: parent, name: labelText(name), total: max(0, total), bytes: bytes, start: now, step: now}
	if d.closed || d.ctx.Err() != nil || (parent != nil && parent.ended()) {
		t.state = cancelled
		return t
	}
	d.active = append(d.active, t)
	d.event(t)
	return t
}

func (t *Task) ended() bool { return t.state != running && t.state != waiting }
func (t *Task) update(fn func()) {
	d := t.d
	d.mu.Lock()
	defer d.mu.Unlock()
	if t.ended() || d.closed || d.ctx.Err() != nil {
		return
	}
	fn()
	d.dirty = true
	if d.cfg.mode == Plain && d.cfg.milestone > 0 && t.total > 0 && t.state == running {
		milestone := t.percent() / d.cfg.milestone
		if milestone > t.milestone {
			t.milestone = milestone
			d.event(t)
		}
	}
}

// Increment records one unit.
func (t *Task) Increment() { t.Add(1) }

// Add records positive increments. Reaching the total never ends the task.
func (t *Task) Add(n int64) {
	if n > 0 {
		t.update(func() { t.current += min(n, math.MaxInt64-t.current) })
	}
}

// SetTotal replaces the denominator when additional work is discovered.
func (t *Task) SetTotal(n int64) { t.setTotal(n, false) }

// Estimate marks a provisional total. Approximate counts never display a precise ETA.
func (t *Task) Estimate(n int64) { t.setTotal(n, true) }
func (t *Task) setTotal(n int64, estimated bool) {
	t.update(func() { t.total = max(0, n); t.estimated = estimated; t.milestone = 0 })
}

// SetDetail starts the current-step clock when the activity changes.
func (t *Task) SetDetail(s string) {
	t.update(func() {
		s = clean(s)
		if t.detail != s {
			t.detail = s
			t.step = time.Now()
		}
	})
}

// SetTimeout provides a visual threshold only. It does not cancel work.
func (t *Task) SetTimeout(timeout time.Duration) { t.update(func() { t.timeout = timeout }) }

// SetWaiting switches the current step between active and waiting intervals.
func (t *Task) SetWaiting(v bool) {
	t.update(func() {
		if v != (t.state == waiting) {
			t.step = time.Now()
			t.state = running
			if v {
				t.state = waiting
			}
			t.d.event(t)
		}
	})
}

// Reader counts bytes returned from r, including a final read with io.EOF.
// The caller retains ownership of the underlying reader and reports the outcome.
func (t *Task) Reader(r io.Reader) io.Reader { return countingReader{r, t} }

type countingReader struct {
	r io.Reader
	t *Task
}

func (r countingReader) Read(b []byte) (int, error) {
	n, err := r.r.Read(b)
	r.t.Add(int64(n))
	return n, err
}

// Complete records an explicit success with an optional detail.
func (t *Task) Complete(detail ...string) {
	s := ""
	if len(detail) > 0 {
		s = detail[0]
	}
	t.end(completed, s)
}

// Warn ends the task with a warning.
func (t *Task) Warn(reason string) { t.end(warning, reason) }

// Fail records a failure without changing the application's control flow.
func (t *Task) Fail(reason string) { t.end(failed, reason) }

// Skip records that no execution was required.
func (t *Task) Skip(reason string) { t.end(skipped, reason) }

// Cancel ends the task and any unfinished descendants.
func (t *Task) Cancel() { t.end(cancelled, "") }

func (t *Task) end(outcome state, reason string) {
	d := t.d
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || t.ended() {
		return
	}
	if d.ctx.Err() != nil {
		outcome, reason = cancelled, ""
	}
	// Descendants cannot outlive a parent. A nominal success with outstanding
	// work is reported as incomplete rather than silently completing children.
	for i := len(d.active) - 1; i >= 0; i-- {
		child := d.active[i]
		for a := child.parent; a != nil; a = a.parent {
			if a == t {
				if outcome == completed {
					outcome = cancelled
				}
				child.finish(cancelled, "")
				break
			}
		}
	}
	t.finish(outcome, reason)
}

func (t *Task) finish(outcome state, reason string) {
	d := t.d
	t.state = outcome
	if reason != "" {
		t.detail = clean(reason)
	}
	for i := len(d.active) - 1; i >= 0; i-- {
		if d.active[i] == t {
			d.active = slices.Delete(d.active, i, i+1)
			break
		}
	}
	d.counts[outcome]++
	d.event(t)
}

// Log prints a permanent line without disturbing the live panel.
func (d *Display) Log(message string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.closed {
		d.paint(d.label(info) + " " + clean(message))
	}
}
func clean(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, stripansi.Strip(s)))
}
func labelText(name string) string {
	// go-textoutput normalizes short display labels. Preserve longer identifiers
	// in the transcript and shorten them only for the live viewport.
	if len([]rune(name)) <= 80 {
		return display.TargetLabel(name)
	}
	if s := clean(name); s != "" {
		return s
	}
	return display.TargetLabel("")
}
