package progress

import "golang.org/x/sys/windows"

func prepareConsole(s *screen) {
	if s.fd < 0 {
		return
	}
	h := windows.Handle(s.fd)
	var mode uint32
	if windows.GetConsoleMode(h, &mode) == nil {
		if mode&windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING != 0 {
			return
		}
		if windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil {
			s.restore = func() error { return windows.SetConsoleMode(h, mode) }
			return
		}
	}
	// Legacy console: reposition once, then overwrite padded rows in one write.
	s.ansi = false
	s.rewind = func(n int) error {
		var info windows.ConsoleScreenBufferInfo
		if err := windows.GetConsoleScreenBufferInfo(h, &info); err != nil {
			return err
		}
		return windows.SetConsoleCursorPosition(h, windows.Coord{Y: int16(max(0, int(info.CursorPosition.Y)-n))})
	}
}
