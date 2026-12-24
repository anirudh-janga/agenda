package tui

// The marks in front of rows, with their Unicode names. There are few on
// purpose: the color and the words next to a mark say the rest. Work under way
// shows a spinner instead. The README and helpText explain them to users.
const (
	circle      = "○" // U+25CB WHITE CIRCLE: not started, or not running
	disc        = "●" // U+25CF BLACK CIRCLE: started, open or active
	tick        = "✓" // U+2713 CHECK MARK: done, passed or acked
	cross       = "✗" // U+2717 BALLOT X: blocked, failed or an error
	dash        = "–" // U+2013 EN DASH: cancelled, skipped or archived
	exclamation = "!" // U+0021 EXCLAMATION MARK: waits for the user, or a warning
	middleDot   = "·" // U+00B7 MIDDLE DOT: an item without a state
)
