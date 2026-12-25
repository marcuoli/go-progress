//go:build !aix

package panel

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type capture struct {
	buf    bytes.Buffer
	frames chan string
	fail   error
}

func (c *capture) Write(p []byte) (int, error)         { return c.buf.Write(p) }
func (c *capture) ReadFrom(r io.Reader) (int64, error) { return c.buf.ReadFrom(r) }
func (*capture) IsTerminal() bool                      { return false }
func (*capture) GetTermSize() (int, int, error)        { return 0, 0, errors.New("unexpected size request") }
func (c *capture) Flush(_ int) error {
	select {
	case c.frames <- c.buf.String():
	default:
	}
	c.buf.Reset()
	return c.fail
}

func await(t *testing.T, c *capture, part string) string {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case frame := <-c.frames:
			if strings.Contains(frame, part) {
				return frame
			}
		case <-timer.C:
			t.Fatalf("missing frame with %q", part)
		}
	}
}

func TestFooter(t *testing.T) {
	for _, ascii := range []bool{false, true} {
		c := &capture{frames: make(chan string, 100)}
		var remaining atomic.Int64
		remaining.Store(4)
		p, err := New(t.Context(), c, Options{ASCII: ascii, View: func(w int) Snapshot {
			if w != 176 {
				t.Errorf("width %d", w)
			}
			return Snapshot{Current: 2, Total: remaining.Load(), Text: "  Loading"}
		}})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		frame := await(t, c, "Loading")
		want := "|" + strings.Repeat("█", 12) + "▓" + strings.Repeat("░", 13) + "|  Loading"
		if ascii {
			want = "[============>-------------]  Loading"
		}
		if !strings.Contains(frame, want) {
			t.Fatalf("unexpected footer %q want %q", frame, want)
		}
		remaining.Store(8)
		if _, err = io.WriteString(p, "Finished item\n"); err != nil {
			t.Fatal(err)
		}
		frame = await(t, c, "Finished item")
		if !strings.HasPrefix(frame, "Finished item\n") || !strings.Contains(frame, "Loading") || strings.Contains(frame, want) {
			t.Fatal(frame)
		}
		if err = p.Close(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-p.Done():
		default:
			t.Fatal("timer still running")
		}
		if _, err = p.Write([]byte("late")); err == nil {
			t.Fatal("accepted late write")
		}
	}
}

func TestCancellationAndClose(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	c := &capture{frames: make(chan string, 100)}
	p, err := New(ctx, c, Options{Refresh: time.Millisecond * 10, Active: func() bool { return true }, View: func(int) Snapshot { return Snapshot{Text: "event"} }})
	if err != nil {
		t.Fatal(err)
	}
	await(t, c, "event")
	await(t, c, "event")
	cancel()
	select {
	case <-p.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("timer survived cancellation")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			p.Refresh()
			if err := p.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if _, err = New(ctx, c, Options{View: func(int) Snapshot { return Snapshot{} }}); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}
func TestConsoleFailure(t *testing.T) {
	c := &capture{frames: make(chan string, 20), fail: io.ErrClosedPipe}
	p, err := New(t.Context(), c, Options{View: func(int) Snapshot { return Snapshot{Text: "event"} }})
	if err != nil {
		t.Fatal(err)
	}
	await(t, c, "event")
	if err = p.Close(); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
}
func TestBoundedRefresh(t *testing.T) {
	p := &Panel{requests: make(chan any, 1)}
	for range 100 {
		p.Refresh()
	}
	if len(p.requests) != 1 {
		t.Fatal("refresh queue not coalesced")
	}
}

type zeroSize struct {
	capture
	width, height int
	measured      chan struct{}
	negative      atomic.Bool
}

func (*zeroSize) IsTerminal() bool { return true }
func (c *zeroSize) GetTermSize() (int, int, error) {
	select {
	case c.measured <- struct{}{}:
	default:
	}
	return c.width, c.height, nil
}
func (c *zeroSize) Flush(n int) error {
	if n < 0 {
		c.negative.Store(true)
	}
	return nil
}

func TestInvalidTerminalSize(t *testing.T) {
	for _, dims := range [][2]int{{0, 0}, {80, 0}, {0, 24}, {-1, 24}} {
		c := &zeroSize{width: dims[0], height: dims[1], measured: make(chan struct{}, 1)}
		p, err := New(t.Context(), c, Options{View: func(int) Snapshot { return Snapshot{Text: "item"} }})
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-c.measured:
		case <-time.After(2 * time.Second):
			_ = p.Close()
			t.Fatal("no size request")
		}
		if err := p.Close(); err == nil || !strings.Contains(err.Error(), "terminal dimensions") || c.negative.Load() {
			t.Fatalf("size %v got %v, negative flush %v", dims, err, c.negative.Load())
		}
	}
}
