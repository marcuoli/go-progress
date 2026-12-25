//go:build !windows && !aix

package progress

func prepareConsole(*screen) {}
