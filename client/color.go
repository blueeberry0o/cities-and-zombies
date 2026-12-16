package client

import (
	"io"
	"os"
)

// colTower is the 256-color SGR foreground sequence for tower cells
// (Story 6): bright magenta, distinct from every other kind — city blue
// (33), zombie green (46), unit cyan (51), selected-unit yellow (226),
// wall grey (245) and empty near-black (16). It lives here (the color
// policy file) and is consumed by renderer.go's cellColor.
const colTower = "\x1b[38;5;201m"

// DetectColorEnabled reports whether the terminal attached to w is likely
// to render colors. It is stdlib-only (os.Getenv + os.File.Stat), with no
// terminal library.
//
// Color rule (explicit, applied in order — any hit means NO color):
//  1. NO_COLOR is set to any non-empty value (no-color.org convention;
//     deliberately, even "0" counts as "set", matching the convention's
//     "present and non-empty" semantics).
//  2. TERM is unset or "dumb".
//  3. w is not an *os.File, or the file is not a character device —
//     i.e. stdout is piped or redirected, so escape codes would be
//     shown as noise or stripped by an intermediary.
//
// If none of those hit, color is enabled. The renderer exposes the result
// as ANSI.Color, so a caller may also override the choice explicitly.
func DetectColorEnabled(w io.Writer) bool {
	if !envAllowsColor() {
		return false
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// envAllowsColor applies the environment half of the color rule: NO_COLOR
// set to a non-empty value disables color, as does an unset or "dumb"
// TERM. Split out from DetectColorEnabled so the env-var rule is unit
// testable with t.Setenv, without needing a real TTY.
func envAllowsColor() bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	term := os.Getenv("TERM")
	return term != "" && term != "dumb"
}
