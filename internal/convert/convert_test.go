package convert

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // Windows nemá databázi časových zón

	"github.com/outrider007/hikconv/internal/hik"
	"github.com/outrider007/hikconv/internal/lang"
)

// Testy porovnávají česká znění hlášení, na jazyku počítače nesmí záležet.
func TestMain(m *testing.M) {
	lang.SetCzech(true)
	os.Exit(m.Run())
}

const testName = "NVR_Kamera_NVR_20260110101500_20260110101505_1.mp4"

func prague(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Prague")
	if err != nil {
		t.Skip("chybí databáze časových zón")
	}
	return loc
}

func TestRecordedAt(t *testing.T) {
	loc := prague(t)
	tests := []struct {
		name      string
		want      string // prázdné = bez data
		ambiguous bool
	}{
		{"NVR_Kamera_NVR_20260110101500_20260110101505_1.mp4", "2026-01-10T10:15:00+01:00", false},
		{"NVR_Kamera_NVR_20260701101500_20260701101505_1.mp4", "2026-07-01T10:15:00+02:00", false},
		{"20260701101500_20260701101505.mp4", "2026-07-01T10:15:00+02:00", false},
		{"cam_20260329015959_20260329030010_1.mp4", "2026-03-29T01:59:59+01:00", false},
		{"cam_20260329030000_20260329030010_1.mp4", "2026-03-29T03:00:00+02:00", false},
		{"cam_20260329023000_20260329023010_1.mp4", "2026-03-29T03:30:00+02:00", false}, // neexistující čas
		{"cam_20261025015959_20261025020010_1.mp4", "2026-10-25T01:59:59+02:00", false},
		{"cam_20261025023000_20261025023010_1.mp4", "2026-10-25T02:30:00+02:00", true},
		{"cam_20261025030000_20261025030010_1.mp4", "2026-10-25T03:00:00+01:00", false},
		{"cam_20261310101500_20261310101505_1.mp4", "", false},
		{"cam_20260110101500_20260110109905_1.mp4", "", false},
		{"cam_19700101000024_19700101000029_1.mp4", "", false},
		{"cam_20260110101500.mp4", "", false},
		{"cam_120260110101500_20260110101505_1.mp4", "", false},
		{"dovolena.mp4", "", false},
	}
	for _, tt := range tests {
		// Datum ve jménu složky se nesmí použít.
		got, ambiguous, ok := recordedAt(filepath.Join("x_20200101000000_20200101000000_1", tt.name), loc)
		text := ""
		if ok {
			text = got.Format(time.RFC3339)
		}
		if text != tt.want || ambiguous != tt.ambiguous {
			t.Errorf("%s: %q nejednoznačné=%v, čekal jsem %q %v", tt.name, text, ambiguous, tt.want, tt.ambiguous)
		}
	}
}

func TestCameraName(t *testing.T) {
	const times = "20260110101500_20260110101505_1.mp4"
	for _, c := range []struct{ name, option, want string }{
		{"NVR_Dvůr_NVR_" + times, "", "Dvůr"},
		{"NVR_Dvůr_2_NVR_" + times, "", "Dvůr_2"},
		{"Muj_NVR_Zadní vchod_Muj_NVR_" + times, "", "Zadní vchod"},
		{"NVR_NVR_NVR_" + times, "", "NVR"},
		{"NVR_Dvůr_" + times, "", "NVR_Dvůr"},
		{"Dvůr_" + times, "", "Dvůr"},
		{"Dvůr_20260110_" + times, "", "Dvůr"},
		{"20260110_" + times, "", ""},
		{times, "", ""},
		{"_" + times, "", ""},
		{"dovolena.mp4", "", ""},
		{"20260110_" + times, " Garáž\n", "Garáž"},
		{"NVR_Dvůr_NVR_" + times, "Garáž", "Garáž"},
		{"NVR_Dvůr_NVR_" + times, "  ", "Dvůr"},
	} {
		if got := (Options{Camera: c.option}).camera(filepath.Join("NVR_Jina_NVR_"+times, c.name)); got != c.want {
			t.Errorf("%s, %q: %q, čekal jsem %q", c.name, c.option, got, c.want)
		}
	}
}

