package progress

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/marcuoli/go-progress/internal/fill"
	"github.com/mattn/go-runewidth"
	"golang.org/x/term"
)

type screen struct {
	fd                   int
	ansi, unicode, color bool
	rows                 int
	restore              func() error
	rewind               func(int) error
	previous             string
	bars                 fill.Set
}

func setup(c *config) screen {
	s := screen{fd: -1}
	if c.mode == Silent {
		return s
	}
	if file, ok := c.out.(interface{ Fd() uintptr }); ok && term.IsTerminal(int(file.Fd())) {
		s.fd = int(file.Fd())
	}
	if c.mode == Detect {
		c.mode = Plain
		if s.fd >= 0 && os.Getenv("TERM") != "dumb" {
			c.mode = Interactive
		}
	}
	if !fill.Supported {
		c.mode = Plain
	}
	if c.mode == Interactive {
		s.ansi = true
		prepareConsole(&s)
	}
	s.color = s.ansi && (c.color == Always || c.color == Auto && os.Getenv("NO_COLOR") == "")
	s.unicode = c.unicode == Always || c.unicode == Auto && c.mode == Interactive && os.Getenv("TERM") != "dumb"
	if c.mode == Interactive {
		s.bars = fill.New(s.unicode, c.theme)
	}
	return s
}

func (d *Display) size() (int, int) {
	w, h := d.cfg.width, d.cfg.height
	if d.screen.fd >= 0 {
		if x, y, err := term.GetSize(d.screen.fd); err == nil {
			if w <= 0 || w >= x {
				w = max(1, x-1)
			}
			if h <= 0 || h > y {
				h = y
			}
		}
	}
	if w <= 0 {
		w = 100
	}
	if h <= 0 {
		h = 25
	}
	return min(w, 8192), max(0, h-1)
}

func (d *Display) write(s string) {
	if d.err != nil || s == "" {
		return
	}
	n, err := io.WriteString(d.cfg.out, s)
	if err == nil && n != len(s) {
		err = io.ErrShortWrite
	}
	d.err = err
}

// Each frame overwrites the previous text before erasing leftover cells.
// Permanent lines enter history above the panel and are never rewound.
func (d *Display) paint(permanent string) {
	if d.cfg.mode == Silent || d.err != nil {
		return
	}
	if d.cfg.mode != Interactive {
		if permanent != "" {
			d.write(permanent + "\n")
		}
		return
	}
	d.dirty = false
	width, height := d.size()
	lines := d.panel(width, height)
	s := &d.screen
	frame := strings.Join(lines, "\n")
	if permanent == "" && frame == s.previous {
		return
	}
	s.previous = frame
	var b strings.Builder
	move := func(rows int) {
		if rows > 0 && s.ansi {
			fmt.Fprintf(&b, "\x1b[%dA\r", rows)
		}
	}
	if s.rewind != nil && s.rows > 0 {
		if err := s.rewind(s.rows); err != nil {
			d.err = err
			return
		}
	}
	move(s.rows)
	row := func(line string) {
		b.WriteString(line)
		if s.ansi {
			b.WriteString("\x1b[K")
		} else {
			b.WriteString(strings.Repeat(" ", max(0, width-runewidth.StringWidth(line))))
		}
		b.WriteString("\r\n")
	}
	old := s.rows
	if permanent != "" {
		row(permanent)
		old--
	}
	for _, line := range lines {
		row(line)
	}
	extra := max(0, old-len(lines))
	for range extra {
		row("")
	}
	move(extra)
	d.write(b.String())
	if s.rewind != nil && extra > 0 && d.err == nil {
		d.err = s.rewind(extra)
	}
	s.rows = len(lines)
}
