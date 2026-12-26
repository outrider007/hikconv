package main

import (
	"bytes"
	"context"
	"flag"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/outrider007/hikconv/internal/lang"
)

// Testy porovnávají česká znění hlášení, na jazyku počítače nesmí záležet.
func TestMain(m *testing.M) {
	lang.SetCzech(true)
	os.Exit(m.Run())
}

func TestParseKey(t *testing.T) {
	for in, want := range map[string]string{
		"SIFROVACI_KLIC=abc123":                      "abc123",
		"# x\r\nJINE=1\r\nSIFROVACI_KLIC = a=b \r\n": "a=b",
		"export SIFROVACI_KLIC=\"a b\"":              "a b",
		"SIFROVACI_KLIC='x'\n":                       "x",
		"SIFROVACI_KLIC=\"":                          "\"",
		"JINE=1":                                     "",
		"":                                           "",
	} {
		if got := parseKey(in); got != want {
			t.Errorf("parseKey(%q) = %q, chci %q", in, got, want)
		}
	}
}

func TestDecodeTextWindows(t *testing.T) {
	utf16le := []byte{0xFF, 0xFE}
	for _, c := range "SIFROVACI_KLIC=abc\r\n" {
		utf16le = append(utf16le, byte(c), 0)
	}
	utf16be := bytes.Clone(utf16le)
	for i := 0; i < len(utf16be); i += 2 {
		utf16be[i], utf16be[i+1] = utf16be[i+1], utf16be[i]
	}
	for _, in := range [][]byte{utf16le, utf16be, []byte("\xEF\xBB\xBFSIFROVACI_KLIC=abc\r\n")} {
		if got := parseKey(decodeText(in)); got != "abc" {
			t.Errorf("klíč = %q", got)
		}
	}
}

func TestLoadKeyPriority(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write(".env", "SIFROVACI_KLIC=zde")
	other := write("jiny.env", "SIFROVACI_KLIC=jiny")
	empty := write("prazdny.env", "X=1")

	t.Setenv(keyName, "${user_config.key}")
	if k, err := loadKey("", io.Discard); k != "zde" || err != nil {
		t.Errorf("nevyplněné nastavení: %q, %v", k, err)
	}
	t.Setenv(keyName, " prostredi\r\n")
	if k, _ := loadKey("", io.Discard); k != "prostredi" {
		t.Errorf("proměnná: %q", k)
	}
	if k, _ := loadKey(other, io.Discard); k != "jiny" {
		t.Errorf("--env: %q", k)
	}
	if _, err := loadKey(empty, io.Discard); err == nil {
		t.Error("prázdný --env má být chyba")
	}
	if _, err := loadKey(filepath.Join(dir, "neni"), io.Discard); err == nil {
		t.Error("chybějící --env má být chyba")
	}
}

// Složka .env bývá prostředí Pythonu, s klíčem nesouvisí.
func TestLoadKeySkipsUnreadable(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv(keyName, "")
	if err := os.Mkdir(".env", 0o700); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	next := filepath.Join(filepath.Dir(exe), ".env") // dočasná složka s programem testu
	if err := os.WriteFile(next, []byte("SIFROVACI_KLIC=vedle"), 0o600); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { os.Remove(next) })
	var notes bytes.Buffer
	if k, err := loadKey("", &notes); k != "vedle" || err != nil || !strings.Contains(notes.String(), ".env") {
		t.Errorf("klíč %q, %v, poznámka %q", k, err, notes.String())
	}
	if _, err := loadKey(".env", io.Discard); err == nil {
		t.Error("výslovně zadaná složka má být chyba")
	}
}

func TestParseMixed(t *testing.T) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	plus := fs.Bool("plus", false, "")
	crf := fs.Int("crf", 0, "")
	paths, err := parseMixed(fs, []string{"a", "--plus", "b", "--crf", "30", "--", "-c", "--plus=false"})
	if err != nil || !*plus || *crf != 30 || !slices.Equal(paths, []string{"a", "b", "-c", "--plus=false"}) {
		t.Errorf("paths=%q plus=%v crf=%d err=%v", paths, *plus, *crf, err)
	}
}

