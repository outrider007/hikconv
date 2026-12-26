package convert

import (
	"bytes"
	"errors"
	"image/color"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/outrider007/hikconv/internal/hik"
)

func TestDrawShapes(t *testing.T) {
	img := drawShapes(400, 300, []hik.Shape{
		{Points: []hik.Point{{X: 0, Y: 0}, {X: 1, Y: 1}}},
		{Closed: true, Points: []hik.Point{{X: 0.5, Y: 0.1}, {X: 0.9, Y: 0.1}, {X: 0.9, Y: 0.4}}},
		{Points: []hik.Point{{X: 0.2, Y: 0.9}, {X: 0.2, Y: 0.9}}},
	})
	blue := color.NRGBA{B: 255, A: 255}
	for _, p := range [][2]int{{0, 0}, {399, 299}, {200, 150}, {280, 30}, {359, 80}, {280, 75}, {80, 269}} {
		if got := img.At(p[0], p[1]); got.(color.NRGBA).A < 100 {
			t.Errorf("%v: %v", p, got)
		}
	}
	if got := img.At(280, 30); got != blue {
		t.Errorf("střed čáry: %v", got)
	}
	for _, p := range [][2]int{{10, 100}, {320, 45}, {90, 269}, {280, 35}} {
		if got := img.At(p[0], p[1]).(color.NRGBA); got.A != 0 {
			t.Errorf("%v: %v", p, got)
		}
	}
}

func TestOverlayArgs(t *testing.T) {
	inputs, filter := (&vcaLines{images: []overlay{{"a.png", 0, 2.5}, {"b.png", 4, math.Inf(1)}}, width: 640, height: 480}).args()
	if !slices.Equal(inputs, []string{"-i", "file:a.png", "-i", "file:b.png"}) {
		t.Error(inputs)
	}
	for _, want := range []string{"[0:v:0]scale=640:480[m]", "[m][p0]overlay=", "gte(t-ld(0),0.000000)*lt(t-ld(0),2.500000)'", "[v0][p1]overlay=", "gte(t-ld(0),4.000000)'[v]"} {
		if !strings.Contains(filter, want) {
			t.Errorf("ve filtru chybí %s: %s", want, filter)
		}
	}
}

// lineBody je privátní paket s jednou vodorovnou čarou v dané výšce, nebo bez čar.
func lineBody(y float64) []byte {
	b := []byte{0, 3, 0x23, 0x25, 0, 2, 0, 0, 0, 0}
	if y < 0 {
		return append(b, 0, 0)
	}
	n := int(y * (1 << 15))
	return append(b, 1, 0, 0, 2<<3, 1, 0x80, 0, 0x80|byte(n>>8), byte(n), 0xFF, 0xFF, 0x80|byte(n>>8), byte(n), 0, 0, 0, 0, 0)
}

// withRules vloží před každý snímek nahrávky privátní paket.
func withRules(t *testing.T, path string, body func(i int) []byte) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pack := []byte{0, 0, 1, 0xBA}
	parts := bytes.Split(data, pack)
	out := parts[0]
	for i, part := range parts[1:] {
		out = slices.Concat(out, syntheticPES(0xBD, -1, body(i)), pack, part)
	}
	return write(t, filepath.Join(t.TempDir(), testName), string(out))
}

// pixel vrátí barvu jednoho bodu v n-tém snímku.
func pixel(t *testing.T, path string, n, x, y int) [3]int {
	t.Helper()
	out, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-vf", "format=rgb24", "-fps_mode", "passthrough", "-f", "rawvideo", "-").Output()
	if err != nil {
		t.Fatal(err)
	}
	at := (n*320*240 + y*320 + x) * 3
	return [3]int{int(out[at]), int(out[at+1]), int(out[at+2])}
}

// Na malém obrazu má čára jen dva body, takže se její barva míchá s okolím.
func isBlue(c [3]int) bool { return c[2] > 90 && c[0] < 70 && c[1] < 70 }

func TestVCAConvert(t *testing.T) {
	for _, codec := range []hik.Codec{hik.H265, hik.H264} {
		plain := synthetic(t, syntheticUnits(t, codec), 0x90, func(i int) int64 { return int64(i) * syntheticStep })
		// Čára nahoře, od 30. snímku dole, od 60. žádná.
		path := withRules(t, plain, func(i int) []byte {
			switch {
			case i < 30:
				return lineBody(0.25)
			case i < 60:
				return lineBody(0.75)
			}
			return lineBody(-1)
		})
		res, err := Convert(t.Context(), path, Options{VCA: true, CRF: 12}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Warnings) != 0 && !(len(res.Warnings) == 1 && strings.Contains(res.Warnings[0], "větší")) {
			t.Errorf("varování %q", res.Warnings)
		}
		sameTiming(t, inspect(t, "mpeg", path), inspect(t, "mp4", res.Output))
		for n, want := range map[int][2]bool{0: {true, false}, 28: {true, false}, 31: {false, true}, 58: {false, true}, 61: {false, false}, 99: {false, false}} {
			top, bottom := pixel(t, res.Output, n, 200, 60), pixel(t, res.Output, n, 200, 179)
			if isBlue(top) != want[0] || isBlue(bottom) != want[1] {
				t.Errorf("%s, snímek %d: nahoře %v, dole %v", codec, n, top, bottom)
			}
		}

		dir := filepath.Join(t.TempDir(), "nova")
		if _, err := Convert(t.Context(), plain, Options{VCA: true, OutputDir: dir}, nil); !errors.Is(err, ErrNoRules) {
			t.Errorf("bez čar: %v", err)
		}
		if _, err := os.Stat(dir); err == nil {
			t.Error("po chybě zůstala složka")
		}
	}
}

