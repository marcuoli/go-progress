package progress

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/marcuoli/go-progress/internal/fill"
	"io"
	"math"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func TestPresets(t *testing.T) {
	c := settings(nil)
	if c.mode != Detect || c.refresh != 200*time.Millisecond || c.clock != time.Second || c.milestone != 10 || c.barWidth != 48 || !c.elapsed || !c.keep || c.warn != .5 || c.danger != .8 {
		t.Fatalf("%+v", c)
	}
	for _, l := range []Layout{Standard, Hierarchical, Operations, Sequential, Transfer, Workers, Compact} {
		c = settings([]Option{WithETA(false), WithSpeed(false), WithBarWidth(35), WithLayout(l)})
		if c.eta || c.speed || c.barWidth != 35 {
			t.Fatal("override lost", l)
		}
	}
}

func TestPlainLifecycleAndMilestones(t *testing.T) {
	var b bytes.Buffer
	d := New(context.Background(), WithOutput(&b), WithElapsed(false), WithColors(Always))
	bar := d.Bar("\x1b[31mTasks\n\t\x1b[0m", 100)
	for range 100 {
		bar.Increment()
	}
	bar.SetTotal(101)
	bar.Increment()
	bar.Complete("available")
	bar.Fail("late")
	bar.Add(20)
	d.Log("a\r\nb")
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	s := b.String()
	if strings.ContainsAny(s, "\x1b\r\t") || strings.Count(s, "100%") != 1 || strings.Contains(s, "late") || !strings.Contains(s, "Completed  Tasks  available  101/101") || !strings.Contains(s, "Info ab") || strings.Count(s, "Running") != 11 {
		t.Fatal(s)
	}
	if strings.TrimSpace(d.Summary()) != "Completed 1" {
		t.Fatal(d.Summary())
	}
}

func TestUnknownAndEstimatedTotals(t *testing.T) {
	var b bytes.Buffer
	d := New(context.Background(), WithMode(Plain), WithOutput(&b), WithLayout(Transfer))
	a := d.Spinner("Discover")
	a.Add(2)
	a.Estimate(8)
	a.SetTotal(0)
	a.Add(math.MaxInt64)
	a.Warn("partial")
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if s := b.String(); !strings.Contains(s, "2/~8") || strings.Contains(s, "ETA") || !strings.Contains(s, "9223372036854775807") {
		t.Fatal(s)
	}
}

func TestHierarchyCancellationAndIsolation(t *testing.T) {
	var b bytes.Buffer
	d := New(context.Background(), WithOutput(&b), WithKeepCompleted(false), WithLayout(Hierarchical))
	root := d.Bar("A", 2)
	x := root.Child("X", 1)
	y := x.Child("Y", 1)
	other := d.Bar("A", 2)
	x.SetWaiting(true)
	root.Complete()
	other.Complete()
	y.Complete()
	root.Child("invisible", 1).Fail("late")
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if s := b.String(); strings.Count(s, "Cancelled") != 3 || strings.Contains(s, "invisible") || strings.Contains(s, "Completed") || !strings.Contains(s, "A / X / Y") {
		t.Fatal(s)
	}
	if d.counts[completed] != 1 || d.counts[cancelled] != 3 {
		t.Fatal(d.Summary())
	}
}

func TestConcurrentLifecycle(t *testing.T) {
	d := New(context.Background(), WithMode(Silent))
	bar := d.Bar("work", 2000)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			job := d.Task(fmt.Sprint(i))
			for range 100 {
				bar.Increment()
				job.SetDetail("updating")
				_ = d.Summary()
			}
			job.Complete()
		})
	}
	wg.Wait()
	bar.Complete()
	for range 5 {
		wg.Go(func() {
			if err := d.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if bar.current != 2000 || d.counts[completed] != 21 {
		t.Fatal(d.Summary())
	}
}

func TestCancelDuringUpdates(t *testing.T) {
	var b bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	d := New(ctx, WithMode(Interactive), WithOutput(&b), WithRefresh(time.Millisecond))
	a := d.Task("worker")
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 100 {
			a.Increment()
			a.SetDetail("still running")
		}
	})
	cancel()
	a.Complete()
	wg.Wait()
	select {
	case <-d.done:
	case <-time.After(2 * time.Second):
		t.Fatal("deadlock")
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "Cancelled") || strings.Contains(b.String(), "Completed") {
		t.Fatal(b.String())
	}
}

