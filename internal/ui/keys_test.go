package ui

import (
	"reflect"
	"testing"
)

func codes(keys []key) []keyCode {
	out := make([]keyCode, len(keys))
	for i, k := range keys {
		out[i] = k.code
	}
	return out
}

func TestDecodeKeysSequences(t *testing.T) {
	for in, want := range map[string]keyCode{
		// CSI cursor keys, and the SS3 forms sent in application mode.
		"\x1b[A": keyUp, "\x1b[B": keyDown, "\x1b[C": keyRight, "\x1b[D": keyLeft,
		"\x1bOA": keyUp, "\x1bOB": keyDown, "\x1bOC": keyRight, "\x1bOD": keyLeft,
		"\x1b[H": keyHome, "\x1b[F": keyEnd, "\x1bOH": keyHome, "\x1bOF": keyEnd,
		"\x1b[1~": keyHome, "\x1b[4~": keyEnd, "\x1b[7~": keyHome, "\x1b[8~": keyEnd,
		"\x1b[5~": keyPgUp, "\x1b[6~": keyPgDn,
		// Function keys: SS3 (xterm F1-F4), CSI ~ (everything), Linux console.
		"\x1bOP": keyF1, "\x1bOQ": keyF2, "\x1bOR": keyF3, "\x1bOS": keyF4,
		"\x1b[11~": keyF1, "\x1b[13~": keyF3, "\x1b[14~": keyF4, "\x1b[15~": keyF5,
		"\x1b[17~": keyF6, "\x1b[21~": keyF10,
		"\x1b[[A": keyF1, "\x1b[[E": keyF5,
		// Modifiers are ignored, not mistaken for another key.
		"\x1b[1;5A": keyUp, "\x1b[5;2~": keyPgUp, "\x1b[1;2P": keyF1,
		"\r": keyEnter, "\n": keyEnter, "\x7f": keyBackspace, "\b": keyBackspace,
		"\x03": keyCtrlC, "\t": keyTab, "\x1b": keyEsc,
	} {
		got := decodeKeys([]byte(in))
		if len(got) != 1 || got[0].code != want {
			t.Errorf("decodeKeys(%q) = %+v, want one key with code %d", in, got, want)
		}
	}
}

func TestDecodeKeysText(t *testing.T) {
	got := decodeKeys([]byte("qM/é漢"))
	want := []key{{keyRune, 'q'}, {keyRune, 'M'}, {keyRune, '/'}, {keyRune, 'é'}, {keyRune, '漢'}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestDecodeKeysMixedBurst(t *testing.T) {
	got := codes(decodeKeys([]byte("\x1b[B\x1b[Bq\x1bOR\x1b")))
	want := []keyCode{keyDown, keyDown, keyRune, keyF3, keyEsc}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// Unknown or cut-off sequences must vanish rather than be typed as text:
// "[", "2" and "~" arriving in a search box would be a bug.
func TestDecodeKeysDropsUnknownAndIncomplete(t *testing.T) {
	for _, in := range []string{"\x1b[2~", "\x1b[200~", "\x1b[", "\x1b[1;5", "\x1bO", "\x1b[Z", "\x00\x01\x02"} {
		if got := decodeKeys([]byte(in)); len(got) != 0 {
			t.Errorf("decodeKeys(%q) = %+v, want nothing", in, got)
		}
	}
	// Alt+x arrives as ESC x: Escape, then the letter.
	if got := codes(decodeKeys([]byte("\x1bx"))); !reflect.DeepEqual(got, []keyCode{keyEsc, keyRune}) {
		t.Errorf("ESC x = %v", got)
	}
}

func TestParseKeyScript(t *testing.T) {
	steps := parseKeyScript("down,pgdn,M,/py,enter,space,f10")
	if len(steps) != 7 {
		t.Fatalf("got %d steps: %+v", len(steps), steps)
	}
	if steps[0][0].code != keyDown || steps[1][0].code != keyPgDn || steps[4][0].code != keyEnter || steps[6][0].code != keyF10 {
		t.Errorf("named keys = %+v", steps)
	}
	if !reflect.DeepEqual(steps[2], []key{{keyRune, 'M'}}) || !reflect.DeepEqual(steps[5], []key{{keyRune, ' '}}) {
		t.Errorf("literal keys = %+v %+v", steps[2], steps[5])
	}
	if !reflect.DeepEqual(steps[3], []key{{keyRune, '/'}, {keyRune, 'p'}, {keyRune, 'y'}}) {
		t.Errorf("typed text = %+v", steps[3])
	}
	if parseKeyScript("") != nil {
		t.Error("empty script must have no steps")
	}
}
