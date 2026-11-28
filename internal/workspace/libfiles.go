package workspace

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"

	"github.com/us0p/alexandria-app/internal/noteedit"
)

// ErrFileChanged is returned when a Library file is no longer the version a
// write was computed against.
var ErrFileChanged = errors.New("workspace: the file changed since it was read")

// readNote reads a file of the Library. Every access goes through an
// os.Root, so neither ".." nor a symlink reaches outside the folder.
func (w *Workspace) readNote(rel string) ([]byte, error) {
	root, err := os.OpenRoot(w.root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return root.ReadFile(rel)
}

// writeNote replaces a file of the Library with data, atomically: data goes
// to a hidden temporary file in the same folder, which takes the file's
// permissions and then is renamed over it. The file must still have the
// hash expect, checked just before the rename; otherwise nothing is written
// and the error wraps ErrFileChanged. A symlink is never replaced.
func (w *Workspace) writeNote(rel string, data []byte, expect string) (err error) {
	root, err := os.OpenRoot(w.root)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	info, err := root.Lstat(rel)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s: %w", rel, errNotRegular)
	}
	mode := info.Mode().Perm()
	if err := checkHash(root, rel, expect); err != nil {
		return err
	}

	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmp := path.Join(path.Dir(rel), "."+path.Base(rel)+".alexandria-"+hex.EncodeToString(suffix[:])+".tmp")
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return fmt.Errorf("write %s: %w", rel, err)
	}
	defer func() {
		if err != nil {
			_ = root.Remove(tmp)
		}
	}()
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("write %s: %w", rel, err)
	}
	// The umask may have narrowed the mode the file was created with.
	if err = root.Chmod(tmp, mode); err != nil {
		return fmt.Errorf("write %s: %w", rel, err)
	}
	if err = checkHash(root, rel, expect); err != nil {
		return err
	}
	if err = root.Rename(tmp, rel); err != nil {
		return fmt.Errorf("write %s: %w", rel, err)
	}
	return nil
}

var errNotRegular = errors.New("não é um arquivo comum")

func checkHash(root *os.Root, rel, expect string) error {
	cur, err := root.ReadFile(rel)
	if err != nil {
		return err
	}
	if noteedit.Hash(cur) != expect {
		return fmt.Errorf("%s: %w", rel, ErrFileChanged)
	}
	return nil
}

// isMissing reports whether err means the file is not there.
func isMissing(err error) bool { return errors.Is(err, fs.ErrNotExist) }