func TestCheckTail(t *testing.T) {
	const (
		plain  = "NVR_Kamera_NVR_20260110101500_20260110102000_1.mp4" // 5 minut
		spring = "cam_20260329013000_20260329033000_1.mp4"            // na hodinách 2 h, ve skutečnosti 1 h
		autumn = "cam_20261025013000_20261025033000_1.mp4"            // na hodinách 2 h, ve skutečnosti 3 h
		either = "cam_20261025013000_20261025023000_1.mp4"            // 1 h, nebo 2 h
	)
	loc := prague(t)
	for _, c := range []struct {
		name    string
		covered float64
		want    tail
	}{
		{plain, 299.2, tail{}},
		{plain, 298.5, tail{}},
		{plain, 310, tail{}},
		{plain, 290, tail{named: 300, missing: true}},
		{"video.mp4", 1, tail{}},
		{spring, 3600, tail{}},
		{spring, 1800, tail{named: 3600, missing: true}},
		{autumn, 3 * 3600, tail{}},
		{autumn, 2 * 3600, tail{named: 3 * 3600, missing: true}},
		{either, 2 * 3600, tail{}},
		{either, 3600, tail{named: 2 * 3600, unsure: true}},
		{either, 5400, tail{named: 2 * 3600, missing: true}},
		{either, 1800, tail{named: 3600, missing: true}},
	} {
		if got := checkTail(c.name, c.covered, loc); got != c.want {
			t.Errorf("%s, %v s: %+v, čekal jsem %+v", c.name, c.covered, got, c.want)
		}
	}
}

func TestValidate(t *testing.T) {
	good := []Options{{}, {Lossy: LossyStrong}, {CRF: 1}, {CRF: 51, Plus: true}, {Plus: true}, {Audio: AudioAAC}, {Audio: AudioNone}}
	for _, o := range good {
		if err := o.Validate(); err != nil {
			t.Errorf("%+v: %v", o, err)
		}
	}
	for _, o := range []Options{{Lossy: "max"}, {CRF: -1}, {CRF: 52}, {Audio: "mp3"}} {
		o.Key = "tajne"
		err := o.Validate()
		if !errors.Is(err, ErrBadOptions) || strings.Contains(err.Error(), "tajne") {
			t.Errorf("%+v: %v", o, err)
		}
	}
}

func TestOutputPath(t *testing.T) {
	in := filepath.Join("a", "x.y.mp4")
	tests := []struct {
		opts Options
		want string
	}{
		{Options{}, "x.y_h265.mp4"},
		{Options{Lossy: LossyLight}, "x.y_h265_crf26.mp4"},
		{Options{Lossy: LossyMedium}, "x.y_h265_crf28.mp4"},
		{Options{Lossy: LossyStrong}, "x.y_h265_crf32.mp4"},
		{Options{Lossy: LossyStrong, CRF: 24}, "x.y_h265_crf24.mp4"},
		{Options{Plus: true}, "x.y_h265plus_crf28.mp4"},
		{Options{Plus: true, CRF: 30}, "x.y_h265plus_crf30.mp4"},
		{Options{VCA: true}, "x.y_h265_vca_crf26.mp4"},
		{Options{VCA: true, Plus: true}, "x.y_h265plus_vca_crf28.mp4"},
		{Options{VCA: true, Lossy: LossyStrong}, "x.y_h265_vca_crf32.mp4"},
	}
	for _, tt := range tests {
		if got := OutputPath(in, tt.opts); got != filepath.Join("a", tt.want) {
			t.Errorf("%+v: %s", tt.opts, got)
		}
		tt.opts.OutputDir = "b"
		if got := OutputPath(in, tt.opts); got != filepath.Join("b", tt.want) {
			t.Errorf("%+v: %s", tt.opts, got)
		}
	}
}

