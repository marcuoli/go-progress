package panel

import (
	"errors"
	"io"
	"testing"
	"time"
)

func TestPulse(t *testing.T) {
	if Spinner(0) != "⠋" || Spinner(9) != "⠏" || Spinner(10) != Spinner(0) {
		t.Fatal("spinner cycle changed")
	}
	stop, err := Start(0, func() error { t.Fatal("unexpected heartbeat"); return nil })
	if err != nil || stop() != nil {
		t.Fatal(err)
	}
	if _, err = Start(time.Hour, func() error { return io.ErrShortWrite }); !errors.Is(err, io.ErrShortWrite) {
		t.Fatal(err)
	}
	failed := make(chan struct{})
	n := 0
	stop, err = Start(time.Millisecond, func() error {
		n++
		if n == 2 {
			close(failed)
			return io.ErrClosedPipe
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-failed:
	case <-time.After(2 * time.Second):
		t.Fatal("no heartbeat")
	}
	if !errors.Is(stop(), io.ErrClosedPipe) || !errors.Is(stop(), io.ErrClosedPipe) || n != 2 {
		t.Fatal("lost write failure")
	}
}
