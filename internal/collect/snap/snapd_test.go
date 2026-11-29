package snap

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fake snapd: a JSON shaped like /v2/snaps, keeping only fields hostprint reads.
const fakeSnaps = `{"type":"sync","status-code":200,"result":[
 {"name":"example-browser","tracking-channel":"latest/stable","revision":"9263","mounted-from":"/var/lib/snapd/snaps/example-browser_9263.snap"},
 {"name":"example-tool","tracking-channel":"latest/beta","revision":"5","mounted-from":"/var/lib/snapd/snaps/example-tool_x1_5.snap"}
]}`

func serveUnix(t *testing.T, body string) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "hp-snapd") // short path: unix socket paths are limited to ~108 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/snaps" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(body))
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	return sock
}

func TestFromSnapd(t *testing.T) {
	sock := serveUnix(t, fakeSnaps)
	m, err := fromSnapd(sock, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if m["example-browser"].TrackingChannel != "latest/stable" || m["example-tool_x1"].TrackingChannel != "latest/beta" {
		t.Errorf("got %+v", m)
	}
	if _, err := fromSnapd(filepath.Join(t.TempDir(), "missing"), time.Second); err == nil {
		t.Error("a missing socket must be an error")
	}
}

// TestUnixOnly: the client reaches the socket whatever host the URL names, and
// never a TCP address.
func TestUnixOnly(t *testing.T) {
	sock := serveUnix(t, fakeSnaps)
	// a TCP listener that must never be reached
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	reached := make(chan bool, 1)
	go func() {
		if c, err := tcp.Accept(); err == nil {
			reached <- true
			c.Close()
		}
	}()
	resp, err := unixOnly(sock, 2*time.Second).Get("http://" + tcp.Addr().String() + "/v2/snaps")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	select {
	case <-reached:
		t.Fatal("the client connected over TCP")
	case <-time.After(200 * time.Millisecond):
	}
	if resp.StatusCode != 200 {
		t.Errorf("status %d: the request did not reach the unix socket", resp.StatusCode)
	}
}

func TestSnapdRunning(t *testing.T) {
	root := t.TempDir()
	if snapdRunning(root) {
		t.Error("no process: not running")
	}
	os.MkdirAll(filepath.Join(root, "proc/42"), 0o755)
	os.WriteFile(filepath.Join(root, "proc/42/comm"), []byte("snapd\n"), 0o644)
	if !snapdRunning(root) {
		t.Error("a snapd process: running")
	}
}
