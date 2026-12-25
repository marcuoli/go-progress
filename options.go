// Package progress renders concurrent activity on a single output stream.
// Use one Display per terminal and close it before printing other results.
package progress

import (
	"io"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/marcuoli/go-progress/internal/fill"
	"github.com/mattn/go-runewidth"
)

// Layout selects a presentation preset. Explicit overrides always take precedence.
type Layout uint8

const (
	Standard     Layout = iota // Active operations over an aggregate footer.
	Hierarchical               // Parent rows followed by discovered children.
	Operations                 // Include timestamps on completion.
	Sequential                 // One current operation at a time.
	Transfer                   // Byte throughput and ETA.
	Workers                    // Worker activity above independent counter bars.
	Compact                    // Short rows for constrained screens.
)

// Mode controls whether frames or durable records are written.
type Mode uint8

const (
	Detect      Mode = iota // Interactive on a capable terminal, plain otherwise.
	Interactive             // Force terminal controls, including for recording.
	Plain                   // Line-oriented output without control sequences.
	Silent                  // Suppress all progress output, including diagnostics.
)

// Switch independently controls color and Unicode.
type Switch uint8

const (
	Auto Switch = iota
	Always
	Never
)

// Labels contains application-supplied translations. Empty fields use English.
type Labels struct {
	Running, Completed, Warning, Failed, Skipped, Waiting, Cancelled, Info string
	Active, Elapsed, ETA                                                   string
}

type config struct {
	theme                                     *Theme
	out                                       io.Writer
	mode                                      Mode
	layout                                    Layout
	color, unicode                            Switch
	barWidth, width, height, limit, milestone int
	refresh, clock                            time.Duration
	elapsed, speed, eta, keep                 bool
	warn, danger                              float64
	labels                                    Labels
}

// Option overrides one setting on a Display.
type Option func(*config)

// WithLayout selects a preset. The last preset wins.
func WithLayout(l Layout) Option { return func(c *config) { c.layout = l } }

// WithOutput directs all display writes to w. A nil writer disables output.
func WithOutput(w io.Writer) Option { return func(c *config) { c.out = w } }

// WithMode selects terminal, plain, silent or automatic output.
func WithMode(m Mode) Option { return func(c *config) { c.mode = m } }

// WithColors controls ANSI styling independently of Unicode.
func WithColors(v Switch) Option { return func(c *config) { c.color = v } }

// WithUnicode selects graphical or ASCII marks.
func WithUnicode(v Switch) Option { return func(c *config) { c.unicode = v } }

// WithBarWidth sets preferred width including bounds, from 7 to 512 cells.
func WithBarWidth(n int) Option { return func(c *config) { c.barWidth = max(7, min(512, n)) } }

// WithSize caps the viewport. Zero dimensions use terminal detection.
func WithSize(width, height int) Option {
	return func(c *config) { c.width = width; c.height = height }
}

// WithRefresh sets the animation interval, with a minimum of 16 ms.
func WithRefresh(d time.Duration) Option {
	return func(c *config) { c.refresh = max(16*time.Millisecond, d) }
}

// WithClock sets the elapsed-only refresh period.
func WithClock(d time.Duration) Option {
	return func(c *config) { c.clock = max(16*time.Millisecond, d) }
}

// WithElapsed toggles elapsed clocks.
func WithElapsed(v bool) Option { return func(c *config) { c.elapsed = v } }

// WithSpeed toggles average rate display.
func WithSpeed(v bool) Option { return func(c *config) { c.speed = v } }

// WithETA toggles remaining time for known totals.
func WithETA(v bool) Option { return func(c *config) { c.eta = v } }

// WithWorkerLimit caps visible active rows without limiting concurrency.
func WithWorkerLimit(n int) Option { return func(c *config) { c.limit = max(0, n) } }

// WithKeepCompleted retains successful completion lines. Other outcomes are always retained.
func WithKeepCompleted(v bool) Option { return func(c *config) { c.keep = v } }

// WithMilestone sets plain progress spacing in percent. Zero disables intermediate counts.
func WithMilestone(n int) Option { return func(c *config) { c.milestone = max(0, min(100, n)) } }

// WithTimeThresholds sets warning and danger as fractions of a task timeout.
// Invalid thresholds leave the previous settings unchanged.
func WithTimeThresholds(warn, danger float64) Option {
	return func(c *config) {
		if 0 < warn && warn < danger && danger <= 1 {
			c.warn, c.danger = warn, danger
		}
	}
}

// WithLabels supplies localized status and metric names.
func WithLabels(l Labels) Option { return func(c *config) { c.labels = l } }

func settings(opts []Option) config {
	c := config{out: os.Stderr, refresh: 200 * time.Millisecond, clock: time.Second, elapsed: true, keep: true, warn: 0.5, danger: 0.8, barWidth: 48, milestone: 10}
	// Options are private pure assignments. Resolve the layout before applying overrides.
	var selection config
	for _, o := range opts {
		if o != nil {
			o(&selection)
		}
	}
	switch selection.layout {
	case Transfer:
		c.speed, c.eta = true, true
	case Workers:
		c.speed = true
	case Sequential:
		c.limit = 1
	case Compact:
		c.barWidth = 16
	}
	for _, o := range opts {
		if o != nil {
			o(&c)
		}
	}
	if c.out == nil {
		c.mode = Silent
	}
	return c
}

// Theme overrides bar and spinner glyphs. Each entry must occupy one cell.
type Theme = fill.Theme

// WithTheme copies a custom theme. Invalid themes retain the platform defaults.
func WithTheme(t Theme) Option {
	t.Tips = append([]string(nil), t.Tips...)
	t.Spinner = append([]string(nil), t.Spinner...)
	valid := len(t.Tips) > 0 && len(t.Spinner) > 0
	for _, g := range append(append([]string{t.Left, t.Right, t.Fill, t.Empty}, t.Tips...), t.Spinner...) {
		if utf8.RuneCountInString(g) != 1 || !utf8.ValidString(g) || runewidth.StringWidth(g) != 1 || strings.IndexFunc(g, unicode.IsControl) >= 0 {
			valid = false
		}
	}
	return func(c *config) {
		if valid {
			c.theme = &t
		}
	}
}
