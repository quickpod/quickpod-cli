package app

import (
	"errors"
	"os"
)

// ErrNoLocalFiles is what a flag that names a file answers in the console
// build: a browser tab has no file system to read from.
var ErrNoLocalFiles = errors.New("the console terminal has no files to read: give the values as flags, or use the installed CLI")

// ReadLocalFile is os.ReadFile for the files named by flags.
func ReadLocalFile(path string) ([]byte, error) {
	if BrowserBuild {
		return nil, ErrNoLocalFiles
	}
	return os.ReadFile(path)
}
