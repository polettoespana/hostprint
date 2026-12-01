package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// planned commands the docs may name before they exist.
var plannedCommands = map[string]bool{"export": true}

var inlineCode = regexp.MustCompile("`([^`]+)`")

// documentedCommands returns the hostprint command lines written in the README
// and docs/*.md: lines of ```sh blocks, "$ hostprint" lines and usage lines
// ("[--" or "<") of other blocks, and inline `hostprint …` code.
func documentedCommands(t *testing.T) map[string][]string {
	t.Helper()
	files, _ := filepath.Glob("../../docs/*.md")
	files = append(files, "../../README.md")
	if len(files) < 3 {
		t.Fatalf("docs not found: %v", files)
	}
	cmds := map[string][]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		fence, lang := false, ""
		for _, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(l, "```") {
				fence, lang = !fence, strings.TrimPrefix(l, "```")
				continue
			}
			var c string
			switch {
			case fence && lang == "sh":
				c = strings.TrimPrefix(strings.TrimSpace(l), "./")
			case fence:
				s := strings.TrimSpace(l)
				if after, ok := strings.CutPrefix(s, "$ "); ok {
					c = after
				} else if strings.HasPrefix(s, "hostprint ") && (strings.Contains(s, "[--") || strings.Contains(s, "<")) {
					c = s
				}
			default:
				for _, m := range inlineCode.FindAllStringSubmatch(l, -1) {
					if strings.HasPrefix(m[1], "hostprint ") {
						cmds[f] = append(cmds[f], m[1])
					}
				}
			}
			if strings.HasPrefix(c, "hostprint ") {
				cmds[f] = append(cmds[f], c)
			}
		}
	}
	return cmds
}

// argsOf turns a documented line into real arguments: placeholders become
// sample values, optional positionals ([A] [B]) are dropped, alternatives
// (a|b|c, outside <…>) become their first choice.
func argsOf(line string) []string {
	var args []string
	prevFlag := false
	for _, tok := range strings.Fields(line)[1:] {
		raw := tok
		tok = strings.Trim(tok, "[]")
		switch {
		case tok == "" || tok == "…" || tok == "A" || tok == "B":
			continue
		case strings.HasPrefix(raw, "<") && len(args) > 0 && args[0] == "show":
			tok = "apt" // <source>
		case strings.HasPrefix(raw, "<"):
			tok = "7d"
		case strings.Contains(tok, "|"):
			tok = strings.SplitN(tok, "|", 2)[0]
		case prevFlag && strings.Contains(tok, "YYYY"):
			tok = "2026-10-01"
		}
		prevFlag = strings.HasPrefix(tok, "--")
		args = append(args, tok)
	}
	return args
}

// TestDocsMatchCLI runs every command line of the docs against a fake root: a
// subcommand or flag the CLI does not know fails here, so the docs cannot drift.
func TestDocsMatchCLI(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	root, home := fakeRoot(t), t.TempDir()
	n := 0
	for file, lines := range documentedCommands(t) {
		for _, l := range lines {
			args := argsOf(l)
			if len(args) == 0 || plannedCommands[args[0]] {
				continue
			}
			n++
			if args[0] != "version" {
				args = append(args, "--root", root, "--home", home)
			}
			_, err := runCmd(t, args...)
			if err != nil && (strings.HasPrefix(err.Error(), "usage:") || strings.HasPrefix(err.Error(), "unknown command") ||
				strings.HasPrefix(err.Error(), "unknown source") ||
				strings.HasPrefix(err.Error(), "--install-date must")) {
				t.Errorf("%s: %q: %v", filepath.Base(file), l, err)
			}
		}
	}
	if n < 10 {
		t.Errorf("only %d command lines found in the docs: the extraction is broken", n)
	}
}

func TestArgsOf(t *testing.T) {
	cases := map[string]string{
		"hostprint scan [--all] [--json] [--no-save] [--install-date YYYY-MM-DD[THH:MM]]": "scan --all --json --no-save --install-date 2026-10-01",
		"hostprint diff [A] [B] [--all] [--json]":                                         "diff --all --json",
		"hostprint since <YYYY-MM-DD|today|yesterday|Nd> [--json]":                        "since 7d --json",
		"hostprint scan --install-date 2026-10-01T09:15":                                  "scan --install-date 2026-10-01T09:15",
		"hostprint scan [--details|--all|--json] [--no-save]":                             "scan --details --no-save",
		"hostprint show [etc|apt|snap|systemd|dconf] [--all]":                             "show etc --all",
		"hostprint show <source> --all":                                                   "show apt --all",
	}
	for in, want := range cases {
		if got := strings.Join(argsOf(in), " "); got != want {
			t.Errorf("argsOf(%q) = %q, want %q", in, got, want)
		}
	}
	// a wrong flag must be caught
	if _, err := runCmd(t, "scan", "--everything"); err == nil || !strings.HasPrefix(err.Error(), "usage:") {
		t.Errorf("unknown flag not reported as usage: %v", err)
	}
}
