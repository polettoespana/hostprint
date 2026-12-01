// Package privacy holds one test: the repo is public, so no file in it may name
// the people or the machine it was developed on.
//
// Generic rules always run (contributors, CI). The private words of the
// development machine are checked too when HOSTPRINT_DEVBOX_DATA is set (then
// a missing words file is a failure) or when HOSTPRINT_PRIVATE_WORDS_FILE names
// the file. Hits on a private word never print the word.
package privacy

import (
	"bufio"
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const root = "../.."

var (
	homeRe    = regexp.MustCompile(`/home/[A-Za-z0-9._-]+`)
	emailRe   = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}`)
	reqByRe   = regexp.MustCompile(`(?i)requested-by: [A-Za-z0-9._-]+`)
	scratchRe = regexp.MustCompile(`-home-[A-Za-z0-9]`)
)

// allowed e-mail addresses and domains (the publisher, examples, distro maintainers),
// GNOME extension UUIDs, which have the shape of an address but name a public extension,
// and systemd template instances (getty@tty1.service).
var (
	allowedEmails = map[string]bool{
		"info@poletto.es":                    true,
		"nightthemeswitcher@romainvigier.fr": true, // extension UUID (collect/dconf)
	}
	allowedDomains = []string{"example.org", "example.com", "debian.org", "ubuntu.com"}
)

func emailAllowed(addr string) bool {
	addr = strings.ToLower(addr)
	if allowedEmails[addr] {
		return true
	}
	_, dom, _ := strings.Cut(addr, "@")
	for _, t := range []string{".service", ".socket", ".timer", ".path", ".mount", ".target", ".slice"} {
		if strings.HasSuffix(dom, t) {
			return true // a systemd unit instance, not an address
		}
	}
	for _, d := range allowedDomains {
		if dom == d || strings.HasSuffix(dom, "."+d) {
			return true
		}
	}
	return false
}

// genericHits returns the generic-rule problems of one text (contents or a path).
func genericHits(text string) []string {
	var out []string
	for _, m := range homeRe.FindAllString(text, -1) {
		if m != "/home/user" {
			out = append(out, "home path "+m)
		}
	}
	for _, m := range emailRe.FindAllString(text, -1) {
		if !emailAllowed(m) {
			out = append(out, "e-mail "+m)
		}
	}
	for _, m := range reqByRe.FindAllString(text, -1) {
		if strings.ToLower(m) != "requested-by: user" {
			out = append(out, "apt user "+m)
		}
	}
	if scratchRe.MatchString(text) {
		out = append(out, "encoded home path (-home-…)")
	}
	return out
}

// repoFiles lists what would be published: tracked files plus untracked ones
// git does not ignore. Without git (a module zip) it walks the tree.
func repoFiles(t *testing.T) []string {
	t.Helper()
	out, err := exec.Command("git", "-C", root, "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
	if err == nil {
		var files []string
		for _, f := range bytes.Split(out, []byte{0}) {
			if len(f) > 0 {
				files = append(files, string(f))
			}
		}
		return files
	}
	t.Logf("git not usable (%v): walking the tree", err)
	var files []string
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(root, p)
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	return files
}

// privateWords reads the words file, or returns nil when none is configured.
func privateWords(t *testing.T) []string {
	t.Helper()
	path := os.Getenv("HOSTPRINT_PRIVATE_WORDS_FILE")
	strict := path != ""
	if path == "" {
		if d := os.Getenv("HOSTPRINT_DEVBOX_DATA"); d != "" {
			path, strict = filepath.Join(d, "private-words.txt"), true
		}
	}
	if path == "" {
		t.Log("no private words configured: generic rules only")
		return nil
	}
	if !filepath.IsAbs(path) {
		t.Fatalf("the private words path must be absolute (tests run in their package directory)")
	}
	f, err := os.Open(path)
	if err != nil {
		if strict {
			t.Fatalf("private words file not readable: %v", err)
		}
		return nil
	}
	defer f.Close()
	var words []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if w := strings.ToLower(strings.TrimSpace(sc.Text())); w != "" && !strings.HasPrefix(w, "#") {
			words = append(words, w)
		}
	}
	if len(words) == 0 {
		t.Fatal("private words file is empty")
	}
	return words
}

// mask hides every private word in s, so a report never prints one.
func mask(s string, words []string) string {
	low := strings.ToLower(s)
	for _, w := range words {
		for i := strings.Index(low, w); i >= 0; i = strings.Index(low, w) {
			s = s[:i] + strings.Repeat("*", len(w)) + s[i+len(w):]
			low = low[:i] + strings.Repeat("*", len(w)) + low[i+len(w):]
		}
	}
	return s
}

// wordHits returns the indexes (1-based) of the private words found in text.
func wordHits(text string, words []string) []int {
	low := strings.ToLower(text)
	var out []int
	for i, w := range words {
		if strings.Contains(low, w) {
			out = append(out, i+1)
		}
	}
	return out
}

func TestNoPersonalData(t *testing.T) {
	words := privateWords(t)
	files := repoFiles(t)
	if len(files) == 0 {
		t.Fatal("no files listed")
	}
	for _, f := range files {
		name := mask(f, words)
		if strings.HasPrefix(f, "devbox-data/") || strings.Contains(f, "/devbox-data/") {
			t.Errorf("%s: the private data folder must never be in this repo", name)
		}
		for _, h := range genericHits(f) {
			t.Errorf("file name %s: %s", name, mask(h, words))
		}
		for _, n := range wordHits(f, words) {
			t.Errorf("file name %s: private word #%d", name, n)
		}
		b, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			continue // listed but deleted in the working tree
		}
		for i, line := range strings.Split(string(b), "\n") {
			where := fmt.Sprintf("%s:%d", name, i+1)
			for _, h := range genericHits(line) {
				t.Errorf("%s: %s", where, mask(h, words))
			}
			for _, n := range wordHits(line, words) {
				t.Errorf("%s: private word #%d", where, n)
			}
		}
	}
	t.Logf("%d files checked, %d private words", len(files), len(words))
}

// The rules themselves: what they must catch and what they must let through.
func TestRules(t *testing.T) {
	// built at run time, so this file does not trip its own check
	bad := []string{"/home/" + "alice/x", "bob" + "@" + "gmail.com", "Requested-By: " + "alice (1000)", "-home" + "-alice-Sites"}
	good := []string{"/home/user/.config", "info@poletto.es", "Maintainer: X <ubuntu-devel-discuss@lists.ubuntu.com>",
		"<hmh@debian.org>", "maintainer@example.org", "getty@tty1.service", "Requested-By: user (1000)", "github.com/polettoespana/hostprint"}
	for _, s := range bad {
		if len(genericHits(s)) == 0 {
			t.Errorf("not caught: %q", s)
		}
	}
	for _, s := range good {
		if h := genericHits(s); len(h) != 0 {
			t.Errorf("false hit on %q: %v", s, h)
		}
	}
	words := []string{"secretname"}
	if got := mask("a/SecretName-x/secretname.conf", words); strings.Contains(strings.ToLower(got), "secretname") {
		t.Errorf("mask leaks: %s", got)
	}
	if len(wordHits("x SECRETNAME y", words)) != 1 {
		t.Error("word not found case-insensitively")
	}
}
