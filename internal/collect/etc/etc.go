// Package etc is the /etc collector: it finds the files in /etc that differ
// from what the packages installed, using only dpkg's and ucf's own records,
// the install date and the file tree. It never runs a command.
package etc

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/polettoespana/hostprint/internal/dpkg"
	"github.com/polettoespana/hostprint/internal/item"
	"github.com/polettoespana/hostprint/internal/secrets"
)

// Name of the collector, used as item Source.
const Name = "etc"

// Boundary is the moment the install finished: changes are what came after.
type Boundary struct {
	Time   time.Time `json:"time"`
	Source string    `json:"source"` // "installer-logs" | "snapshot" | "flag" | "flag-day"
	Origin string    `json:"origin"` // where the date came from first (kept across snapshots)
}

// FindBoundary returns the latest mtime of the files under
// <root>/var/log/installer (directories are ignored: their mtime moves when
// a file is added or removed).
func FindBoundary(root string) (Boundary, error) {
	dir := filepath.Join(root, "var/log/installer")
	var latest time.Time
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == dir {
				return err
			}
			return nil // unreadable subdir: skip it
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err == nil && info.ModTime().After(latest) {
			latest = info.ModTime()
		}
		return nil
	})
	if err != nil {
		return Boundary{}, fmt.Errorf("install date not found in %s: %w (use --install-date)", dir, err)
	}
	if latest.IsZero() {
		return Boundary{}, fmt.Errorf("install date not found: %s is empty (use --install-date)", dir)
	}
	return Boundary{Time: latest, Source: "installer-logs", Origin: "installer-logs"}, nil
}

// Options for Collect.
type Options struct {
	Root     string   // "/" on a real machine; a temp tree in tests
	Boundary Boundary // required
}

// Result of a collection.
type Result struct {
	Available bool        `json:"available"`
	Error     string      `json:"error,omitempty"`
	Items     []item.Item `json:"-"`
}