func write(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o666); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFindRecordings(t *testing.T) {
	dir := t.TempDir()
	b := write(t, filepath.Join(dir, "b.mp4"), "IMKH....")
	a := write(t, filepath.Join(dir, "sub", "sub", "a.mp4"), "IMKH....")
	own := write(t, filepath.Join(dir, "b_h265.mp4"), "\x00\x00\x00\x1cftypisom")
	write(t, filepath.Join(dir, "b_h265.abcd.part.mp4"), "")
	write(t, filepath.Join(dir, "poznamky.txt"), "text")
	want := []string{b, a}

	got, err := FindRecordings(t.Context(), []string{dir, b, filepath.Join(dir, "sub", "..", "b.mp4")})
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("%v %v, čekal jsem %v", got, err, want)
	}
	if got, err := FindRecordings(t.Context(), []string{t.TempDir()}); err != nil || len(got) != 0 {
		t.Errorf("prázdná složka: %v %v", got, err)
	}
	if _, err := FindRecordings(t.Context(), []string{dir, own}); !errors.Is(err, hik.ErrNotHikvision) {
		t.Errorf("výslovně zadaný jiný soubor: %v", err)
	}
	if _, err := FindRecordings(t.Context(), []string{filepath.Join(dir, "neni")}); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("chybějící soubor: %v", err)
	}

	locked := write(t, filepath.Join(dir, "zamceno.mp4"), "IMKH....")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	if f, err := os.Open(locked); err == nil {
		f.Close() // root přečte všechno
	} else {
		got, err := FindRecordings(t.Context(), []string{dir})
		u, ok := errors.AsType[*UnreadableError](err)
		if !ok || !slices.Equal(u.Paths, []string{locked}) || !slices.Equal(got, want) {
			t.Errorf("nečitelný soubor: %v %v", got, err)
		}
	}
	os.Remove(locked)

	link := filepath.Join(t.TempDir(), "odkaz")
	if err := os.Symlink(dir, link); err != nil {
		t.Skip("symlinky nejdou vytvořit")
	}
	if got, err := FindRecordings(t.Context(), []string{link}); err != nil || len(got) != 2 {
		t.Errorf("složka přes symlink: %v %v", got, err)
	}
}

// Jedna nečitelná podsložka nebo soubor nesmí zastavit hledání ani zmizet beze slova.
func TestFindRecordingsKeepsGoing(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("chyby čtení jde vyvolat jen na Linuxu")
	}
	dir := t.TempDir()
	good := write(t, filepath.Join(dir, "a.mp4"), "IMKH....")
	latin := write(t, filepath.Join(dir, "z\xe1znam", "b.mp4"), "IMKH....") // název v Latin-2
	broken := filepath.Join(dir, "vadny.mp4")
	if err := os.Symlink("/proc/self/mem", broken); err != nil { // otevřít jde, čtení od začátku selže
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "neni"), filepath.Join(dir, "nikam.mp4")); err != nil {
		t.Fatal(err)
	}
	unreadable := []string{broken}
	locked := filepath.Join(dir, "zamceno")
	if err := os.Mkdir(locked, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadDir(locked); err != nil { // root přečte všechno
		unreadable = append(unreadable, locked)
	}
	got, err := FindRecordings(t.Context(), []string{dir})
	u, ok := errors.AsType[*UnreadableError](err)
	if !ok || !slices.Equal(u.Paths, unreadable) || !slices.Equal(got, []string{good, latin}) {
		t.Errorf("%q, %v", got, err)
	}
	if _, err := FindRecordings(t.Context(), []string{broken}); err == nil || errors.Is(err, hik.ErrNotHikvision) {
		t.Errorf("výslovně zadaný nečitelný soubor: %v", err)
	}
	if err := checkOutput(good, broken, true); err == nil || errors.Is(err, ErrProtected) {
		t.Errorf("nečitelný výstup nejde ověřit: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := FindRecordings(ctx, []string{dir}); !errors.Is(err, context.Canceled) || got != nil {
		t.Errorf("zrušené hledání: %q, %v", got, err)
	}
}

func TestCheckOutput(t *testing.T) {
	dir := t.TempDir()
	in := write(t, filepath.Join(dir, "in.mp4"), "IMKH....")
	other := write(t, filepath.Join(dir, "jina.mp4"), "IMKH....")
	old := write(t, filepath.Join(dir, "old.mp4"), "starý výstup")
	check := func(name, out string, force bool, want error) {
		t.Helper()
		if err := checkOutput(in, out, force); !errors.Is(err, want) {
			t.Errorf("%s force=%v: %v, čekal jsem %v", name, force, err, want)
		}
	}
	check("nový", filepath.Join(dir, "new.mp4"), false, nil)
	check("starý výstup", old, false, ErrOutputExists)
	check("starý výstup", old, true, nil)

	paths := map[string]string{
		"vstup":            in,
		"jiný zápis":       filepath.Join(dir, "x") + "/../in.mp4",
		"jiná nahrávka":    other,
		"symlink":          filepath.Join(dir, "sym.mp4"),
		"pevný odkaz":      filepath.Join(dir, "hard.mp4"),
		"složka symlinkem": filepath.Join(dir, "slozka", "in.mp4"),
	}
	os.Mkdir(filepath.Join(dir, "x"), 0o777)
	if os.Symlink(in, paths["symlink"]) != nil || os.Symlink(dir, filepath.Join(dir, "slozka")) != nil {
		delete(paths, "symlink")
		delete(paths, "složka symlinkem")
	}
	if os.Link(in, paths["pevný odkaz"]) != nil {
		delete(paths, "pevný odkaz")
	}
	for name, out := range paths {
		check(name, out, false, ErrProtected)
		check(name, out, true, ErrProtected)
	}
}

func TestPublishRace(t *testing.T) {
	dir := t.TempDir()
	in := write(t, filepath.Join(dir, "in.mp4"), "IMKH....")
	out := filepath.Join(dir, "out.mp4")

	// Víc převodů skončí naráz: uspět smí jediný a jeho výstup musí zůstat.
	const n = 20
	errs := make(chan error, n)
	start := make(chan struct{})
	for range n {
		tmp, err := createTemp(out)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			<-start
			errs <- publish(t.Context(), in, tmp, out, false)
		}()
	}
	close(start)
	ok := 0
	for range n {
		if err := <-errs; err == nil {
			ok++
		} else if !errors.Is(err, ErrOutputExists) {
			t.Error(err)
		}
	}
	if ok != 1 {
		t.Errorf("uspělo %d převodů", ok)
	}

	// Samotné přejmenování nesmí přepsat ani bez předchozí kontroly.
	write(t, out, "původní")
	if err := renameNoReplace(write(t, filepath.Join(dir, "tmp"), "nový"), out); !errors.Is(err, os.ErrExist) {
		t.Errorf("renameNoReplace: %v", err)
	}
	if b, _ := os.ReadFile(out); string(b) != "původní" {
		t.Errorf("přepsáno: %q", b)
	}
	if err := publish(t.Context(), in, filepath.Join(dir, "tmp"), out, true); err != nil {
		t.Error(err)
	}
	if b, _ := os.ReadFile(out); string(b) != "nový" {
		t.Errorf("force nepřepsal: %q", b)
	}
}

