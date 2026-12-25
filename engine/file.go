package engine

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// errUnread is that of a file that is there and could not be read: it is
// not written, not to lose what it has.
var errUnread = errors.New("not written: the file could not be read")

// writeFile writes data to path through a temporary file, so that a crash
// leaves the old one. A symbolic link stays: its file is written.
func writeFile(path string, data []byte) error {
	path = linkedFile(path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// linkedFile is the file that path, a symbolic link, is of (which may not
// be there yet), or path.
func linkedFile(path string) string {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p
	}
	target, err := os.Readlink(path)
	if err != nil {
		return path
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	return target
}

// statFile is the file of path. unread: it may be there, but its
// directory cannot be read.
func statFile(path string) (st fs.FileInfo, unread bool, err error) {
	st, err = os.Stat(path)
	return st, err != nil && !errors.Is(err, fs.ErrNotExist), err
}