// Collect scans <root>/etc.
func Collect(o Options) Result {
	root := o.Root
	if root == "" {
		root = "/"
	}
	if dpkg.Busy(root) {
		return Result{Error: "dpkg is busy (pending journal in /var/lib/dpkg/updates): run again when apt has finished"}
	}
	rec, err := dpkg.Read(root)
	if err != nil {
		return Result{Error: err.Error()}
	}
	b := o.Boundary.Time
	var items []item.Item

	// 1. conffiles (dpkg + ucf) that differ from their pristine md5
	for _, c := range rec.Conffiles {
		if !strings.HasPrefix(c.Path, "/etc/") {
			continue
		}
		if it, ok := checkConffile(root, c, b); ok {
			items = append(items, it)
		}
	}

	// 2. unowned regular files changed after the install
	etcDir := filepath.Join(root, "etc")
	rootInfo, err := os.Lstat(etcDir)
	if err != nil {
		return Result{Error: err.Error()}
	}
	rootDev := devOf(rootInfo)
	err = filepath.WalkDir(etcDir, func(p string, d fs.DirEntry, err error) error {
		abs := "/" + strings.TrimPrefix(filepath.ToSlash(mustRel(root, p)), "/")
		if err != nil {
			if p == etcDir {
				return err
			}
			if d != nil && d.IsDir() {
				items = append(items, unreadableDir(abs, err))
				return fs.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil // vanished while walking
		}
		if d.IsDir() {
			if p != etcDir && devOf(info) != rootDev {
				return fs.SkipDir // other filesystem
			}
			return nil
		}
		if !info.Mode().IsRegular() || rec.Owned[abs] { // symlinks are skipped (Q3)
			return nil
		}
		mt, ct := info.ModTime(), ctimeOf(info)
		if !mt.After(b) && !ct.After(b) {
			return nil
		}
		items = append(items, fileItem(p, abs, info))
		return nil
	})
	if err != nil {
		return Result{Error: err.Error()}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return Result{Available: true, Items: items}
}

func checkConffile(root string, c dpkg.Conffile, boundary time.Time) (item.Item, bool) {
	p := filepath.Join(root, c.Path)
	rel := strings.TrimPrefix(c.Path, "/etc/")
	it := item.Item{
		Kind: item.KindEtcConffile, ID: "etc:" + c.Path, Source: Name, WhenSource: "mtime",
		Meta: map[string]string{"manager": c.Manager},
	}
	if c.Package != "" {
		it.Meta["package"] = c.Package
	}
	info, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		if c.Removed {
			return it, false // package removed, its config file too: not a change
		}
		it.State, it.Class, it.Value = item.StateAbsent, item.ClassChanged, "absent"
		return it, true
	}
	if err != nil {
		return unreadableFile(it, nil, err), true
	}
	if !info.Mode().IsRegular() || c.MD5 == "" {
		return it, false
	}
	// Not touched since the install (ctime cannot be set by hand): even if it
	// differs from the package, it is not a change made on this machine — and
	// if it cannot be read there is nothing to report.
	untouched := !info.ModTime().After(boundary) && !ctimeOf(info).After(boundary)
	f, err := os.Open(p)
	if err != nil {
		if untouched {
			return it, false
		}
		it = unreadableFile(it, info, err)
		if why := secrets.ByName(rel); why != "" {
			it.Meta["secret"] = why
		}
		return it, true
	}
	defer f.Close()
	h5, h256 := md5.New(), sha256.New()
	head := &capped{max: secrets.MaxScan}
	if _, err := io.Copy(io.MultiWriter(h5, h256, head), f); err != nil {
		return unreadableFile(it, info, err), true
	}
	if hex.EncodeToString(h5.Sum(nil)) == c.MD5 { // md5 only compared in memory, never stored
		return it, false
	}
	fillMeta(it.Meta, info)
	it.State, it.When = item.StateModified, info.ModTime()
	it.Class = item.ClassChanged
	if untouched {
		it.Class, it.Reason = item.ClassGenerated, "install" // already different when the system was installed
	}
	it.Value = "sha256:" + hex.EncodeToString(h256.Sum(nil))
	if why := secretWhy(rel, head.buf); why != "" {
		it.Meta["secret"] = why
		it.Value = fingerprint(info)
	}
	return it, true
}

func fileItem(p, abs string, info fs.FileInfo) item.Item {
	rel := strings.TrimPrefix(abs, "/etc/")
	it := item.Item{
		Kind: item.KindEtcFile, ID: "etc:" + abs, State: item.StatePresent, Source: Name,
		When: info.ModTime(), WhenSource: "mtime", Meta: map[string]string{},
	}
	fillMeta(it.Meta, info)
	class, reason := Classify(rel)
	f, err := os.Open(p)
	if err != nil {
		it = unreadableFile(it, info, err)
		if class != "" { // a rule still says what it is (e.g. shadow, ufw user.rules)
			it.Class, it.Reason = class, reason
		}
		if why := secrets.ByName(rel); why != "" { // listed with ⚠ even if it cannot be read
			it.Meta["secret"] = why
		}
		return it
	}
	defer f.Close()
	h := sha256.New()
	head := &capped{max: secrets.MaxScan}
	if _, err := io.Copy(io.MultiWriter(h, head), f); err != nil {
		it = unreadableFile(it, info, err)
		if class != "" {
			it.Class, it.Reason = class, reason
		}
		if why := secrets.ByName(rel); why != "" {
			it.Meta["secret"] = why
		}
		return it
	}
	it.Class, it.Reason = item.ClassChanged, ""
	if class != "" {
		it.Class, it.Reason = class, reason
	}
	it.Value = "sha256:" + hex.EncodeToString(h.Sum(nil))
	if why := secretWhy(rel, head.buf); why != "" {
		it.Meta["secret"] = why
		it.Value = fingerprint(info)
	}
	return it
}

func secretWhy(rel string, head []byte) string {
	if why := secrets.ByName(rel); why != "" {
		return why
	}
	if secrets.ByContent(head) {
		return "content"
	}
	return ""
}

func unreadableFile(it item.Item, info fs.FileInfo, err error) item.Item {
	it.State, it.Class, it.Reason = item.StateUnreadable, item.ClassUnknown, ""
	if it.Meta == nil {
		it.Meta = map[string]string{}
	}
	it.Meta["error"] = errText(err)
	if info != nil {
		fillMeta(it.Meta, info)
		it.When, it.WhenSource = info.ModTime(), "mtime"
		it.Value = fingerprint(info)
	}
	return it
}

func unreadableDir(abs string, err error) item.Item {
	return item.Item{
		Kind: item.KindEtcDir, ID: "etc:" + abs, State: item.StateUnreadable, Class: item.ClassUnknown,
		Source: Name, Value: "unreadable", Meta: map[string]string{"error": errText(err)},
	}
}

func errText(err error) string {
	if errors.Is(err, fs.ErrPermission) {
		return "permission denied"
	}
	return err.Error()
}

// fingerprint is the compared Value for items whose content is not hashed.
func fingerprint(info fs.FileInfo) string {
	return fmt.Sprintf("meta:%d:%d:%d:%o", info.Size(), info.ModTime().UnixNano(), ctimeOf(info).UnixNano(), info.Mode().Perm())
}

func fillMeta(m map[string]string, info fs.FileInfo) {
	m["mode"] = fmt.Sprintf("%04o", info.Mode().Perm())
	m["size"] = fmt.Sprint(info.Size())
	m["ctime"] = ctimeOf(info).UTC().Format(time.RFC3339)
	if uid, gid, ok := ownerOf(info); ok {
		m["uid"], m["gid"] = fmt.Sprint(uid), fmt.Sprint(gid)
	}
}

func mustRel(root, p string) string {
	r, err := filepath.Rel(root, p)
	if err != nil {
		return p
	}
	return r
}

// capped keeps the first max bytes written to it.
type capped struct {
	max int
	buf []byte
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - len(c.buf); room > 0 {
		if len(p) < room {
			room = len(p)
		}
		c.buf = append(c.buf, p[:room]...)
	}
	return len(p), nil
}
