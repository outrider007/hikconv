package mcpserver

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/outrider007/hikconv/internal/lang"
)

const onWindows = runtime.GOOS == "windows"

var errNoDirs = lang.NewError("nejsou nastavené žádné povolené složky, takže server nesmí nic číst ani zapisovat. "+
	"V Claude Desktop je uživatel vybere v nastavení rozšíření (nebo tam zapne Všechny složky), jinak se píšou na konec příkazu: hikconv mcp SLOŽKA",
	"no allowed folders are set, so the server must not read or write anything. "+
		"In Claude Desktop the user picks them in the settings of the extension (or turns on All folders there), otherwise they go at the end of the command: hikconv mcp FOLDER")

// cleanDirs převede nastavené složky na absolutní cesty.
func cleanDirs(dirs []string) ([]string, error) {
	var out []string
	for _, d := range dirs {
		// Claude Desktop předá nevyplněné nastavení jako nerozvinutý text ${user_config...}.
		if strings.TrimSpace(d) == "" || strings.HasPrefix(d, "${") {
			continue
		}
		abs, err := filepath.Abs(d)
		if err != nil {
			return nil, fmt.Errorf(lang.T("neplatná povolená složka %q: %w", "invalid allowed folder %q: %w"), d, err)
		}
		out = append(out, abs)
	}
	return out, nil
}

// allowed jsou povolené složky v podobě, jak je zadal uživatel, i po rozbalení odkazů.
type allowed struct {
	given []string
	real  []string
	all   bool // uživatel povolil všechny složky, na Windows kromě síťových
}

// openAllowed vyhodnocuje složky při každém volání, aby šlo připojit disk až po startu serveru.
func openAllowed(dirs []string, all bool) (allowed, error) {
	if len(dirs) == 0 && !all {
		return allowed{}, errNoDirs
	}
	a := allowed{given: dirs, all: all}
	for _, d := range dirs {
		if info, err := os.Stat(d); err != nil || !info.IsDir() {
			continue
		}
		if real, err := realPath(d); err == nil {
			a.real = append(a.real, real)
		}
	}
	if len(a.real) == 0 && !all {
		return a, fmt.Errorf(lang.T("žádná z povolených složek není dostupná: %s", "none of the allowed folders is available: %s"), strings.Join(dirs, ", "))
	}
	return a, nil
}

// existing vrátí skutečnou cestu k existujícímu souboru nebo složce, pokud leží v povolených složkách.
func (a allowed) existing(path string) (string, error) {
	clean, err := a.precheck(path)
	if err != nil {
		return "", err
	}
	return a.finish(path, clean, "")
}

// target je jako existing, ale konec cesty ještě nemusí existovat.
func (a allowed) target(path string) (string, error) {
	clean, err := a.precheck(path)
	if err != nil {
		return "", err
	}
	rest := ""
	for {
		// Lstat, aby odkaz vedoucí do prázdna neprošel jako „ještě neexistuje“.
		if _, err := os.Lstat(clean); !errors.Is(err, fs.ErrNotExist) || filepath.Dir(clean) == clean {
			break
		}
		rest = filepath.Join(filepath.Base(clean), rest)
		clean = filepath.Dir(clean)
	}
	return a.finish(path, clean, rest)
}

// precheck posuzuje jen text cesty. Na cizí cestu se nesmí ani sáhnout: samotné otevření
// \\cizi-server\x by na Windows odeslalo přihlašovací údaje.
func (a allowed) precheck(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf(lang.T("cesta %q není úplná; zadej ji celou i s diskem nebo kořenem", "the path %q is not complete; give the whole path with the drive or the root"), path)
	}
	clean := filepath.Clean(path)
	if onWindows && oddWindowsPath(clean) {
		return "", fmt.Errorf(lang.T("cesta %q má nepovolený tvar", "the path %q has a form that is not allowed"), path)
	}
	if !withinAny(a.given, clean) && !withinAny(a.real, clean) && !a.free(clean) {
		return "", a.outside(path)
	}
	return clean, nil
}

func (a allowed) finish(path, clean, rest string) (string, error) {
	real, err := realPath(clean)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf(lang.T("cesta %q neexistuje", "the path %q does not exist"), path)
	}
	if err != nil {
		return "", fmt.Errorf(lang.T("cestu %q nejde ověřit: %w", "the path %q cannot be verified: %w"), path, err)
	}
	if !withinAny(a.real, real) && !a.free(real) {
		return "", a.outside(path)
	}
	return filepath.Join(real, rest), nil
}

// free říká, zda je cesta povolená i mimo vybrané složky.
func (a allowed) free(path string) bool { return a.all && !(onWindows && networkPath(path)) }

func (a allowed) outside(path string) error {
	if a.all {
		return fmt.Errorf(lang.T("cesta %q vede na síťové úložiště; to musí uživatel přidat mezi povolené složky, přepínač Všechny složky platí jen pro disky počítače",
			"the path %q leads to a network storage; the user has to add it to the allowed folders, the switch All folders covers only the drives of the computer"), path)
	}
	return fmt.Errorf(lang.T("cesta %q je mimo povolené složky (%s)", "the path %q is outside the allowed folders (%s)"), path, strings.Join(a.given, ", "))
}

func withinAny(dirs []string, path string) bool {
	for _, d := range dirs {
		if within(d, path, onWindows) {
			return true
		}
	}
	return false
}

// within porovnává dvě úplné, už vyčištěné cesty.
func within(dir, path string, windows bool) bool {
	sep := "/"
	if windows {
		sep = `\`
		dir, path = strings.ToLower(plainWindowsPath(dir)), strings.ToLower(plainWindowsPath(path))
	}
	for _, part := range strings.Split(path, sep) {
		if part == ".." {
			return false
		}
	}
	dir = strings.TrimRight(dir, sep)
	return path == dir || strings.HasPrefix(path, dir+sep)
}

// plainWindowsPath odstraní předponu \\?\, se kterou vrací cesty jádro Windows.
func plainWindowsPath(p string) string {
	p = strings.ReplaceAll(p, "/", `\`)
	if rest, ok := strings.CutPrefix(p, `\\?\UNC\`); ok {
		return `\\` + rest
	}
	return strings.TrimPrefix(p, `\\?\`)
}

// networkPath pozná síťovou cestu \\server\složka ve všech tvarech zápisu.
func networkPath(p string) bool { return strings.HasPrefix(plainWindowsPath(p), `\\`) }

// oddWindowsPath pozná tvary, které si Windows vyloží jinak, než jak vypadají: zařízení (\\.\, \\?\),
// skryté proudy (soubor:proud) a tečky nebo mezery na konci názvu, které systém tiše zahodí.
func oddWindowsPath(p string) bool {
	p = strings.ReplaceAll(p, "/", `\`)
	if strings.HasPrefix(p, `\\.\`) || strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `\??\`) {
		return true
	}
	if i := strings.LastIndex(p, ":"); i >= 0 && i != 1 {
		return true
	}
	for _, part := range strings.Split(p, `\`) {
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return true
		}
	}
	return false
}
