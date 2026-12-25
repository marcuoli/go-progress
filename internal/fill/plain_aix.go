package fill

// Supported is false because the terminal backend cannot build on AIX.
const Supported = false

// Set is unused on plain-only platforms.
type Set struct{}

// New returns an empty set for plain output.
func New(bool, *Theme) Set { return Set{} }

// Draw is unreachable on plain-only platforms.
func (*Set) Draw(int, int, bool) string { return "" }

// Advance is unused in plain mode.
func (*Set) Advance() {}
