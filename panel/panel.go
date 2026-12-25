//go:build !aix

package panel

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/vbauerster/mpb/v8"
	"github.com/vbauerster/mpb/v8/decor"
)

// Console receives persistent writes through Write, and complete live frames
// through ReadFrom. Flush receives the number of rows to replace next time.
// A custom console may prepend its own live rows and account for them there.
type Console interface {
	io.Writer
	io.ReaderFrom
	IsTerminal() bool
	GetTermSize() (width, height int, err error)
	Flush(lines int) error
}

// A newly attached terminal may temporarily report zero rows without an
// error. mpb discards the footer in that case and can request Flush(-1),
// which would corrupt a caller's cursor accounting.
type sizedConsole struct{ Console }

func (c sizedConsole) GetTermSize() (width, height int, err error) {
	width, height, err = c.Console.GetTermSize()
	if err == nil && (width < 1 || height < 1) {
		err = errors.New("nonpositive terminal dimensions")
	}
	return
}

// Snapshot is a single coherent view of the footer. Text must fit the
// available width after reserving space for the bar and contain no newlines.
type Snapshot struct {
	Current, Total int64
	Text           string
}

// Options configures an event-driven footer. View must return promptly and
// safely during concurrent updates. Neither callback may reenter the panel
// or acquire a lock held by a caller of Write or Close.
type Options struct {
	View            func(available int) Snapshot
	Active          func() bool
	Width, BarWidth int
	ASCII           bool
	Refresh, Idle   time.Duration
}

// Panel multiplexes a single estimated bar with durable lines. It does not
// own the console or cursor. Use Close before releasing the console.
type Panel struct {
	console    Console
	p          *mpb.Progress
	bar        *mpb.Bar
	requests   chan any
	stop, done chan struct{}
	once       sync.Once
	err        error
}

// New starts a panel with immediate coalesced refreshes, 200 ms activity
// ticks and a one-second idle heartbeat. Call Close even on cancellation.
func New(ctx context.Context, console Console, o Options) (*Panel, error) {
	if console == nil || o.View == nil {
		return nil, errors.New("panel requires a console and a view")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if o.Width <= 0 {
		o.Width = 176
	}
	if o.BarWidth <= 0 {
		o.BarWidth = 28
	}
	if o.Refresh <= 0 {
		o.Refresh = Interval
	}
	if o.Idle <= 0 {
		o.Idle = time.Second
	}
	f := &Panel{console: console, requests: make(chan any, 1), stop: make(chan struct{}), done: make(chan struct{})}
	f.p = mpb.NewWithContext(ctx, mpb.WithConsoleWriter(sizedConsole{console}), mpb.WithManualRefresh(f.requests), mpb.WithWidth(o.Width))
	style := mpb.BarStyle().Lbound("|").Filler("█").Tip("▓").Padding("░").Rbound("|").Build()
	if o.ASCII {
		style = mpb.BarStyle().Lbound("[").Filler("=").Tip(">").Padding("-").Rbound("]").Build()
	}

	// mpb measures append decorators before filling this bar on the same
	// goroutine. Capture once so a newly discovered total cannot split a frame.
	var snapshot Snapshot
	label := decor.Any(func(s decor.Statistics) string {
		snapshot = o.View(s.AvailableWidth)
		return snapshot.Text
	})
	filler := mpb.BarFillerFunc(func(w io.Writer, s decor.Statistics) error {
		s.Total = max(1, snapshot.Total)
		s.Current = max(0, min(snapshot.Current, s.Total))
		return style.Fill(w, s)
	})
	bar, err := f.p.Add(0, filler, mpb.BarWidth(o.BarWidth), mpb.BarFillerTrim(), mpb.BarRemoveOnComplete(), mpb.AppendDecorators(label))
	if err != nil {
		f.p.Shutdown()
		return nil, err
	}
	f.bar = bar
	go f.loop(ctx, o)
	f.Refresh()
	return f, nil
}

func (f *Panel) loop(ctx context.Context, o Options) {
	defer close(f.done)
	ticker := time.NewTicker(min(o.Refresh, o.Idle))
	defer ticker.Stop()
	last := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-f.stop:
			return
		case now := <-ticker.C:
			if now.Sub(last) >= o.Idle || (o.Active != nil && o.Active()) {
				f.Refresh()
				last = now
			}
		}
	}
}

// Refresh requests one frame without queuing a backlog behind slow output.
func (f *Panel) Refresh() {
	select {
	case f.requests <- struct{}{}:
	default:
	}
}

// Done closes once the refresh timer exits. Close also waits for rendering.
func (f *Panel) Done() <-chan struct{} { return f.done }

// Write queues durable output above the footer and requests a refresh.
func (f *Panel) Write(data []byte) (int, error) {
	n, err := f.p.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	if err == nil {
		f.Refresh()
	}
	return n, err
}

// Close joins refresh and rendering before flushing remaining console data.
// Repeated calls return the same result.
func (f *Panel) Close() error {
	f.once.Do(func() {
		close(f.stop)
		<-f.done
		f.bar.Abort(true)
		f.p.Wait()
		f.err = f.p.Error
		if f.err == nil {
			f.err = f.console.Flush(0)
		}
	})
	return f.err
}
