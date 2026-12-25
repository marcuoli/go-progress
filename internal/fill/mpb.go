//go:build !aix

package fill

import (
	"strings"

	"github.com/vbauerster/mpb/v8"
	"github.com/vbauerster/mpb/v8/decor"
)

// Set chooses one animation phase per tick for all rows. A shared mutable
// mpb filler with multiple frames would advance once per row and freeze
// when the number of rows is a multiple of its frame count.
type Set struct {
	bars, spinners []mpb.BarFiller
	phase          uint64
}

// New creates independent fillers for the selected terminal style.
func New(unicode bool, t *Theme) Set {
	if t == nil {
		if unicode {
			t = &Theme{Left: "|", Right: "|", Fill: "█", Empty: "░", Tips: []string{"░", "▒", "▓", "█", "▓", "▒", "░"}, Spinner: []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}}
		} else {
			t = &Theme{Left: "[", Right: "]", Fill: "=", Empty: "-", Tips: []string{">"}, Spinner: []string{"-", "\\", "|", "/"}}
		}
	}
	var set Set
	style := mpb.BarStyle().Lbound(t.Left).Rbound(t.Right).Filler(t.Fill).Padding(t.Empty)
	for _, tip := range t.Tips {
		set.bars = append(set.bars, style.Tip(tip).Build())
	}
	for _, spin := range t.Spinner {
		set.spinners = append(set.spinners, mpb.SpinnerStyle(spin).Build())
	}
	return set
}

// Advance moves the entire display to its next animation frame.
func (f *Set) Advance() { f.phase++ }

// Draw returns a spinner or a bounded bar for a live counter.
func (f *Set) Draw(width, pct int, spin bool) string {
	var b strings.Builder
	filler := f.bars[f.phase%uint64(len(f.bars))]
	if spin {
		filler = f.spinners[f.phase%uint64(len(f.spinners))]
		width = 1
	}
	// A nonterminal counter must leave an empty cell even if rounding would
	// produce a full bar. The percentage text retains its independent precision.
	inner := max(1, width-2)
	cells := min(inner-1, (pct*inner+50)/100)
	_ = filler.Fill(&b, decor.Statistics{AvailableWidth: width, RequestedWidth: width, Current: int64(cells), Total: int64(inner)})
	return b.String()
}

// Supported indicates that the upstream backend builds on this target.
const Supported = true