func TestCLIUsageErrors(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, args := range [][]string{
		{}, {"--neznama", "x"}, {"--lossy", "blbost", "."}, {"--crf", "99", "."}, {"--crf", "0", "."},
		{"--audio", "mp3", "."}, {"--tz", "Mars/Base", "."}, {"neexistuje.mp4"},
	} {
		var out, errOut bytes.Buffer
		if code := runCLI(context.Background(), args, &out, &errOut); code != 2 || errOut.Len() == 0 {
			t.Errorf("%q: kód %d, stderr %q", args, code, errOut.String())
		}
	}
}

func TestCLIEmptyFolderJSON(t *testing.T) {
	t.Chdir(t.TempDir())
	var out, errOut bytes.Buffer
	if code := runCLI(context.Background(), []string{".", "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("kód %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), `"results": []`) {
		t.Errorf("JSON: %s", out.String())
	}
}

// cancelOn zruší převod, jakmile se na výstupu objeví daný text.
type cancelOn struct {
	bytes.Buffer
	text   string
	cancel context.CancelFunc
}

func (c *cancelOn) Write(p []byte) (int, error) {
	if strings.Contains(string(p), c.text) {
		c.cancel()
	}
	return c.Buffer.Write(p)
}

func TestCLICancelledReportsRest(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, name := range []string{"a.mp4", "b.mp4", "c.mp4"} {
		if err := os.WriteFile(name, []byte("IMKH...."), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	errOut := &cancelOn{text: "[1/3]", cancel: cancel}
	var out bytes.Buffer
	if code := runCLI(ctx, []string{".", "--json"}, &out, errOut); code != 1 {
		t.Errorf("kód %d", code)
	}
	if n := strings.Count(out.String(), "převod byl přerušen"); n != 2 {
		t.Errorf("nezpracované soubory: %d, JSON: %s", n, out.String())
	}

	// Přerušené hledání.
	out.Reset()
	if code := runCLI(ctx, []string{".", "--json"}, &out, errOut); code != 1 || !strings.Contains(out.String(), "hledání bylo přerušeno") {
		t.Errorf("kód %d, JSON: %s", code, out.String())
	}
	if strings.Contains(errOut.String(), "Nenašel jsem") {
		t.Errorf("stderr: %s", errOut.String())
	}
}

func TestCLISameOutputRefused(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	for _, d := range []string{"a", "b"} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "x.mp4"), []byte("IMKH...."), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out, errOut bytes.Buffer
	code := runCLI(context.Background(), []string{"--force", "-o", "out", "a", "b"}, &out, &errOut)
	if code != 2 || !strings.Contains(errOut.String(), "stejného souboru") {
		t.Errorf("kód %d: %s", code, errOut.String())
	}
}

func TestEnglish(t *testing.T) {
	lang.SetCzech(false)
	defer lang.SetCzech(true)
	other := filepath.Join(t.TempDir(), "x.mp4")
	if err := os.WriteFile(other, []byte("nic"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--help"}, "Usage:"},
		{[]string{t.TempDir()}, "No Hikvision recordings"},
		{[]string{other}, "Error: " + other + ": the file is not a Hikvision recording"},
		{[]string{"x", "--lossy", "nic"}, `Error: invalid options: unknown compression level "nic"`},
	} {
		var out bytes.Buffer
		runCLI(t.Context(), c.args, &out, &out)
		if !strings.Contains(out.String(), c.want) {
			t.Errorf("%q: %s", c.args, out.String())
		}
	}
	if got := formatSize(1_500_000); got != "1.5 MB" {
		t.Error(got)
	}
}

func TestFixArgs(t *testing.T) {
	for _, c := range []struct{ in, want []string }{
		{[]string{"a.mp4", "-o", `D:\s mezerou"`}, []string{"a.mp4", "-o", `D:\s mezerou\`}},
		{[]string{`D:"`}, []string{`D:\`}},
		{[]string{`D:\Kamery\`, "--plus"}, []string{`D:\Kamery\`, "--plus"}},
		{[]string{"-o", `D:\s mezerou" D:\a.mp4 --plus`}, nil},
	} {
		got, err := fixArgs(c.in, true)
		if !slices.Equal(got, c.want) || (err != nil) != (c.want == nil) {
			t.Errorf("%q: %q, %v", c.in, got, err)
		}
	}
	if got, err := fixArgs([]string{`a"b"`}, false); err != nil || got[0] != `a"b"` {
		t.Errorf("mimo Windows se uvozovky nemění: %q, %v", got, err)
	}
}