func TestVCADamagedAndMany(t *testing.T) {
	plain := synthetic(t, syntheticUnits(t, hik.H265), 0x90, func(i int) int64 { return int64(i) * syntheticStep })
	path := withRules(t, plain, func(i int) []byte {
		if i == 5 {
			return lineBody(0.5)[:15]
		}
		return lineBody(float64(i) / 100)
	})
	res, err := Convert(t.Context(), path, Options{VCA: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if text := strings.Join(res.Warnings, "\n"); !strings.Contains(text, "víc než 49×") || !strings.Contains(text, "poškozené (1×)") {
		t.Errorf("varování %q", res.Warnings)
	}
	sameTiming(t, inspect(t, "mpeg", path), inspect(t, "mp4", res.Output))
}

// Vložené čáry nesmí změnit rozsah barev ani časy snímků skutečné nahrávky.
func TestVCASample(t *testing.T) {
	if testing.Short() {
		t.Skip("kódování 4K je pomalé")
	}
	files, key := samples(t)
	path := filepath.Join(t.TempDir(), testName)
	data, err := os.ReadFile(files[len(files)-1])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data[:2_000_000], 0o600); err != nil {
		t.Fatal(err)
	}
	src, err := Convert(t.Context(), path, Options{Key: key}, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Convert(t.Context(), path, Options{Key: key, VCA: true, Lossy: LossyStrong}, nil)
	if err != nil {
		t.Fatal(err)
	}
	info := inspect(t, "mp4", res.Output)
	sameTiming(t, inspect(t, "mp4", src.Output), info)
	if v := info.Streams[0]; v.PixFmt != "yuvj420p" || v.ColorRange != "pc" {
		t.Errorf("barvy %+v", v)
	}
}

// Zvuk před obrazem nesmí posunout čas, od kterého čáry platí.
func TestVCAEarlySound(t *testing.T) {
	units := syntheticUnits(t, hik.H265)
	path := withRules(t, synthetic(t, units, 0x90, func(i int) int64 { return 1000*90000 + int64(i)*syntheticStep }), func(i int) []byte {
		if i < 30 {
			return lineBody(0.25)
		}
		return lineBody(0.75)
	})
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	early := syntheticPES(0xC0, 1000*90000-3*90000/2, bytes.Repeat([]byte{0xD5, 0x55}, 200))
	first := bytes.Index(data, []byte{0, 0, 1, 0xC0})
	path = write(t, filepath.Join(t.TempDir(), testName), string(slices.Concat(data[:first], early, data[first:])))
	res, err := Convert(t.Context(), path, Options{VCA: true, CRF: 12}, nil)
	if err != nil {
		t.Fatal(err)
	}
	src, info := inspect(t, "mpeg", path), inspect(t, "mp4", res.Output)
	sameTiming(t, src, info)
	if d := info.audioDelay(t); d > -1.4 {
		t.Fatalf("zvuk nezačíná před obrazem: %v", d)
	}
	for n, top := range map[int]bool{0: true, 28: true, 31: false, 99: false} {
		if isBlue(pixel(t, res.Output, n, 200, 60)) != top || isBlue(pixel(t, res.Output, n, 200, 179)) == top {
			t.Errorf("snímek %d má špatné čáry", n)
		}
	}
}

// Změna rozlišení uprostřed nahrávky nesmí čáry smazat.
func TestVCASizeChange(t *testing.T) {
	units := syntheticUnits(t, hik.H265)[:40]
	cmd := exec.Command("ffmpeg", "-v", "error", "-f", "hevc", "-i", "pipe:0", "-vf", "scale=640:480", "-c:v", "libx265",
		"-x265-params", "log-level=error:keyint=20:bframes=0:open-gop=0:repeat-headers=1:info=0", "-f", "hevc", "-")
	cmd.Stdin = bytes.NewReader(slices.Concat(units...))
	es, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	units = append(units, splitUnits(es, hik.H265)...)
	path := withRules(t, synthetic(t, units, 0x90, func(i int) int64 { return int64(i) * syntheticStep }), func(int) []byte { return lineBody(0.25) })
	res, err := Convert(t.Context(), path, Options{VCA: true, CRF: 12}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Frames != 80 {
		t.Errorf("snímků %d", res.Frames)
	}
	for _, n := range []int{0, 39, 41, 79} {
		if c := pixel(t, res.Output, n, 200, 60); !isBlue(c) {
			t.Errorf("snímek %d nemá čáru: %v", n, c)
		}
	}
}

func TestVCAUnreadable(t *testing.T) {
	plain := synthetic(t, syntheticUnits(t, hik.H265), 0x90, func(i int) int64 { return int64(i) * syntheticStep })
	bad := withRules(t, plain, func(int) []byte { return lineBody(0.5)[:15] })
	if _, err := Convert(t.Context(), bad, Options{VCA: true}, nil); !errors.Is(err, ErrUnreadableRules) {
		t.Errorf("nečitelné čáry: %v", err)
	}
	data, err := os.ReadFile(withRules(t, plain, func(int) []byte { return lineBody(0.5) }))
	if err != nil {
		t.Fatal(err)
	}
	locked := write(t, filepath.Join(t.TempDir(), testName), strings.ReplaceAll(string(data), "\x00\x00\x01\xbd\x00\x1f\x80", "\x00\x00\x01\xbd\x00\x1f\xa0"))
	if _, err := Convert(t.Context(), locked, Options{VCA: true}, nil); !errors.Is(err, ErrUnreadableRules) {
		t.Errorf("šifrované čáry: %v", err)
	}
}
