package ui

import (
	"strings"
	"unicode"
)

const ellipsis = "…"

// runeWidth is the number of terminal columns a rune occupies. It errs on
// the wide side (never 0 for a printable rune) so a line is never longer on
// screen than it was measured.
func runeWidth(r rune) int {
	switch {
	case r < 0x20 || (r >= 0x7f && r < 0xa0):
		return 0
	case r < 0x1100:
		return 1
	case r <= 0x115f, // Hangul Jamo
		r >= 0x2e80 && r <= 0xa4cf, // CJK, kana, Yi
		r >= 0xac00 && r <= 0xd7a3, // Hangul syllables
		r >= 0xf900 && r <= 0xfaff, // CJK compatibility
		r >= 0xfe30 && r <= 0xfe6f, // CJK compatibility forms
		r >= 0xff00 && r <= 0xff60, // fullwidth forms
		r >= 0xffe0 && r <= 0xffe6,
		r >= 0x1f300 && r <= 0x1faff, // emoji
		r >= 0x20000 && r <= 0x3fffd: // CJK extensions
		return 2
	}
	return 1
}

// visibleWidth measures a string in terminal columns, skipping ANSI colour
// sequences.
func visibleWidth(s string) int {
	w, inEscape := 0, false
	for _, r := range s {
		switch {
		case inEscape:
			inEscape = r != 'm'
		case r == '\x1b':
			inEscape = true
		default:
			w += runeWidth(r)
		}
	}
	return w
}

// clip cuts a line to width visible columns, passing ANSI colour sequences
// through uncounted so a cut never leaves the terminal in a colour.
func clip(line string, width int) string {
	if width <= 0 {
		return line
	}
	var b strings.Builder
	visible, inEscape, styled, full := 0, false, false, false
	for _, r := range line {
		switch {
		case inEscape:
			b.WriteRune(r)
			inEscape = r != 'm'
		case r == '\x1b':
			b.WriteRune(r)
			inEscape, styled = true, true
		case full || visible+runeWidth(r) > width:
			full = true // drop everything visible from here on
		default:
			b.WriteRune(r)
			visible += runeWidth(r)
		}
	}
	if styled {
		b.WriteString(ansiReset)
	}
	return b.String()
}

// fit makes plain text exactly width columns: cut (with an ellipsis when
// asked) or padded with spaces on the right.
func fit(s string, width int, withEllipsis bool) string {
	if width <= 0 {
		return ""
	}
	if w := visibleWidth(s); w > width {
		if withEllipsis && width > 1 {
			s = clip(s, width-1) + ellipsis
		} else {
			s = clip(s, width)
		}
	}
	return s + strings.Repeat(" ", max(width-visibleWidth(s), 0))
}

// fitLeft right-aligns plain text in width columns.
func fitLeft(s string, width int) string {
	s = strings.TrimRight(fit(s, width, false), " ")
	return strings.Repeat(" ", max(width-visibleWidth(s), 0)) + s
}

func containsFold(s, substr string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(substr))
}

func printable(r rune) bool { return unicode.IsPrint(r) }
