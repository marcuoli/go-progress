// Package panel supports applications that own their localized rows and
// console adapters. Use the root package for the standard display presets.
// The interactive footer requires an mpb-supported platform (not AIX).
package panel

import (
	"errors"
	"sync"
	"time"
)

// Interval is the default animation cadence.
const Interval = 200 * time.Millisecond

// Spinner returns the mark for a zero-based frame, wrapping every ten frames.
func Spinner(frame int) string {
	const dots = "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏"
	return string([]rune(dots)[max(0, frame)%10])
}

// Start draws immediately, then at each interval until the first error or
// stop. Stop joins the drawing goroutine and returns its error. Call it before
// printing a final line or releasing the writer. It is safe to call repeatedly.
// A zero interval disables both the initial draw and periodic updates.
func Start(interval time.Duration, draw func() error) (stop func() error, err error) {
	if interval < 0 || draw == nil {
		return nil, errors.New("invalid progress interval or draw callback")
	}
	if interval == 0 {
		return func() error { return nil }, nil
	}
	if err := draw(); err != nil {
		return nil, err
	}
	quit, done := make(chan struct{}), make(chan struct{})
	var drawErr error
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-quit:
				return
			case <-ticker.C:
				if drawErr = draw(); drawErr != nil {
					return
				}
			}
		}
	}()
	return sync.OnceValue(func() error { close(quit); <-done; return drawErr }), nil
}
