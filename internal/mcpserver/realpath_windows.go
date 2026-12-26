package mcpserver

import (
	"os"

	"golang.org/x/sys/windows"
)

// realPath se ptá přímo systému: filepath.EvalSymlinks od Go 1.23 nerozbaluje spojení složek
// (junction), která umí vytvořit i běžný uživatel a vedla by ven z povolené složky.
func realPath(path string) (string, error) {
	fail := func(err error) (string, error) {
		return "", &os.PathError{Op: "realpath", Path: path, Err: err}
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return fail(err)
	}
	h, err := windows.CreateFile(name, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return fail(err)
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return fail(err)
		}
		if int(n) < len(buf) {
			return plainWindowsPath(windows.UTF16ToString(buf[:n])), nil
		}
		buf = make([]uint16, n+1)
	}
}
