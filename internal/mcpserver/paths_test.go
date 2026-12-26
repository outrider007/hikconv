package mcpserver

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWithin(t *testing.T) {
	for _, c := range []struct {
		dir, path string
		windows   bool
		want      bool
	}{
		{`/a/foo`, `/a/foo`, false, true},
		{`/a/foo`, `/a/foo/x.mp4`, false, true},
		{`/a/foo/`, `/a/foo/x.mp4`, false, true},
		{`/a/foo`, `/a/foobar/x.mp4`, false, false},
		{`/a/foo`, `/a/FOO/x.mp4`, false, false},
		{`/a/foo`, `/a/foo/../x.mp4`, false, false},
		{`/`, `/etc`, false, true},

		{`C:\foo`, `c:\FOO\x.mp4`, true, true},
		{`C:\foo`, `C:/foo/x.mp4`, true, true},
		{`C:\foo\`, `C:\foo`, true, true},
		{`C:\foo`, `C:\foobar`, true, false},
		{`C:\foo`, `C:\foo\..\bar`, true, false},
		{`C:\foo`, `D:\foo\x`, true, false},
		{`C:\`, `C:\x`, true, true},
		{`C:\foo`, `\\?\C:\foo\x`, true, true},
		{`\\nas\kamery`, `\\NAS\Kamery\x.mp4`, true, true},
		{`\\nas\kamery`, `\\?\UNC\nas\kamery\x.mp4`, true, true},
		{`\\nas\kamery`, `\\nas\kamery2\x.mp4`, true, false},
		{`C:\foo`, `\\nas\C:\foo\x`, true, false},
	} {
		if got := within(c.dir, c.path, c.windows); got != c.want {
			t.Errorf("within(%q, %q, windows=%v) = %v", c.dir, c.path, c.windows, got)
		}
	}
}

func TestOddWindowsPath(t *testing.T) {
	for p, want := range map[string]bool{
		`C:\foo\x.mp4`:             false,
		`\\nas\kamery\x.mp4`:       false,
		`C:\foo\x.mp4:proud`:       true,
		`\\nas\kamery\x.mp4:proud`: true,
		`\\?\C:\foo`:               true,
		`\\.\PhysicalDrive0`:       true,
		`C:\foo.\x`:                true,
		`C:\foo\.. \x`:             true,
	} {
		if got := oddWindowsPath(p); got != want {
			t.Errorf("oddWindowsPath(%q) = %v", p, got)
		}
	}
}

func TestAllowedPaths(t *testing.T) {
	base := t.TempDir()
	in, sibling := filepath.Join(base, "foo"), filepath.Join(base, "foobar")
	mkdir(t, in, sibling, filepath.Join(in, "sub"))
	write(t, filepath.Join(in, "a.mp4"), filepath.Join(sibling, "b.mp4"))
	link := func(target, name string) {
		if err := os.Symlink(target, filepath.Join(in, name)); err != nil {
			t.Skip("symlinky tu nejdou vytvořit:", err)
		}
	}
	link(sibling, "ven")
	link(filepath.Join(sibling, "b.mp4"), "ven.mp4")
	link(filepath.Join(sibling, "nove.mp4"), "prazdno.mp4")
	link(filepath.Join(in, "sub"), "dovnitr")
	if err := os.Symlink(in, filepath.Join(base, "alias")); err != nil {
		t.Fatal(err)
	}

	a, err := openAllowed([]string{in, filepath.Join(base, "neni")}, false)
	if err != nil {
		t.Fatal(err)
	}
	sep := string(filepath.Separator)
	for _, c := range []struct {
		path             string
		existing, target bool
	}{
		{in, true, true},
		{in + "/a.mp4", true, true},
		{in + "/dovnitr", true, true},
		{in + "/nove/hloub", false, true},
		{in + "/dovnitr/nove", false, true},
		{in + sep + ".." + sep + "foobar" + sep + "b.mp4", false, false},
		{sibling + "/b.mp4", false, false},
		{base, false, false},
		{in + "/ven/b.mp4", false, false},
		{in + "/ven/nove", false, false},
		{in + "/ven.mp4", false, false},
		{in + "/prazdno.mp4", false, false},
		{in + "/a.mp4/pod", false, false},
		{"a.mp4", false, false},
		{"", false, false},
	} {
		if _, err := a.existing(c.path); (err == nil) != c.existing {
			t.Errorf("existing(%q): %v", c.path, err)
		}
		if _, err := a.target(c.path); (err == nil) != c.target {
			t.Errorf("target(%q): %v", c.path, err)
		}
	}
	if got, err := a.target(in + "/dovnitr/nove"); err != nil || !strings.HasSuffix(got, filepath.Join("sub", "nove")) {
		t.Errorf("target přes odkaz = %q, %v", got, err)
	}

	alias, err := openAllowed([]string{filepath.Join(base, "alias")}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(base, "alias", "a.mp4"), filepath.Join(in, "a.mp4")} {
		if _, err := alias.existing(p); err != nil {
			t.Errorf("povolená složka zadaná odkazem: %v", err)
		}
	}
}

func TestOpenAllowedErrors(t *testing.T) {
	dirs, err := cleanDirs([]string{"", " ", "${user_config.slozky}"})
	if err != nil || len(dirs) != 0 {
		t.Errorf("cleanDirs = %q, %v", dirs, err)
	}
	if _, err := openAllowed(dirs, false); err != errNoDirs {
		t.Errorf("prázdné složky: %v", err)
	}
	if _, err := openAllowed([]string{filepath.Join(t.TempDir(), "neni")}, false); err == nil {
		t.Error("samé nedostupné složky mají být chyba")
	}
	if runtime.GOOS != "windows" {
		if dirs, _ := cleanDirs([]string{"."}); !filepath.IsAbs(dirs[0]) {
			t.Errorf("relativní složka zůstala: %q", dirs)
		}
	}
}

func mkdir(t *testing.T, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func write(t *testing.T, files ...string) {
	t.Helper()
	for _, f := range files {
		if err := os.WriteFile(f, []byte("IMKH"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAllFolders(t *testing.T) {
	base := realDir(t)
	picked, other := filepath.Join(base, "vybrana"), filepath.Join(base, "jina")
	mkdir(t, picked, other)
	write(t, filepath.Join(other, "a.mp4"))
	for _, dirs := range [][]string{nil, {picked}, {filepath.Join(base, "neni")}} {
		a, err := openAllowed(dirs, true)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := a.existing(filepath.Join(other, "a.mp4")); err != nil || got != filepath.Join(other, "a.mp4") {
			t.Errorf("%q, %v", got, err)
		}
		if got, err := a.target(filepath.Join(other, "nova", "b.mp4")); err != nil || got != filepath.Join(other, "nova", "b.mp4") {
			t.Errorf("%q, %v", got, err)
		}
		if _, err := a.existing("a.mp4"); err == nil {
			t.Error("neúplná cesta prošla")
		}
	}
}

func TestNetworkPath(t *testing.T) {
	for p, want := range map[string]bool{
		`\\nas\kamery`: true, `//nas/kamery`: true, `\\?\UNC\nas\kamery`: true, `\/nas\kamery`: true,
		`C:\kamery`: false, `\\?\C:\kamery`: false, `C:/kamery`: false,
	} {
		if got := networkPath(p); got != want {
			t.Errorf("networkPath(%q) = %v", p, got)
		}
	}
}
