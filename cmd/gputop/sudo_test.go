package main

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestStripSudo(t *testing.T) {
	for _, c := range []struct{ in, want []string }{
		{[]string{"--sudo"}, []string{}},
		{[]string{"--sudo", "--json"}, []string{"--json"}},
		{[]string{"serve", "-sudo", "--addr", "127.0.0.1:9400"}, []string{"serve", "--addr", "127.0.0.1:9400"}},
		{[]string{"--interval", "2s", "--sudo=true", "--once"}, []string{"--interval", "2s", "--once"}},
		// Not the flag: a value, and anything after "--".
		{[]string{"--keys", "sudo", "--", "--sudo"}, []string{"--keys", "sudo", "--", "--sudo"}},
	} {
		if got := stripSudo(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("stripSudo(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// Arguments reach sudo one per element, after "--", whatever they contain.
func TestSudoArgvPassesArgumentsVerbatim(t *testing.T) {
	hostile := []string{"--keys", "x; rm -rf /", "$(id)", "-u root"}
	got := sudoArgv("/opt/gputop/gputop", hostile)
	want := append([]string{"sudo", "--", "/opt/gputop/gputop"}, hostile...)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("sudoArgv = %q, want %q", got, want)
	}
}

func TestSelfPathIsAbsoluteAndResolved(t *testing.T) {
	p, err := selfPath()
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(p) {
		t.Errorf("selfPath = %q, not absolute", p)
	}
	if resolved, err := filepath.EvalSymlinks(p); err != nil || resolved != p {
		t.Errorf("selfPath = %q still contains a symlink (resolves to %q, err %v)", p, resolved, err)
	}
}

func TestServeSudoOnlyOnLoopback(t *testing.T) {
	for addr, refused := range map[string]bool{
		"127.0.0.1:9400": false, "localhost:9400": false, "[::1]:9400": false,
		"0.0.0.0:9400": true, ":9400": true, "gpu-box.example.com:9400": true,
	} {
		err := checkServeSudo(true, addr)
		if (err != nil) != refused {
			t.Errorf("checkServeSudo(true, %q) = %v, want refused=%v", addr, err, refused)
		}
		if err != nil && !strings.Contains(err.Error(), "root should not listen on the network") {
			t.Errorf("refusal does not say why: %v", err)
		}
		if err := checkServeSudo(false, addr); err != nil {
			t.Errorf("without --sudo %q must be allowed: %v", addr, err)
		}
	}
}

func TestUsageMentionsSudo(t *testing.T) {
	if !strings.Contains(usage, "--sudo") {
		t.Error("help text does not mention --sudo")
	}
}
