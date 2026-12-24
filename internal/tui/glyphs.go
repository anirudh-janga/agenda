package tui

// The marks in front of rows, by shape and Unicode name. A shape can mean more
// than one thing, but its color and the word next to it tell which. The README
// and helpText explain them to users.
const (
	circle        = "○" // U+25CB WHITE CIRCLE: not started, or not read
	halfCircle    = "◐" // U+25D0 CIRCLE WITH LEFT HALF BLACK: started, not finished
	bullseye      = "◎" // U+25CE BULLSEYE: being verified, or waiting for the user's check
	fisheye       = "◉" // U+25C9 FISHEYE: the other half of the pulse of a bullseye
	dottedCircle  = "◌" // U+25CC DOTTED CIRCLE: a draft
	disc          = "●" // U+25CF BLACK CIRCLE: active, or an ordinary log entry
	diamond       = "◆" // U+25C6 BLACK DIAMOND: an open wave
	hollowDiamond = "◇" // U+25C7 WHITE DIAMOND: a revision, critique or note
	square        = "▪" // U+25AA BLACK SMALL SQUARE: archived, or an item in a list
	doubleBar     = "‖" // U+2016 DOUBLE VERTICAL LINE: paused
	tick          = "✓" // U+2713 CHECK MARK: done, passed or acked
	cross         = "✗" // U+2717 BALLOT X: blocked, failed or an error
	dash          = "–" // U+2013 EN DASH: cancelled or skipped
	middleDot     = "·" // U+00B7 MIDDLE DOT: locked, or a minor entry
)
