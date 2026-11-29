// Package item defines what every collector returns: one Item per thing that
// differs from the machine's defaults.
package item

import "time"

// Kinds.
const (
	KindEtcFile     = "etc-file"     // unowned file in /etc
	KindEtcConffile = "etc-conffile" // dpkg conffile or ucf-managed file
	KindEtcDir      = "etc-dir"      // directory that could not be read
)

// States.
const (
	StatePresent    = "present"
	StateModified   = "modified"
	StateAbsent     = "absent"
	StateUnreadable = "unreadable"
)

// Classes.
const (
	ClassChanged   = "changed"   // changed by the user by hand
	ClassTool      = "tool"      // state written by a tool the user ran (ufw, cups, pam…)
	ClassGenerated = "generated" // written by the system; Reason says by what
	ClassUnknown   = "unknown"   // could not be read, so it cannot be judged
)

// Item is one difference from the defaults.
type Item struct {
	Kind       string            `json:"kind"`
	ID         string            `json:"id"` // canonical and stable across runs, e.g. "etc:/etc/hosts"
	State      string            `json:"state"`
	Class      string            `json:"class"`
	Reason     string            `json:"reason,omitempty"` // for generated: snapd, system-db, first-boot, package-script, backup, install
	Value      string            `json:"value"`            // compared by diff: sha256:<hex> or meta:<fingerprint>
	Meta       map[string]string `json:"meta,omitempty"`   // never compared by diff
	When       time.Time         `json:"when"`
	WhenSource string            `json:"when_source"`
	Source     string            `json:"source"` // collector name
}

// Path returns the filesystem path part of an "etc:" style ID.
func (it Item) Path() string {
	for i := 0; i < len(it.ID); i++ {
		if it.ID[i] == ':' {
			return it.ID[i+1:]
		}
	}
	return it.ID
}
