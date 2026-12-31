package audit

import (
	"errors"
	"io/fs"
	"os"
	"time"
)

// Prune deletes month files whose next month starts at or before now-days.
// days <= 0 uses DefaultRetentionDays. Other files are left in place.
func (l *Log) Prune(now time.Time, days int) error {
	cutoff := now.AddDate(0, 0, -NormalizeRetention(days))
	l.mu.Lock()
	defer l.mu.Unlock()

	root, err := l.pruneRoot()
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !validMonth(entry.Name()) {
			continue
		}
		year, month := monthOf(entry.Name())
		next := time.Date(year, time.Month(month)+1, 1, 0, 0, 0, 0, now.Location())
		if next.After(cutoff) {
			continue
		}
		if err := root.Remove(entry.Name()); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// Never prune through a symlink. Pin the checked directory for both listing
// and deletion, even if its path is replaced in between.
func (l *Log) pruneRoot() (*os.Root, error) {
	before, err := os.Lstat(l.dir)
	if err != nil {
		return nil, err
	}
	if !before.IsDir() {
		return nil, errors.New("expected a regular audit directory")
	}
	root, err := os.OpenRoot(l.dir)
	if err != nil {
		return nil, err
	}
	current, err := root.Stat(".")
	if err != nil {
		root.Close()
		return nil, err
	}
	if !os.SameFile(before, current) {
		root.Close()
		return nil, errors.New("audit directory changed while opening")
	}
	return root, nil
}
