package web

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// FolderPicker asks the user to choose the Library folder, usually with the
// native dialog. It returns "" and a nil error when the user cancels.
type FolderPicker interface {
	PickFolder(ctx context.Context) (string, error)
}

// FolderPickerFunc adapts a function to FolderPicker.
type FolderPickerFunc func(ctx context.Context) (string, error)

// PickFolder implements FolderPicker.
func (f FolderPickerFunc) PickFolder(ctx context.Context) (string, error) { return f(ctx) }

// FolderOpener gives read access to the folder at path.
type FolderOpener func(path string) (fs.FS, error)

var errNotAFolder = errors.New("não é uma pasta")

// OpenDir is the FolderOpener for the real disk. Every file is opened through
// an os.Root, so neither ".." nor a symlink can reach outside the folder.
func OpenDir(path string) (fs.FS, error) {
	info, err := os.Stat(path) //nolint:gosec // the user names their own Library folder on their own machine
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s: %w", path, errNotAFolder)
	}
	return rootFS(path), nil
}

// rootFS opens each file through a fresh os.Root on the folder. The root is
// closed straight away: an open file does not depend on it, and the app keeps
// no descriptor open between requests.
type rootFS string

func (dir rootFS) Open(name string) (fs.File, error) {
	root, err := os.OpenRoot(string(dir))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.FS().Open(name)
}
