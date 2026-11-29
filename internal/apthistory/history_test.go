package apthistory

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func parseFile(t *testing.T, path string) []Tx {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	txs, err := Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	return txs
}

func find(t *testing.T, txs []Tx, start string) Tx {
	t.Helper()
	want, _ := time.Parse("2006-01-02 15:04:05", start)
	for _, tx := range txs {
		if tx.Start.Equal(want) {
			return tx
		}
	}
	t.Fatalf("no transaction at %s", start)
	return Tx{}
}

// testdata/fixtures/apt/history.log: invented packages in the real format,
// one transaction per case the parser has to handle.
func TestParseFixture(t *testing.T) {
	txs := parseFile(t, "../../testdata/fixtures/apt/history.log")
	if len(txs) != 10 {
		t.Fatalf("want 10 transactions, got %d", len(txs))
	}
	// the image build has a ~100 KB Install line (scanner buffer)
	big := find(t, txs, "2026-01-10 05:00:00")
	if len(big.Install) < 1000 {
		t.Errorf("long line not parsed: %d installs", len(big.Install))
	}

	// already-installed packages only appear in the command arguments
	gh := find(t, txs, "2026-01-12 12:00:00")
	if gh.Tool != "apt" || gh.Sub != "install" || strings.Join(gh.Args, " ") != "example-cli curl unzip build-essential" || !gh.InstallType() {
		t.Errorf("gh tx: %+v", gh)
	}

	// installer transaction: options with = and no separate values
	inst := find(t, txs, "2026-01-12 10:00:00")
	if inst.Tool != "apt-get" || inst.Sub != "install" || len(inst.Args) != 4 || len(inst.Remove) != 2 {
		t.Errorf("installer tx: tool=%s sub=%s args=%v remove=%v", inst.Tool, inst.Sub, inst.Args, inst.Remove)
	}

	// config-only purge: empty version
	cfg := find(t, txs, "2026-01-19 20:00:00")
	empty := 0
	for _, p := range cfg.Purge {
		if p.Version == "" {
			empty++
		}
	}
	if empty == 0 || !cfg.RemoveType() {
		t.Errorf("config purge not seen: %d empty, sub %s", empty, cfg.Sub)
	}

	// automatic flag and versions with upgrades "(old, new)"
	for _, p := range big.Install[:20] {
		if p.Version == "" || p.Arch == "" {
			t.Errorf("bad pkg %+v", p)
		}
	}
	fu := find(t, txs, "2026-01-13 20:00:00")
	if !fu.UpgradeType() || len(fu.Upgrade) == 0 || strings.Contains(fu.Upgrade[0].Version, ",") {
		t.Errorf("full-upgrade: %+v", fu.Upgrade[:1])
	}

	// GNOME tools
	pk := find(t, txs, "2026-01-12 17:00:00")
	if pk.Tool != "packagekit" || pk.Sub != "install-packages" || !pk.InstallType() {
		t.Errorf("packagekit: %s %s", pk.Tool, pk.Sub)
	}
	ad := find(t, txs, "2026-01-12 13:00:00")
	if ad.Tool != "aptdaemon" || ad.Sub != "commit-packages" || len(ad.Remove) != 5 || ad.RemoveType() {
		t.Errorf("aptdaemon: %s %s %d", ad.Tool, ad.Sub, len(ad.Remove))
	}

	// local .deb
	chrome := find(t, txs, "2026-01-12 21:00:00")
	if len(chrome.Files) != 1 || len(chrome.Args) != 0 {
		t.Errorf("chrome .deb: files=%v args=%v", chrome.Files, chrome.Args)
	}

	// globs in a purge
	tb := find(t, txs, "2026-01-20 09:00:00")
	if strings.Join(tb.Args, " ") != "example-mail example-mail-locale-*" || len(tb.Purge) != 3 {
		t.Errorf("glob purge args %v", tb.Args)
	}
	if uu := find(t, txs, "2026-01-14 06:30:00"); uu.Tool != "unattended-upgrade" || !uu.UpgradeType() {
		t.Errorf("unattended-upgrade: %s %s", uu.Tool, uu.Sub)
	}
	for _, tx := range txs {
		if !tx.HasEnd {
			t.Errorf("tx %s without End-Date", tx.Start)
		}
	}
}