func box(kind string, body ...[]byte) []byte {
	b := bytes.Join(body, nil)
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(b)+8)), append([]byte(kind), b...)...)
}

func TestSetMP4Times(t *testing.T) {
	v0 := append([]byte{0, 0, 0, 7}, make([]byte, 12)...)
	v1 := append([]byte{1, 0, 0, 7}, make([]byte, 20)...)
	data := slices.Concat(box("ftyp", []byte("isom")),
		box("moov", box("mvhd", v0), box("trak", box("tkhd", v1), box("mdia", box("mdhd", v0)))),
		box("mdat", []byte("mvhd")))
	path := write(t, filepath.Join(t.TempDir(), "x.mp4"), string(data))
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	at := time.Date(2026, 11, 1, 11, 46, 24, 0, time.UTC)
	if err := setMP4Times(f, at); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	const seconds = 2082844800 // rozdíl mezi roky 1904 a 1970
	n0 := binary.BigEndian.AppendUint32(nil, uint32(at.Unix()+seconds))
	n1 := binary.BigEndian.AppendUint64(nil, uint64(at.Unix()+seconds))
	if len(got) != len(data) || bytes.Count(got, append(n0, n0...)) != 2 || bytes.Count(got, append(n1, n1...)) != 1 {
		t.Errorf("% x", got)
	}
	for _, bad := range []string{"", "\x00\x00\x00\x04moov", "\x00\x00\xff\x00moov"} {
		os.WriteFile(path, []byte(bad), 0o666)
		if setMP4Times(f, at) == nil {
			t.Errorf("%q prošlo", bad)
		}
	}
}