type shortWriter struct{}

func (shortWriter) Write([]byte) (int, error) { return 0, nil }
func TestWriterAndRestoreFailures(t *testing.T) {
	for _, m := range []Mode{Plain, Interactive, Silent} {
		d := New(context.Background(), WithMode(m), WithOutput(shortWriter{}))
		d.Task("write").Complete()
		restores := 0
		d.screen.restore = func() error { restores++; return io.ErrClosedPipe }
		for range 2 {
			err := d.Close()
			if errors.Is(err, io.ErrShortWrite) != (m != Silent) || !errors.Is(err, io.ErrClosedPipe) || restores != 1 {
				t.Fatal(m, err, restores)
			}
		}
	}
}

type finalRead struct{}

func (finalRead) Read(b []byte) (int, error) { return copy(b, "ok"), io.EOF }
func TestTransfer(t *testing.T) {
	var b bytes.Buffer
	d := New(context.Background(), WithOutput(&b), WithLayout(Transfer))
	a := d.Bytes("Test", 4)
	n, err := io.Copy(io.Discard, a.Reader(finalRead{}))
	if n != 2 || err != nil {
		t.Fatal(n, err)
	}
	if s := a.rates(a.start.Add(time.Second)); s != "2 B/s ETA 00:00:01" {
		t.Fatal(s)
	}
	a.Fail("write failed")
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "2 B/4 B") || !strings.Contains(b.String(), "Failed") {
		t.Fatal(b.String())
	}
}