func TestParsePkgs(t *testing.T) {
	got := ParsePkgs("a:amd64 (1.0), b:all (1:2.0-1, 1:2.1-1), c:i386 (3, automatic), d:amd64 ()")
	if len(got) != 4 {
		t.Fatalf("%+v", got)
	}
	if got[1].Version != "1:2.1-1" || got[1].Arch != "all" || !got[2].Auto || got[2].Version != "3" || got[3].Version != "" {
		t.Errorf("%+v", got)
	}
}

func TestSplitCommand(t *testing.T) {
	cases := []struct{ cmd, tool, sub, args, files string }{
		{"apt install -y gh curl", "apt", "install", "gh curl", ""},
		{"apt-get -o Dpkg::Options::=--force-confold -t noble-backports install foo/noble bar=1.2 baz-", "apt-get", "install", "foo/noble bar=1.2 baz-", ""},
		{"apt install ./example.deb", "apt", "install", "", "./example.deb"},
		{"/usr/bin/apt-get install -y /tmp/dl/x_1.deb", "apt-get", "install", "", "/tmp/dl/x_1.deb"},
		{"aptdaemon role='role-commit-packages' sender=':1.131'", "aptdaemon", "commit-packages", "", ""},
		{"packagekit role='remove-packages'", "packagekit", "remove-packages", "", ""},
		{"/usr/bin/unattended-upgrade", "unattended-upgrade", "upgrade", "", ""},
	}
	for _, c := range cases {
		tool, sub, args, files := SplitCommand(c.cmd)
		if tool != c.tool || sub != c.sub || strings.Join(args, " ") != c.args || strings.Join(files, " ") != c.files {
			t.Errorf("%q → %s %s %v %v", c.cmd, tool, sub, args, files)
		}
	}
	tx := Tx{Sub: "install", Args: []string{"foo/noble", "bar=1.2", "baz-", "qux+"}}
	plain, minus := tx.Names()
	if strings.Join(plain, " ") != "foo bar qux" || strings.Join(minus, " ") != "baz" {
		t.Errorf("names %v %v", plain, minus)
	}
}

func TestMatchArg(t *testing.T) {
	cases := []struct {
		arg, name, arch string
		want            bool
	}{
		{"thunderbird-locale-*", "thunderbird-locale-it", "amd64", true},
		{"thunderbird", "thunderbird-locale-it", "amd64", false},
		{"libc6:i386", "libc6", "i386", true},
		{"libc6:i386", "libc6", "amd64", false},
		{"?name(foo)", "foo", "amd64", false},
		{"~nfoo", "foo", "amd64", false},
		{"[bad", "x", "amd64", false},
	}
	for _, c := range cases {
		if got := MatchArg(c.arg, c.name, c.arch); got != c.want {
			t.Errorf("MatchArg(%q,%q,%q)=%v", c.arg, c.name, c.arch, got)
		}
	}
}

func TestReadRootWithGzRotation(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "var/log/apt")
	os.MkdirAll(dir, 0o755)
	old := "Start-Date: 2026-01-01  10:00:00\nCommandline: apt install a\nInstall: a:amd64 (1)\nEnd-Date: 2026-01-01  10:00:01\n"
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	gz.Write([]byte(old))
	gz.Close()
	os.WriteFile(filepath.Join(dir, "history.log.1.gz"), buf.Bytes(), 0o644)
	os.WriteFile(filepath.Join(dir, "history.log"), []byte("Start-Date: 2026-02-01  10:00:00\nCommandline: apt install b\nInstall: b:amd64 (1)\n"), 0o644)
	txs, err := ReadRoot(root)
	if err != nil || len(txs) != 2 || txs[0].Args[0] != "a" || txs[1].HasEnd {
		t.Fatalf("%v %+v", err, txs)
	}
	os.WriteFile(filepath.Join(dir, "history.log.3.gz"), []byte("not gzip"), 0o644)
	txs2, skipped, err := ReadRootSkipping(root)
	if err != nil || len(txs2) != 2 || len(skipped) != 1 {
		t.Fatalf("corrupt rotated file must be skipped: %v %d %v", err, len(txs2), skipped)
	}
	if txs, err := ReadRoot(t.TempDir()); err != nil || len(txs) != 0 {
		t.Fatalf("missing log must be empty, got %v %v", txs, err)
	}
}
