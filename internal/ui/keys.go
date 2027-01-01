package ui

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

type keyCode int

const (
	keyRune keyCode = iota // a printable character, in key.r
	keyUp
	keyDown
	keyLeft
	keyRight
	keyPgUp
	keyPgDn
	keyHome
	keyEnd
	keyEnter
	keyEsc
	keyBackspace
	keyTab
	keyCtrlC
	keyF1 // keyF1+n-1 is Fn, up to F10
	keyF2
	keyF3
	keyF4
	keyF5
	keyF6
	keyF7
	keyF8
	keyF9
	keyF10
)

type key struct {
	code keyCode
	r    rune
}

const (
	byteEsc       = 0x1b
	byteCtrlC     = 0x03
	byteBackspace = 0x08
	byteDelete    = 0x7f
)

// decodeKeys turns bytes read from a raw terminal into keys. One read is
// decoded at a time: terminals send an escape sequence in a single write, so
// an ESC that ends the buffer is the Escape key, and a sequence cut off by
// the end of the buffer is dropped rather than typed as text.
func decodeKeys(b []byte) []key {
	var keys []key
	for i := 0; i < len(b); {
		c := b[i]
		switch {
		case c == byteEsc:
			k, n := decodeEscape(b[i:])
			if k.code != keyRune {
				keys = append(keys, k)
			}
			i += n
		case c == '\r' || c == '\n':
			keys = append(keys, key{code: keyEnter})
			i++
		case c == byteDelete || c == byteBackspace:
			keys = append(keys, key{code: keyBackspace})
			i++
		case c == byteCtrlC:
			keys = append(keys, key{code: keyCtrlC})
			i++
		case c == '\t':
			keys = append(keys, key{code: keyTab})
			i++
		case c < 0x20:
			i++ // other control characters mean nothing here
		default:
			r, n := utf8.DecodeRune(b[i:])
			if r != utf8.RuneError {
				keys = append(keys, key{code: keyRune, r: r})
			}
			i += n
		}
	}
	return keys
}

// decodeEscape decodes the sequence starting at b[0] == ESC and returns the
// key (code keyRune means "nothing") and the number of bytes consumed.
func decodeEscape(b []byte) (key, int) {
	if len(b) == 1 {
		return key{code: keyEsc}, 1
	}
	switch b[1] {
	case '[': // CSI: ESC [ parameters intermediates final
		// The Linux console sends ESC [ [ A..E for F1..F5.
		if len(b) >= 4 && b[2] == '[' && b[3] >= 'A' && b[3] <= 'E' {
			return key{code: keyF1 + keyCode(b[3]-'A')}, 4
		}
		j := 2
		for j < len(b) && b[j] >= 0x20 && b[j] <= 0x3f {
			j++
		}
		if j >= len(b) {
			return key{}, len(b) // incomplete
		}
		return key{code: csiKey(string(b[2:j]), b[j])}, j + 1
	case 'O': // SS3: ESC O final (application cursor keys, F1..F4)
		if len(b) < 3 {
			return key{}, len(b)
		}
		return key{code: finalKey(b[2])}, 3
	}
	// ESC followed by something else: the Escape key, then that something.
	return key{code: keyEsc}, 1
}

// finalKey maps the final byte shared by CSI and SS3 sequences.
func finalKey(final byte) keyCode {
	switch final {
	case 'A':
		return keyUp
	case 'B':
		return keyDown
	case 'C':
		return keyRight
	case 'D':
		return keyLeft
	case 'H':
		return keyHome
	case 'F':
		return keyEnd
	case 'P':
		return keyF1
	case 'Q':
		return keyF2
	case 'R':
		return keyF3
	case 'S':
		return keyF4
	}
	return keyRune
}

// csiKey maps a CSI sequence. Modifier parameters ("1;5A") are ignored.
func csiKey(params string, final byte) keyCode {
	if final != '~' {
		return finalKey(final)
	}
	first, _, _ := strings.Cut(params, ";")
	n, _ := strconv.Atoi(first)
	switch {
	case n == 1 || n == 7:
		return keyHome
	case n == 4 || n == 8:
		return keyEnd
	case n == 5:
		return keyPgUp
	case n == 6:
		return keyPgDn
	case n >= 11 && n <= 15: // F1..F5
		return keyF1 + keyCode(n-11)
	case n >= 17 && n <= 21: // F6..F10 (16 is skipped by every terminal)
		return keyF6 + keyCode(n-17)
	}
	return keyRune
}

var scriptKeyNames = map[string]keyCode{
	"up": keyUp, "down": keyDown, "left": keyLeft, "right": keyRight,
	"pgup": keyPgUp, "pgdn": keyPgDn, "home": keyHome, "end": keyEnd,
	"enter": keyEnter, "esc": keyEsc, "backspace": keyBackspace, "tab": keyTab,
	"f1": keyF1, "f2": keyF2, "f3": keyF3, "f4": keyF4, "f5": keyF5,
	"f6": keyF6, "f7": keyF7, "f8": keyF8, "f9": keyF9, "f10": keyF10,
}

// parseKeyScript parses the --keys test flag: comma-separated steps, each a
// key name (down, pgup, f3, enter, esc, space, ...) or literal text to type
// ("/py" types three characters). One step is applied per frame.
func parseKeyScript(script string) [][]key {
	var steps [][]key
	if script == "" {
		return nil
	}
	for _, token := range strings.Split(script, ",") {
		switch code, named := scriptKeyNames[token]; {
		case named:
			steps = append(steps, []key{{code: code}})
		case token == "space":
			steps = append(steps, []key{{code: keyRune, r: ' '}})
		case token == "comma":
			steps = append(steps, []key{{code: keyRune, r: ','}})
		default:
			var typed []key
			for _, r := range token {
				typed = append(typed, key{code: keyRune, r: r})
			}
			steps = append(steps, typed)
		}
	}
	return steps
}
