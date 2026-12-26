//go:build !windows

package mcpserver

import (
	"errors"
	"os"
	"syscall"
)

// lockFile zamkne soubor do jeho zavření. Hodnota taken říká, že ho drží někdo jiný.
func lockFile(f *os.File) (taken bool, err error) {
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	}
	return false, err
}
