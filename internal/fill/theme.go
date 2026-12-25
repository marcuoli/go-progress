// Package fill isolates the optional interactive mpb backend.
package fill

// Theme supplies one-cell marks to the bar and spinner builders.
type Theme struct {
	Left, Right, Fill, Empty string
	Tips, Spinner            []string
}
