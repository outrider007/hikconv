package convert

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/outrider007/hikconv/internal/hik"
)

const (
	syntheticFrames = 100
	syntheticStep   = 4500 // 20 snímků za sekundu
)

// syntheticUnits zakóduje zkušební obrazec a rozdělí ho na snímky.
func syntheticUnits(t *testing.T, codec hik.Codec) [][]byte {
	t.Helper()
	if _, err := findTools(); err != nil {
		t.Skip(err)
	}
	encoder := []string{"-c:v", "libx265", "-x265-params", "log-level=error:keyint=20:bframes=0:open-gop=0:repeat-headers=1:info=0"}
	if codec == hik.H264 {
		encoder = []string{"-c:v", "libx264", "-x264-params", "keyint=20:bframes=0:slices=1:sliced-threads=0:repeat-headers=1"}
	}
	args := append([]string{"-v", "error", "-f", "lavfi", "-i", "testsrc=s=320x240:r=20:d=5", "-pix_fmt", "yuv420p"}, encoder...)
	cmd := exec.Command("ffmpeg", append(args, "-f", string(codec), "-")...)
	es, err := cmd.Output()
	if err != nil {
		t.Skipf("ffmpeg neumí kódovat %s: %v", codec, err)
	}
	units := splitUnits(es, codec)
	if len(units) != syntheticFrames {
		t.Fatalf("zkušební obraz má %d snímků", len(units))
	}
	return units
}

func splitUnits(es []byte, codec hik.Codec) (units [][]byte) {
	starts := regexp.MustCompile(`\x00\x00\x01`).FindAllIndex(es, -1)
	for i, s := range starts {
		end := len(es)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		nal := append([]byte{0, 0, 0, 1}, bytes.TrimRight(es[s[1]:end], "\x00")...)
		// Každý snímek má jediný řez; před klíčovým jsou VPS, SPS a PPS.
		if len(units) == 0 || hasSlice(units[len(units)-1], codec) {
			units = append(units, nil)
		}
		units[len(units)-1] = append(units[len(units)-1], nal...)
	}
	return units
}

func hasSlice(unit []byte, codec hik.Codec) bool {
	last := bytes.LastIndex(unit, []byte{0, 0, 0, 1})
	if codec == hik.H264 {
		return unit[last+4]&31 <= 5
	}
	return unit[last+4]>>1&63 < 32
}

func syntheticPES(id byte, pts int64, body []byte) []byte {
	head := []byte{0x80, 0, 0}
	if pts >= 0 {
		head = []byte{0x80, 0x80, 5, 0x21 | byte(pts>>29)&0x0E, byte(pts >> 22), 1 | byte(pts>>14)&0xFE, byte(pts >> 7), 1 | byte(pts<<1)}
	}
	n := len(head) + len(body)
	return slices.Concat([]byte{0, 0, 1, id, byte(n >> 8), byte(n)}, head, body)
}

// synthetic složí nešifrovanou nahrávku; pts určuje čas snímku a zvuku k němu.
func synthetic(t *testing.T, units [][]byte, audioType byte, pts func(i int) int64) string {
	t.Helper()
	videoType := byte(0x24)
	if units[0][4] == 0x67 {
		videoType = 0x1B
	}
	out := append([]byte("IMKH"), make([]byte, 36)...)
	for i, unit := range units {
		out = append(out, 0, 0, 1, 0xBA, 0x44, 0, 4, 0, 4, 1, 0, 0, 3, 0xF8)
		out = append(out, 0, 0, 1, 0xBC, 0, 24, 0xE0, 0xFF, 0, 2, 0x40, 0,
			0, 10, videoType, 0xE0, 0, 2, 0x42, 0, audioType, 0xC0, 0, 0, 0, 0, 0, 0, 0, 0)
		at := pts(i)
		for part := range slices.Chunk(unit, 5000) {
			out = append(out, syntheticPES(0xE0, at, part)...)
			at = -1
		}
		out = append(out, syntheticPES(0xC0, pts(i), bytes.Repeat([]byte{0xD5, 0x55}, 200))...)
	}
	return write(t, filepath.Join(t.TempDir(), testName), string(out)) // podle názvu trvá 5 s
}

// Chybné časové značky nesmí převod zastavit ani rozházet časy na výstupu.
func TestTimeJumpsConvert(t *testing.T) {
	units := syntheticUnits(t, hik.H265)
	const base = 1000 * 90000
	regular := func(i int) int64 { return base + int64(i)*syntheticStep }
	want := make([]int64, syntheticFrames)
	for i := range want {
		want[i] = int64(i) * syntheticStep
	}
	for name, c := range map[string]struct {
		pts  func(i int) int64
		warn bool
	}{
		"v pořádku": {regular, false},
		"jeden snímek": {func(i int) int64 {
			if i == 70 {
				return regular(i) + 100*90000
			}
			return regular(i)
		}, true},
		"restart kamery": {func(i int) int64 {
			if i >= 50 {
				return int64(i-50) * syntheticStep
			}
			return regular(i)
		}, true},
	} {
		path := synthetic(t, units, 0x90, c.pts)
		for _, lossy := range []Lossy{LossyOff, LossyStrong} {
			res, err := Convert(t.Context(), path, Options{Lossy: lossy}, nil)
			if err != nil {
				t.Errorf("%s %q: %v", name, lossy, err)
				continue
			}
			if warned := strings.Contains(strings.Join(res.Warnings, "\n"), "časové značky"); warned != c.warn {
				t.Errorf("%s %q: varování %q", name, lossy, res.Warnings)
			}
			if got := inspect(t, "mp4", res.Output).times(); !slices.Equal(got, want) {
				t.Errorf("%s %q: časy snímků %v", name, lossy, got)
			}
		}
	}
}

