package mcpserver

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// lockFile zamkne soubor do jeho zavření. Hodnota taken říká, že ho drží někdo jiný.
func lockFile(f *os.File) (taken bool, err error) {
	err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, new(windows.Overlapped))
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return true, nil
	}
	return false, err
}
