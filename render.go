package progress

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/acarl005/stripansi"
	"github.com/marcuoli/go-textoutput/table"
	"github.com/mattn/go-runewidth"
)

func (d *Display) label(v state) string {
	l := d.cfg.labels
	custom := [...]string{l.Running, l.Completed, l.Warning, l.Failed, l.Skipped, l.Waiting, l.Cancelled, l.Info}
	defaults := [...]string{"Running", "Completed", "Warning", "Failed", "Skipped", "Waiting", "Cancelled", "Info"}
	return word(custom[v], defaults[v])
}
func word(value, fallback string) string {
	if v := clean(value); v != "" {
		return v
	}
	return fallback
}

func (d *Display) style(text string, color int) string {
	if !d.screen.color || color == 0 {
		return text
	}
	return fmt.Sprintf("\x1b[%dm%s\x1b[0m", color, text)
}
func (d *Display) mark(s state) string {
	if s == running {
		return d.screen.bars.Draw(1, 0, true)
	}
	v := [...]string{"", "OK", "!", "X", "-", "o", "#", "i"}
	if d.screen.unicode {
		v = [...]string{"", "✓", "⚠", "✗", "⊘", "○", "■", "ℹ"}
	}
	return d.style(v[s], [...]int{0, 32, 33, 31, 90, 90, 33, 36}[s])
}

