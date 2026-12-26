package convert

import (
	"os/exec"
	"syscall"
)

const exeSuffix = ".exe"

const createNoWindow = 0x08000000

// hideWindow zabrání tomu, aby se při spuštění z programu bez konzole objevilo okno.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

// renameNoReplace přejmenuje soubor, a pokud cíl existuje, vrátí chybu fs.ErrExist.
func renameNoReplace(from, to string) error {
	f, err := syscall.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	t, err := syscall.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return syscall.MoveFile(f, t) // na rozdíl od os.Rename nepřepisuje
}
