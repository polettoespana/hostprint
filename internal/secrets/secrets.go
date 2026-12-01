// Package secrets decides whether a file may hold a secret, by its name and by
// its content. A file that matches gets no content hash in a snapshot.
package secrets

import (
	"path"
	"regexp"
	"strings"
)

// MaxScan is how many bytes of a file the content check reads.
const MaxScan = 64 * 1024

// basename globs
var names = []string{
	"*.pem", "*.key", "id_rsa*", "id_ed25519*", "id_ecdsa*", "id_dsa*",
	"token", "token.*", ".token*", "*-token*", "*_token*", "*tokens*", "*secret*", "*secrets*", ".env", ".env.*", "*credentials*",
	"ssh_host_*_key", "credstore*", "*.p12", "*.pfx", "*.keystore",
	"wp-config.php", "rclone.conf", ".netrc", ".pgpass",
}

// path globs, relative to the scanned root directory (e.g. /etc)
var paths = []string{
	"netplan/*.yaml",
	"NetworkManager/system-connections/*",
	"wpa_supplicant/*.conf",
	"ppp/*-secrets",
}

var contents = []*regexp.Regexp{
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
	regexp.MustCompile(`(?i)(password|passwd|psk|secret|token|api[_-]?key)["']?\s*[:=]`),
	regexp.MustCompile(`(?i)--[a-z0-9-]*(password|passwd|secret|token|api[_-]?key|auth[_-]?key)[ =]\S`), // command-line flag (ExecStart=… --token <value>)
	regexp.MustCompile(`[a-z][a-z0-9+.-]*://[^/\s:@]+:[^@\s/]+@`),                                       // credentials in a URL
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),                                                          // AWS access key
	regexp.MustCompile(`\b(gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{20,})`),                   // GitHub
	regexp.MustCompile(`\b[sr]k_live_[0-9A-Za-z]{20,}`),                                                 // Stripe
	regexp.MustCompile(`\bsbp_[0-9a-f]{40}\b`),                                                          // Supabase
}

// ByName reports why rel (relative to the scanned root) looks like a secret
// file by its name, or "" if it does not.
func ByName(rel string) string {
	base := path.Base(rel)
	for _, g := range names {
		if ok, _ := path.Match(g, strings.ToLower(base)); ok {
			return "name"
		}
	}
	for _, g := range paths {
		if ok, _ := path.Match(g, rel); ok {
			return "name"
		}
	}
	return ""
}

// ByContent reports whether b (at most MaxScan bytes are looked at) contains
// something that looks like a secret.
func ByContent(b []byte) bool {
	if len(b) > MaxScan {
		b = b[:MaxScan]
	}
	for _, re := range contents {
		if re.Match(b) {
			return true
		}
	}
	return false
}
