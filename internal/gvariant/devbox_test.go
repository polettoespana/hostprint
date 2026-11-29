//go:build devbox

// Checks the decoder and printer against `dconf dump /` on the development machine's real database
// (private, local-only data, see devboxtest: it holds personal values):
//
//	HOSTPRINT_DEVBOX_DATA=/abs/path go test -tags devbox -run Devbox -v ./internal/gvariant/
package gvariant

import (
	"bufio"
	"github.com/polettoespana/hostprint/internal/devboxtest"
	"os"
	"strings"
	"testing"

	"github.com/polettoespana/hostprint/internal/gvdb"
)

// dconfDir is the folder of the real dconf captures (private, local only).
func dconfDir(t testing.TB) string { return devboxtest.Path(t, "dconf") + "/" }

// readDump parses `dconf dump /` output into path → printed value.
func readDump(t *testing.T) map[string]string {
	f, err := os.Open(dconfDir(t) + "dump.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := map[string]string{}
	dir := ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		l := sc.Text()
		switch {
		case l == "":
		case strings.HasPrefix(l, "[") && strings.HasSuffix(l, "]"):
			dir = "/" + strings.Trim(l[1:len(l)-1], "/") + "/"
			if dir == "//" {
				dir = "/"
			}
		default:
			k, v, ok := strings.Cut(l, "=")
			if !ok {
				t.Fatalf("bad dump line %q", l)
			}
			out[dir+k] = v
		}
	}
	return out
}

func TestDevboxUserDBMatchesDconfDump(t *testing.T) {
	b, err := os.ReadFile(dconfDir(t) + "user")
	if err != nil {
		t.Fatal(err)
	}
	tb, err := gvdb.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	want := readDump(t)
	n := 0
	for _, e := range tb.Entries {
		if e.Type != gvdb.TypeValue {
			continue
		}
		n++
		v, err := DecodeVariant(e.Value)
		if err != nil {
			t.Errorf("%s: %v", e.Name, err)
			continue
		}
		if re := EncodeVariant(v); string(re) != string(e.Value) {
			t.Errorf("%s: re-encoding differs from the database bytes", e.Name)
		}
		got := Print(v)
		if w, ok := want[e.Name]; !ok {
			t.Errorf("%s: not in dconf dump", e.Name)
		} else if got != w {
			t.Errorf("%s:\n got  %s\n want %s", e.Name, got, w)
		}
		delete(want, e.Name)
	}
	for k := range want {
		t.Errorf("%s: in dconf dump, not decoded", k)
	}
	t.Logf("%d keys compared", n)
}