func TestUnsupportedAudioConvert(t *testing.T) {
	path := synthetic(t, syntheticUnits(t, hik.H265), 0x96, func(i int) int64 { return int64(i) * syntheticStep })
	res, err := Convert(t.Context(), path, Options{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if text := strings.Join(res.Warnings, "\n"); !strings.Contains(text, "0x96") || strings.Contains(text, "nemá zvuk") {
		t.Errorf("varování %q", res.Warnings)
	}
	if n := len(inspect(t, "mp4", res.Output).Streams); n != 1 {
		t.Errorf("výstup má %d proudů", n)
	}
	if res, err = Convert(t.Context(), path, Options{Audio: AudioNone, Force: true}, nil); err != nil || strings.Contains(strings.Join(res.Warnings, "\n"), "zvuk") {
		t.Errorf("bez zvuku: %q, %v", res.Warnings, err)
	}
}

// Na cizím síťovém disku nejde nastavit datum souboru. Hotový převod se kvůli tomu nezahodí.
func TestUnsettableFileTime(t *testing.T) {
	path := synthetic(t, syntheticUnits(t, hik.H265), 0x90, func(i int) int64 { return int64(i) * syntheticStep })
	t.Cleanup(func() { chtimes = os.Chtimes })
	chtimes = func(string, time.Time, time.Time) error { return errors.New("tohle nejde") }
	res, err := Convert(t.Context(), path, Options{Location: prague(t)}, nil)
	if err != nil || !strings.Contains(strings.Join(res.Warnings, "\n"), "tohle nejde") {
		t.Fatalf("%q, %v", res.Warnings, err)
	}
	if got := inspect(t, "mp4", res.Output).Format.Tags["creation_time"]; got != "2026-01-10T09:15:00.000000Z" {
		t.Errorf("creation_time %q", got)
	}
}

// Výrobce a název kamery musí být v údajích, podle kterých filtruje Immich.
func TestCameraTags(t *testing.T) {
	made := synthetic(t, syntheticUnits(t, hik.H265), 0x90, func(i int) int64 { return int64(i) * syntheticStep })
	for _, c := range []struct {
		name  string
		opts  Options
		model string
	}{
		{"NVR_Dvůr_NVR_20260110101500_20260110101505_1.mp4", Options{}, "Dvůr"},
		{"NVR_Dvůr_NVR_20260110101500_20260110101505_1.mp4", Options{Lossy: LossyStrong, Camera: "Vrata = 50 % \"A\""}, "Vrata = 50 % \"A\""},
		{"bez data.mp4", Options{}, ""},
	} {
		path := filepath.Join(t.TempDir(), c.name)
		if err := os.Link(made, path); err != nil {
			t.Fatal(err)
		}
		res, err := Convert(t.Context(), path, c.opts, nil)
		if err != nil {
			t.Fatal(err)
		}
		tags := inspect(t, "mp4", res.Output).Format.Tags
		if tags["com.apple.quicktime.make"] != "Hikvision" || tags["com.apple.quicktime.model"] != c.model || res.Camera != c.model {
			t.Errorf("%s: %q, %q", c.name, tags, res.Camera)
		}
	}
}

// H.264 zůstane bez ztráty v H.264, ztrátově se uloží do H.265.
func TestH264Convert(t *testing.T) {
	path := synthetic(t, syntheticUnits(t, hik.H264), 0x90, func(i int) int64 { return int64(i) * syntheticStep })
	base := strings.TrimSuffix(path, ".mp4")
	for _, c := range []struct {
		opts               Options
		output, codec, tag string
	}{
		{Options{}, base + "_h264.mp4", "h264", "avc1"},
		{Options{Lossy: LossyStrong}, base + "_h265_crf32.mp4", "hevc", "hvc1"},
	} {
		if got := OutputPath(path, c.opts); got != c.output {
			t.Errorf("OutputPath = %s", got)
		}
		res, err := Convert(t.Context(), path, c.opts, nil)
		if err != nil {
			t.Fatal(err)
		}
		info := inspect(t, "mp4", res.Output)
		if v := info.Streams[0]; res.Output != c.output || v.Codec != c.codec || v.Tag != c.tag {
			t.Errorf("%s: %+v", res.Output, v)
		}
		sameTiming(t, inspect(t, "mpeg", path), info)
		if c.codec == "h264" && decoded(t, "mpeg", path, "0:v") != decoded(t, "mp4", res.Output, "0:v") {
			t.Error("snímky se liší od zdroje")
		}
	}
}