func elapsed(delta time.Duration) string {
	seconds := int64(max(0, delta) / time.Second)
	return fmt.Sprintf("%02d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
}

func (t *Task) clocks(now time.Time) string {
	if !t.d.cfg.elapsed {
		return ""
	}
	step := now.Sub(t.step)
	color := 0
	if t.state == running && t.timeout > 0 {
		ratio := float64(step) / float64(t.timeout)
		switch {
		case ratio >= t.d.cfg.danger:
			color = 31
		case ratio >= t.d.cfg.warn:
			color = 33
		}
	}
	text := t.d.style(elapsed(step), color)
	if t.d.cfg.layout != Compact && (!t.start.Equal(t.step) || t.d.cfg.layout == Sequential || t.d.cfg.layout == Hierarchical) {
		text += " / " + elapsed(now.Sub(t.start))
	}
	return "[" + text + "]"
}

func (t *Task) percent() int {
	if t.total <= 0 {
		return 0
	}
	return min(99, int(100*min(1, float64(t.current)/float64(t.total))))
}

func (t *Task) amount(x int64) string {
	if !t.bytes {
		return fmt.Sprint(x)
	}
	return byteSize(float64(x))
}
func byteSize(x float64) string {
	units := [...]string{"B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	i := 0
	for x >= 1024 && i < len(units)-1 {
		x /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f B", x)
	}
	return fmt.Sprintf("%.1f %s", x, units[i])
}

func (t *Task) counter() string {
	if t.total <= 0 {
		if t.current > 0 {
			return t.amount(t.current)
		}
		return ""
	}
	total := t.amount(t.total)
	if t.estimated {
		total = "~" + total
	}
	return t.amount(t.current) + "/" + total
}
func (t *Task) rates(now time.Time) string {
	dur := now.Sub(t.start).Seconds()
	if dur < 0.1 || t.current == 0 || t.state == waiting {
		return ""
	}
	c := t.d.cfg
	speed := float64(t.current) / dur
	var fields []string
	if c.speed {
		rate := fmt.Sprintf("%.1f", speed)
		if t.bytes {
			rate = byteSize(speed)
		}
		fields = append(fields, rate+"/s")
	}
	if c.eta && !t.estimated && t.total > t.current && !t.ended() {
		secs := math.Ceil(float64(t.total-t.current) / speed)
		if secs < math.MaxInt64/float64(time.Second) {
			fields = append(fields, word(c.labels.ETA, "ETA")+" "+elapsed(time.Duration(secs)*time.Second))
		}
	}
	return strings.Join(fields, " ")
}

func (t *Task) title() string {
	s := t.name
	for p := t.parent; p != nil; p = p.parent {
		s = p.name + " / " + s
	}
	return s
}
func join(fields ...string) string {
	nonempty := fields[:0]
	for _, s := range fields {
		if s != "" {
			nonempty = append(nonempty, s)
		}
	}
	return strings.Join(nonempty, "  ")
}

func (d *Display) event(t *Task) {
	if d.cfg.mode == Silent {
		return
	}
	if d.cfg.mode == Interactive && !t.ended() {
		d.paint("")
		return
	}
	if t.state == completed && !d.cfg.keep {
		d.paint("")
		return
	}
	now := time.Now()
	stamp := ""
	if d.cfg.layout == Operations {
		stamp = now.Format("15:04:05.000")
	}
	label := d.label(t.state)
	if d.cfg.mode == Interactive {
		label = d.mark(t.state) + " " + label
	}
	duration := ""
	if d.cfg.elapsed {
		duration = "[" + now.Sub(t.start).Round(time.Millisecond).String() + "]"
	}
	count := t.counter()
	if t.state == completed && t.total > 0 && t.current == t.total && !t.estimated {
		count += " 100%"
	}
	d.paint(join(stamp, label, t.title(), t.detail, count, t.rates(now), duration))
}

func cells(s string) int { return runewidth.StringWidth(stripansi.Strip(s)) }

// shorten preserves both ends of paths and identifiers on grapheme boundaries.
func shorten(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if cells(s) <= width {
		return s
	}
	if width < 5 {
		return runewidth.Truncate(s, width, "")
	}
	left := (width - 3) / 2
	return runewidth.Truncate(s, left, "") + "..." + runewidth.TruncatePrefix(s, width-3-left, "")
}

func (t *Task) row(now time.Time, width, labelWidth int) rowLayout {
	d := t.d
	label := t.name
	if t.parent != nil {
		level := 0
		for p := t.parent; p != nil; p = p.parent {
			level++
		}
		label = strings.Repeat("  ", min(10, level)) + "+- " + label
	}
	if t.state == waiting {
		label += " " + d.label(waiting)
	}
	if t.detail != "" {
		label += " " + t.detail
	}
	mark := d.mark(t.state)
	counter, clocks, rates := t.counter(), t.clocks(now), t.rates(now)
	// Keep identity, count and outcome visible as width shrinks.
	suffix := join(counter, clocks, rates)
	if cells(suffix)+labelWidth+6 > width {
		suffix = join(counter, clocks)
	}
	if cells(suffix)+labelWidth+6 > width {
		suffix = counter
	}
	if cells(suffix)+10 > width {
		suffix = ""
	}
	room := width - cells(mark) - 1
	if room <= 0 {
		return rowLayout{mark: shorten(stripansi.Strip(mark), width)}
	}
	if suffix != "" {
		room -= cells(suffix) + 2
	}
	return rowLayout{t, mark, label, suffix, room}
}

type rowLayout struct {
	task                *Task
	mark, label, suffix string
	room                int
}

func (r rowLayout) hasBar() bool { return r.task != nil && r.task.total > 0 && r.task.state == running }

func (r rowLayout) line(barSize, labelWidth int) string {
	if r.task == nil {
		return r.mark
	}
	bar := ""
	room := r.room
	if r.hasBar() && barSize >= 7 {
		pct := r.task.percent()
		bar = r.task.d.screen.bars.Draw(barSize, pct, false) + fmt.Sprintf(" %3d%%", pct)
		room -= barSize + 7
	} else {
		labelWidth = room
	}
	field := max(0, min(room, labelWidth))
	name := runewidth.FillRight(shorten(r.label, field), field)
	return strings.TrimRight(r.mark+" "+join(name, bar, r.suffix), " ")
}

func (d *Display) panel(width, height int) []string {
	if len(d.active) == 0 || height < 1 {
		return nil
	}
	now := time.Now()
	rows := d.active
	var overall *Task
	if d.overall != nil && !d.overall.ended() && height > 1 {
		overall = d.overall
		rows = nil
		for _, t := range d.active {
			if t != overall {
				rows = append(rows, t)
			}
		}
		height--
	}
	switch d.cfg.layout {
	case Hierarchical:
		all := rows
		rows = nil
		byParent := map[*Task][]*Task{}
		for _, t := range all {
			parent := t.parent
			if parent == overall {
				parent = nil
			}
			byParent[parent] = append(byParent[parent], t)
		}
		var appendChildren func(*Task)
		appendChildren = func(parent *Task) {
			for _, t := range byParent[parent] {
				rows = append(rows, t)
				appendChildren(t)
			}
		}
		appendChildren(nil)
	case Workers:
		all := rows
		rows = nil
		for _, counters := range []bool{false, true} {
			for _, t := range all {
				if (t.total > 0) == counters {
					rows = append(rows, t)
				}
			}
		}
	}
	showFooter := d.cfg.layout == Standard || d.cfg.layout == Operations || d.cfg.layout == Workers || d.cfg.layout == Hierarchical
	limit := height
	if showFooter && height > 1 {
		limit--
	} else {
		showFooter = false
	}
	if d.cfg.limit > 0 {
		limit = min(limit, d.cfg.limit)
	}
	limit = min(limit, len(rows))
	labelWidth := max(5, min(32, width/4))
	if d.cfg.layout == Compact {
		labelWidth = min(18, labelWidth)
	}
	// Allocate the bar column once per frame, including the pinned total.
	layouts := make([]rowLayout, 0, limit+1)
	for _, t := range rows[:limit] {
		layouts = append(layouts, t.row(now, width, labelWidth))
	}
	if overall != nil {
		layouts = append(layouts, overall.row(now, width, labelWidth))
	}
	barSize := d.cfg.barWidth
	for _, r := range layouts {
		if r.hasBar() {
			barSize = min(barSize, r.room-labelWidth-7)
		}
	}
	lines := make([]string, 0, len(layouts)+1)
	for _, r := range layouts {
		lines = append(lines, r.line(barSize, labelWidth))
	}
	if showFooter {
		var parts []string
		parts = append(parts, fmt.Sprintf("%s %d", word(d.cfg.labels.Active, "Active"), len(rows)))
		if len(rows) > limit {
			parts = append(parts, fmt.Sprintf("+%d", len(rows)-limit))
		}
		for _, s := range []state{completed, warning, failed, skipped, cancelled} {
			if d.counts[s] > 0 {
				parts = append(parts, fmt.Sprintf("%s %d", d.label(s), d.counts[s]))
			}
		}
		if d.cfg.elapsed {
			parts = append(parts, word(d.cfg.labels.Elapsed, "Elapsed")+" "+elapsed(now.Sub(d.start)))
		}
		lines = append(lines, shorten(strings.Join(parts, " | "), width))
	}
	return lines
}

// Summary returns a control-free, aligned snapshot of terminal outcomes.
// Active tasks and child tasks are counted independently of bar units.
func (d *Display) Summary() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var rows [][]string
	for _, s := range []state{completed, warning, failed, skipped, cancelled} {
		if n := d.counts[s]; n > 0 {
			rows = append(rows, []string{d.label(s), fmt.Sprint(n)})
		}
	}
	var b strings.Builder
	_ = table.WriteSpaceTable(&b, []table.TableColumn{{}, {Alignment: table.AlignRight}}, rows, false)
	return b.String()
}