func TestViewport(t *testing.T) {
	requireLive(t)
	for _, layout := range []Layout{Standard, Hierarchical, Operations, Sequential, Transfer, Workers, Compact} {
		d := New(context.Background(), WithOutput(io.Discard), WithMode(Interactive), WithColors(Always), WithLayout(layout))
		root := d.Overall("total", 20)
		a := root.Child("資料/Zürich/👩‍💻/long name with a long suffix", 10)
		a.SetTimeout(time.Second)
		a.Add(5)
		root.Child("more", 10).SetWaiting(true)
		d.mu.Lock()
		for width := 1; width <= 190; width++ {
			for _, h := range []int{0, 1, 2, 10} {
				lines := d.panel(width, h)
				if len(lines) > h {
					t.Errorf("layout %d height %d: %q", layout, h, lines)
				}
				for _, line := range lines {
					if cells(line) > width || !utf8.ValidString(line) {
						t.Errorf("layout %d width %d rendered %d %q", layout, width, cells(line), line)
					}
				}
			}
		}
		d.mu.Unlock()
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestClocksAndWaiting(t *testing.T) {
	requireLive(t)
	d := New(context.Background(), WithOutput(io.Discard), WithMode(Interactive), WithColors(Always))
	a := d.Spinner("Clock")
	a.SetTimeout(10 * time.Second)
	d.mu.Lock()
	for sec, color := range map[int]string{4: "", 5: "33", 8: "31"} {
		got := a.clocks(a.step.Add(time.Duration(sec) * time.Second))
		if color != "" && !strings.Contains(got, "\x1b["+color+"m") || color == "" && strings.Contains(got, "\x1b") {
			t.Error(got)
		}
	}
	d.mu.Unlock()
	a.SetWaiting(true)
	d.mu.Lock()
	got := a.clocks(a.step.Add(time.Minute))
	d.mu.Unlock()
	if strings.Contains(got, "\x1b") {
		t.Error(got)
	}
	_ = d.Close()
}

func TestTranscriptLabels(t *testing.T) {
	var b bytes.Buffer
	d := New(context.Background(), WithOutput(&b), WithLabels(Labels{Failed: "Falhou"}))
	s := strings.Repeat("表", 90)
	d.Task(s).Fail("erro\x1b[2J")
	_ = d.Close()
	if strings.Contains(b.String(), "\x1b") || !strings.Contains(b.String(), "Falhou  "+s+"  erro") {
		t.Fatal(b.String())
	}
}

func TestFrameHistory(t *testing.T) {
	requireLive(t)
	var b bytes.Buffer
	d := New(context.Background(), WithMode(Interactive), WithOutput(&b), WithSize(112, 6), WithUnicode(Never), WithColors(Never))
	a := d.Bar("first", 2)
	a.Increment()
	d.Task("second").Complete("once")
	d.Log("durable")
	a.Complete()
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	s := b.String()
	if !strings.Contains(s, "[=") || !strings.Contains(s, "50%") || strings.Contains(s, "100%") || strings.Count(s, "once") != 1 || strings.Count(s, "durable") != 1 || d.screen.rows != 0 {
		t.Fatal(s)
	}
}

func TestCustomTheme(t *testing.T) {
	requireLive(t)
	var b bytes.Buffer
	theme := Theme{Left: "<", Right: ">", Fill: "#", Empty: ".", Tips: []string{"*"}, Spinner: []string{"+"}}
	d := New(context.Background(), WithMode(Interactive), WithOutput(&b), WithTheme(theme), WithSize(120, 8))
	theme.Spinner[0] = "?"
	a := d.Bar("sample", 2)
	a.Increment()
	d.Log("checkpoint")
	_ = d.Close()
	if !strings.Contains(b.String(), "+ sample") || !strings.Contains(b.String(), "<#") {
		t.Fatal(b.String())
	}
}

func requireLive(t *testing.T) {
	t.Helper()
	if !fill.Supported {
		t.Skip("plain-only platform")
	}
}

func TestBackendChoice(t *testing.T) {
	var b bytes.Buffer
	d := New(context.Background(), WithMode(Interactive), WithOutput(&b))
	d.Task("example").Complete()
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "\x1b") != fill.Supported || !strings.Contains(b.String(), "Completed") {
		t.Fatal(b.String())
	}
}

func TestAnimationAdvancesOncePerFrame(t *testing.T) {
	requireLive(t)
	for _, n := range []int{2, 4} {
		var b bytes.Buffer
		opts := []Option{WithMode(Interactive), WithOutput(&b), WithRefresh(time.Hour), WithClock(time.Hour), WithElapsed(false), WithColors(Never), WithUnicode(Never)}
		if n == 2 {
			opts = append(opts, WithTheme(Theme{Left: "[", Right: "]", Fill: "#", Empty: ".", Tips: []string{"A", "B"}, Spinner: []string{"x", "y"}}))
		}
		d := New(context.Background(), opts...)
		for i := range n {
			d.Task(fmt.Sprint("test", i))
		}
		first := d.screen.previous
		d.tick(false)
		if d.screen.previous != first {
			t.Error("unexpected elapsed frame")
		}
		d.tick(true)
		if d.screen.previous == first {
			t.Error("frozen animation", n, first)
		}
		_ = d.Close()
	}
}

func TestClockDoesNotFlushDirtyCounters(t *testing.T) {
	requireLive(t)
	d := New(context.Background(), WithMode(Interactive), WithOutput(io.Discard), WithRefresh(time.Hour), WithClock(time.Hour))
	a := d.Bar("a", 10)
	before := d.screen.previous
	a.Increment()
	d.tick(false)
	if before != d.screen.previous {
		t.Error("clock bypassed refresh interval")
	}
	d.tick(true)
	if !strings.Contains(d.screen.previous, "1/10") {
		t.Error(d.screen.previous)
	}
	_ = d.Close()
}

func TestAlignedCounters(t *testing.T) {
	requireLive(t)
	d := New(context.Background(), WithLayout(Workers), WithMode(Interactive), WithOutput(io.Discard), WithSize(100, 6), WithSpeed(false), WithRefresh(time.Hour), WithClock(time.Hour), WithUnicode(Never))
	d.Overall("total", 12).Add(6)
	d.Bar("files", 12).Add(6)
	d.Bytes("bytes", 24<<20).Add(12 << 20)
	d.tick(true)
	lines := strings.Split(d.screen.previous, "\n")
	a, b := strings.Index(lines[0], "]"), strings.Index(lines[1], "]")
	if a < 0 || a != b || a != strings.Index(lines[2], "]") {
		t.Error(lines)
	}
	_ = d.Close()
}