func TestProbeCheck(t *testing.T) {
	stats := hik.Stats{Codec: hik.H265, Frames: 100, Duration: 5, AudioPackets: 9}
	fromH264 := stats
	fromH264.Codec = hik.H264
	avc := strings.NewReplacer("hevc", "h264", "hvc1", "avc1")
	const video = `{"codec_type":"video","codec_name":"hevc","codec_tag_string":"hvc1","nb_frames":"100","duration":"5.05"}`
	const flac = `{"codec_type":"audio","codec_name":"flac","nb_frames":"9","duration":"5"}`
	tests := []struct {
		streams string
		opts    Options
		stats   hik.Stats
		ok      bool
	}{
		{video + "," + flac, Options{}, stats, true},
		{video, Options{Audio: AudioNone}, stats, true},
		{video, Options{}, hik.Stats{Codec: hik.H265, Frames: 100, Duration: 5}, true},
		{video, Options{}, stats, false},
		{video + "," + flac, Options{Audio: AudioNone}, stats, false},
		{video + "," + flac, Options{Audio: AudioAAC}, stats, false},
		{video + "," + video + "," + flac, Options{}, stats, false},
		{video + "," + flac + `,{"codec_type":"data"}`, Options{}, stats, false},
		{flac, Options{}, stats, false},
		{strings.Replace(video, "100", "99", 1) + "," + flac, Options{}, stats, false},
		{strings.Replace(video, "hvc1", "hev1", 1) + "," + flac, Options{}, stats, false},
		{strings.Replace(video, "5.05", "6.5", 1) + "," + flac, Options{}, stats, false},
		{avc.Replace(video) + "," + flac, Options{}, fromH264, true},
		{avc.Replace(video) + "," + flac, Options{}, stats, false},
		{video + "," + flac, Options{}, fromH264, false},
		{video + "," + flac, Options{Lossy: LossyLight}, fromH264, true},
	}
	for i, tt := range tests {
		_, _, err := parseProbe([]byte(`{"streams":[`+tt.streams+`]}`), tt.opts, tt.stats)
		if (err == nil) != tt.ok || err != nil && !errors.Is(err, ErrVerify) {
			t.Errorf("%d: %v", i, err)
		}
	}
}

// fakeTools nahradí ffmpeg skriptem, ať jde zkoušet chybové stavy.
func fakeTools(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("skript pro sh")
	}
	dir := t.TempDir()
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o777); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func fakeDecrypt(t *testing.T, f func(ctx context.Context, w io.Writer) error) {
	t.Helper()
	old := decrypt
	t.Cleanup(func() { decrypt = old })
	decrypt = func(ctx context.Context, _ io.Reader, w io.Writer, _ hik.Options) (hik.Stats, error) {
		return hik.Stats{Frames: 1}, f(ctx, w)
	}
}

func endless(_ context.Context, w io.Writer) error {
	for {
		if _, err := w.Write(make([]byte, 1<<16)); err != nil {
			return err
		}
	}
}

// convertFails spustí převod, který nesmí uspět, zůstat viset ani po sobě nic nechat.
func convertFails(t *testing.T, ctx context.Context) error {
	t.Helper()
	dir := t.TempDir()
	in := write(t, filepath.Join(dir, testName), "IMKH....")
	done := make(chan error, 1)
	go func() {
		_, err := Convert(ctx, in, Options{Key: "tajne"}, func(Progress) {})
		done <- err
	}()
	var err error
	select {
	case err = <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("převod zůstal viset")
	}
	if err == nil {
		t.Fatal("převod měl selhat")
	}
	if strings.Contains(err.Error(), "tajne") {
		t.Error("chyba obsahuje klíč")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("ve složce zůstaly soubory navíc: %v", entries)
	}
	return err
}

func TestDecryptErrorWins(t *testing.T) {
	// ffmpeg navíc sám skončí chybou, jako to dělá u useknutého vstupu.
	fakeTools(t, "cat >/dev/null; echo rozbity vstup >&2; exit 1")
	for _, partial := range []bool{false, true} {
		fakeDecrypt(t, func(_ context.Context, w io.Writer) error {
			if partial {
				w.Write(make([]byte, 1000))
			}
			return hik.ErrWrongKey
		})
		if err := convertFails(t, t.Context()); !errors.Is(err, hik.ErrWrongKey) {
			t.Error(err)
		}
	}
}

