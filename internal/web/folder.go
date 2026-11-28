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

// OpenDir is the FolderOpener for the real disk.
func OpenDir(path string) (fs.FS, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s: %w", path, errNotAFolder)
	}
	return os.DirFS(path), nil
}
