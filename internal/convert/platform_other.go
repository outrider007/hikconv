//go:build !windows

package convert

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
)

const exeSuffix = ""

func hideWindow(*exec.Cmd) {}

// renameNoReplace přejmenuje soubor, a pokud cíl existuje, vrátí chybu fs.ErrExist.
func renameNoReplace(from, to string) error {
	err := os.Link(from, to) // na rozdíl od os.Rename nepřepisuje
	if err == nil {
		return os.Remove(from)
	}
	if errors.Is(err, fs.ErrExist) {
		return err
	}
	// Disk bez pevných odkazů (exFAT, některé síťové disky): název se nejdřív
	// zabere prázdným souborem a ten se pak nahradí.
	f, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o666)
	if err != nil {
		return err
	}
	f.Close()
	if err := os.Rename(from, to); err != nil {
		os.Remove(to)
		return err
	}
	return nil
}
