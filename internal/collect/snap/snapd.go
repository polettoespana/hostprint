package snap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// apiSnap holds the fields hostprint reads from snapd's /v2/snaps.
type apiSnap struct {
	Name            string `json:"name"`
	TrackingChannel string `json:"tracking-channel"`
	Revision        string `json:"revision"`
	MountedFrom     string `json:"mounted-from"` // /var/lib/snapd/snaps/<instance>_<rev>.snap
}

// instance is the snap's instance name (foo or foo_x), from mounted-from when set.
func (s apiSnap) instance() string {
	if b := filepath.Base(s.MountedFrom); strings.HasSuffix(b, ".snap") {
		if i := strings.LastIndexByte(b, '_'); i > 0 {
			return b[:i]
		}
	}
	return s.Name
}

// snapdRunning reports whether a snapd process is running. hostprint asks snapd
// only then: its socket is socket-activated, and a request would start snapd,
// which may then go online for its own refreshes.
func snapdRunning(root string) bool {
	comms, _ := filepath.Glob(filepath.Join(root, "proc", "[0-9]*", "comm"))
	for _, c := range comms {
		if b, err := os.ReadFile(c); err == nil && strings.TrimSpace(string(b)) == "snapd" {
			return true
		}
	}
	return false
}

// unixOnly returns an HTTP client that can only reach the unix socket at sock:
// whatever host or port a request names, the connection goes to that local socket.
// This is not the network: snapd answers from the same machine.
func unixOnly(sock string, timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy: nil, // never a proxy from the environment
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", sock)
			},
		},
	}
}

// fromSnapd asks the local snapd for the installed snaps, by instance name.
func fromSnapd(sock string, timeout time.Duration) (map[string]apiSnap, error) {
	resp, err := unixOnly(sock, timeout).Get("http://snapd/v2/snaps")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("snapd answered %s", resp.Status)
	}
	var body struct {
		Result []apiSnap `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	if body.Result == nil {
		return nil, errors.New("snapd sent no list")
	}
	out := map[string]apiSnap{}
	for _, s := range body.Result {
		out[s.instance()] = s
	}
	return out, nil
}