func TestFFmpegEndsEarly(t *testing.T) {
	for _, exit := range []string{"exit 1", "exit 0"} {
		fakeTools(t, "echo neznamy kodek >&2; "+exit)
		fakeDecrypt(t, endless)
		if err := convertFails(t, t.Context()); !strings.Contains(err.Error(), "neznamy kodek") {
			t.Errorf("%s: %v", exit, err)
		}
	}
	// Dešifrování, které zrovna nezapisuje, se musí dozvědět o konci přes ctx.
	fakeTools(t, "echo neznamy kodek >&2; exit 1")
	fakeDecrypt(t, func(ctx context.Context, _ io.Writer) error { <-ctx.Done(); return ctx.Err() })
	if err := convertFails(t, t.Context()); !strings.Contains(err.Error(), "neznamy kodek") {
		t.Error(err)
	}
}

func TestCancel(t *testing.T) {
	fakeTools(t, "exec sleep 60") // nečte vstup, takže dešifrování stojí na zápisu
	fakeDecrypt(t, endless)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if err := convertFails(t, ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
}

func TestVerifyFailureLeavesNothing(t *testing.T) {
	fakeTools(t, "cat >/dev/null; echo '{}'")
	fakeDecrypt(t, func(context.Context, io.Writer) error { return nil })
	if err := convertFails(t, t.Context()); !errors.Is(err, ErrVerify) {
		t.Error(err)
	}
}

func TestMissingFFmpeg(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if err := convertFails(t, t.Context()); !errors.Is(err, ErrFFmpegMissing) {
		t.Error(err)
	}
}

func TestKeyNotInArgsOrEnv(t *testing.T) {
	t.Setenv("SIFROVACI_KLIC", "tajne")
	cmd := command(t.Context(), "ffmpeg", encodeArgs("out.mp4", Options{Key: "tajne", Plus: true}, hik.H265, time.Now(), "Dvůr", nil)...)
	if strings.Contains(strings.Join(append(cmd.Args, cmd.Env...), " "), "tajne") {
		t.Error("klíč unikl do procesu ffmpeg")
	}
}

// Když hotový soubor nejde přesunout na místo, nesmí se zahodit.
func TestUnsavableResultIsKept(t *testing.T) {
	files, key := samples(t)
	dir := t.TempDir()
	opts := Options{Key: key, OutputDir: dir, Force: true}
	if err := os.MkdirAll(filepath.Join(OutputPath(files[0], opts), "obsazeno"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := Convert(t.Context(), files[0], opts, nil)
	kept, _ := filepath.Glob(filepath.Join(dir, "*.part.mp4"))
	if err == nil || len(kept) != 1 || !strings.Contains(err.Error(), kept[0]) {
		t.Errorf("err = %v, zůstalo %q", err, kept)
	}
}

func TestFraction(t *testing.T) {
	for _, c := range []struct {
		read               float64
		decrypted, encoded int64
		want               float64
	}{
		{0, 0, 0, 0}, {1, 76, 0, 0}, {1, 76, 38, 0.5}, {0.5, 200, 100, 0.25}, {1, 76, 76, 0.99}, {1, 76, 80, 0.99},
	} {
		if got := fraction(c.read, c.decrypted, c.encoded); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

// Po neúspěchu nezůstanou nové složky, starší a neprázdné ano.
func TestFailureRemovesNewFolders(t *testing.T) {
	fakeTools(t, "cat >/dev/null; exit 1")
	fakeDecrypt(t, func(context.Context, io.Writer) error { return hik.ErrWrongKey })
	dir := t.TempDir()
	in := write(t, filepath.Join(dir, testName), "IMKH....")
	if _, err := Convert(t.Context(), in, Options{OutputDir: filepath.Join(dir, "a", "b")}, nil); err == nil {
		t.Fatal("převod měl selhat")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("zůstalo %v", entries)
	}
	old := filepath.Join(dir, "stara")
	if err := os.Mkdir(old, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := Convert(t.Context(), in, Options{OutputDir: old}, nil); err == nil {
		t.Fatal("převod měl selhat")
	}
	if _, err := os.Stat(old); err != nil {
		t.Error("zmizela složka, kterou převod nevytvořil")
	}
}
