package convert

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/outrider007/hikconv/internal/hik"
)

// samples vrátí vzorky a klíč; bez nich nebo bez ffmpeg se test přeskočí.
func samples(t *testing.T) ([]string, string) {
	t.Helper()
	if _, err := findTools(); err != nil {
		t.Skip(err)
	}
	env, err := os.ReadFile("../../.env")
	if err != nil {
		t.Skip("chybí .env s klíčem")
	}
	var key string
	for line := range strings.Lines(string(env)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "SIFROVACI_KLIC="); ok {
			key = strings.Trim(v, `"'`)
		}
	}
	files, err := FindRecordings(t.Context(), []string{"../../vzorky"})
	if err != nil || len(files) == 0 || key == "" {
		t.Skip("chybí vzorky nebo klíč")
	}
	return files, key
}

// clear odšifruje nahrávku do dočasné složky pod daným názvem.
func clear(t *testing.T, input, key, name string) string {
	t.Helper()
	in, err := os.Open(input)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	path := filepath.Join(t.TempDir(), name)
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if _, err := hik.Decrypt(t.Context(), in, out, hik.Options{Key: key}); err != nil {
		t.Fatal(err)
	}
	return path
}

func output(t *testing.T, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s: %v %s", name, err, stderr.String())
	}
	return string(out)
}

type streamInfo struct {
	Type       string `json:"codec_type"`
	PixFmt     string `json:"pix_fmt"`
	ColorRange string `json:"color_range"`
	Start      string `json:"start_time"`
	Codec      string `json:"codec_name"`
	Tag        string `json:"codec_tag_string"`
}

type fileInfo struct {
	Streams []streamInfo
	Format  struct{ Tags map[string]string }
	Packets []struct {
		PTS   int64
		Flags string
	}
}

func inspect(t *testing.T, format, path string) (info fileInfo) {
	t.Helper()
	out := output(t, "ffprobe", "-v", "error", "-f", format, "-of", "json", "-select_streams", "v",
		"-show_entries", "packet=pts,flags", path)
	if err := json.Unmarshal([]byte(out), &info); err != nil {
		t.Fatal(err)
	}
	out = output(t, "ffprobe", "-v", "error", "-f", format, "-of", "json", "-show_streams", "-show_format", path)
	if err := json.Unmarshal([]byte(out), &info); err != nil {
		t.Fatal(err)
	}
	return info
}

// times vrátí časy snímků od prvního, v pořadí zobrazení.
func (f fileInfo) times() []int64 {
	var pts []int64
	for _, p := range f.Packets {
		pts = append(pts, p.PTS)
	}
	slices.Sort(pts)
	for i := len(pts) - 1; i >= 0; i-- {
		pts[i] -= pts[0]
	}
	return pts
}

// audioDelay vrátí, o kolik sekund začíná zvuk později než obraz.
func (f fileInfo) audioDelay(t *testing.T) float64 {
	t.Helper()
	start := map[string]float64{}
	for _, s := range f.Streams {
		var v float64
		if err := json.Unmarshal([]byte(s.Start), &v); err != nil {
			t.Fatal(err)
		}
		start[s.Type] = v
	}
	return start["audio"] - start["video"]
}

func sameTiming(t *testing.T, src, dst fileInfo) {
	t.Helper()
	if a, b := src.times(), dst.times(); !slices.Equal(a, b) {
		t.Errorf("časy snímků se liší: %d snímků %v / %d snímků %v", len(a), a, len(b), b)
	}
}

func sameAudioDelay(t *testing.T, src, dst fileInfo) {
	t.Helper()
	if a, b := src.audioDelay(t), dst.audioDelay(t); math.Abs(a-b) > 0.001 {
		t.Errorf("zvuk začíná o %.4f s později, ve zdroji o %.4f s", b, a)
	}
}

// sameSound porovná průběh zvuku na společné časové ose. AAC má na začátku
// výplň kodéru, takže čas prvního vzorku o posunu nic neříká.
func sameSound(t *testing.T, a, b string) {
	t.Helper()
	pcm := func(path string) []byte {
		return []byte(output(t, "ffmpeg", "-v", "error", "-i", path, "-map", "0:a",
			"-af", "aresample=async=1:first_pts=0", "-f", "s16le", "-"))
	}
	x, y := pcm(a), pcm(b)
	var xy, xx, yy float64
	for i := 0; i+1 < min(len(x), len(y)); i += 2 {
		u := float64(int16(binary.LittleEndian.Uint16(x[i:])))
		v := float64(int16(binary.LittleEndian.Uint16(y[i:])))
		xy, xx, yy = xy+u*v, xx+u*u, yy+v*v
	}
	if c := xy / math.Sqrt(xx*yy); !(c > 0.95) {
		t.Errorf("zvuk je posunutý nebo jiný, korelace %.3f", c)
	}
}

// decoded vrátí otisky dekódovaných snímků, nebo vzorků zvuku.
func decoded(t *testing.T, format, path, stream string) string {
	t.Helper()
	args := []string{"-v", "error", "-f", format, "-i", path, "-map", stream}
	if stream == "0:a" {
		if format == "mp4" {
			// Když zvuk začíná o méně než jeden paket po obrazu, ffmpeg při čtení uřízne stejně
			// dlouhý kus konce, i když v souboru je. Začátek zvuku ověřuje sameAudioDelay.
			args = slices.Insert(args, 2, "-ignore_editlist", "1")
		}
		return output(t, "ffmpeg", append(args, "-c:a", "pcm_s16le", "-f", "md5", "-")...)
	}
	out := output(t, "ffmpeg", append(args, "-fps_mode", "passthrough", "-f", "framemd5", "-")...)
	var sums []string
	for line := range strings.Lines(out) {
		if !strings.HasPrefix(line, "#") {
			fields := strings.Split(strings.TrimSpace(line), ",")
			sums = append(sums, strings.TrimSpace(fields[len(fields)-1]))
		}
	}
	return strings.Join(sums, "\n")
}

func TestLosslessSamples(t *testing.T) {
	files, key := samples(t)
	loc := prague(t)
	for _, file := range files {
		before, _ := os.Stat(file)
		var last Progress
		calls := 0
		res, err := Convert(t.Context(), file, Options{Key: key, OutputDir: t.TempDir(), Location: loc}, func(p Progress) {
			calls++
			if p.Fraction < last.Fraction || p.Fraction > 1 {
				t.Errorf("postup %v po %v", p, last)
			}
			last = p
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%d snímků, %.3f s, %d -> %d B, varování %q", res.Frames, res.Duration, res.InputSize, res.OutputSize, res.Warnings)
		if last != (Progress{Fraction: 1, Frames: res.Frames}) {
			t.Errorf("poslední postup %+v", last)
		}

		src := clear(t, file, key, "zdroj.ps")
		srcInfo, info := inspect(t, "mpeg", src), inspect(t, "mp4", res.Output)
		sameTiming(t, srcInfo, info)
		sameAudioDelay(t, srcInfo, info)
		if a, b := decoded(t, "mpeg", src, "0:v"), decoded(t, "mp4", res.Output, "0:v"); a != b || strings.Count(a, "\n") != res.Frames-1 {
			t.Error("dekódované snímky se liší od zdroje")
		}
		if a, b := decoded(t, "mpeg", src, "0:a"), decoded(t, "mp4", res.Output, "0:a"); a != b {
			t.Error("vzorky zvuku se liší od zdroje")
		}

		recorded, _ := RecordedAt(file, loc)
		tags := info.Format.Tags
		if got, want := tags["creation_time"], recorded.UTC().Format("2006-01-02T15:04:05.000000Z"); got != want {
			t.Errorf("creation_time %q, čekal jsem %q", got, want)
		}
		if got, want := tags["com.apple.quicktime.creationdate"], recorded.Format("2006-01-02T15:04:05-0700"); got != want {
			t.Errorf("creationdate %q, čekal jsem %q", got, want)
		}
		if st, err := os.Stat(res.Output); err != nil || !st.ModTime().Equal(recorded) || !res.RecordedAt.Equal(recorded) {
			t.Errorf("čas souboru %v %v", st.ModTime(), err)
		}
		if after, _ := os.Stat(file); after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
			t.Error("originál se změnil")
		}
	}
}

func TestWrongKeySample(t *testing.T) {
	files, _ := samples(t)
	for key, want := range map[string]error{"spatny": hik.ErrWrongKey, "": hik.ErrMissingKey} {
		dir := t.TempDir()
		_, err := Convert(t.Context(), files[0], Options{Key: key, OutputDir: dir}, nil)
		if !errors.Is(err, want) {
			t.Errorf("%v, čekal jsem %v", err, want)
		}
		if left, _ := os.ReadDir(dir); len(left) != 0 {
			t.Errorf("zůstalo %v", left)
		}
	}
}

// editPS projde pakety odšifrované nahrávky; edit vrátí false u těch, které vynechat.
func editPS(t *testing.T, path string, edit func(id byte, packet []byte) bool) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := slices.Clone(data[:40])
	for p := data[40:]; len(p) >= 14; {
		size := 14 + int(p[13]&7)
		if p[3] != 0xBA {
			size = 6 + int(p[4])<<8 + int(p[5])
		}
		size = min(size, len(p))
		if edit(p[3], p[:size]) {
			out = append(out, p[:size]...)
		}
		p = p[size:]
	}
	if err := os.WriteFile(path, out, 0o666); err != nil {
		t.Fatal(err)
	}
}

func TestSilentAndUndated(t *testing.T) {
	files, key := samples(t)
	path := clear(t, files[0], key, "bez zvuku: a data.mp4")
	editPS(t, path, func(id byte, _ []byte) bool { return id != 0xC0 })
	res, err := Convert(t.Context(), path, Options{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) != 2 || !res.RecordedAt.IsZero() {
		t.Errorf("%+v", res)
	}
	info := inspect(t, "mp4", res.Output)
	if len(info.Streams) != 1 || info.Format.Tags["creation_time"] != "" {
		t.Errorf("%+v", info)
	}
}

// Mezera v nahrávce i přetečení 33bitového PTS (jednou za 26,5 h) musí časy přežít.
func TestTimeGapIsKept(t *testing.T) {
	files, key := samples(t)
	const wrap = 1 << 33
	source := inspect(t, "mpeg", clear(t, files[0], key, "zdroj.ps"))
	for name, start := range map[string]int64{"mezera": 1000 * 90000, "mezera s přetečením": wrap - 65*90000} {
		path := clear(t, files[0], key, testName)
		first, video := source.Packets[0].PTS, 0
		editPS(t, path, func(id byte, p []byte) bool {
			if id != 0xE0 && id != 0xC0 || p[7]&0x80 == 0 {
				return true
			}
			if id == 0xE0 {
				video++
			}
			b := p[9:14]
			pts := int64(b[0]>>1&7)<<30 | int64(b[1])<<22 | int64(b[2]>>1)<<15 | int64(b[3])<<7 | int64(b[4]>>1)
			pts += start - first
			if video > 30 {
				pts += 70 * 90000
			}
			pts %= wrap
			b[0] = b[0]&0xF1 | byte(pts>>30&7)<<1
			b[1], b[2] = byte(pts>>22), byte(pts>>15)<<1|1
			b[3], b[4] = byte(pts>>7), byte(pts)<<1|1
			return true
		})
		res, err := Convert(t.Context(), path, Options{}, nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !strings.Contains(strings.Join(res.Warnings, "\n"), "časové mezery (1,") {
			t.Errorf("%s: chybí varování: %q", name, res.Warnings)
		}
		info := inspect(t, "mp4", res.Output)
		sameAudioDelay(t, source, info)
		want := source.times()
		for i := range want {
			if i >= 30 {
				want[i] += 70 * 90000
			}
		}
		if got := info.times(); !slices.Equal(got, want) {
			t.Errorf("%s: časy snímků %v, čekal jsem %v", name, got, want)
		}
	}
}

func TestLossySample(t *testing.T) {
	if testing.Short() {
		t.Skip("kódování 4K je pomalé")
	}
	files, key := samples(t)
	// Stačí začátek nahrávky, celá by se kódovala zbytečně dlouho.
	path := clear(t, files[len(files)-1], key, testName)
	if err := os.Truncate(path, 2_600_000); err != nil {
		t.Fatal(err)
	}
	lossless, err := Convert(t.Context(), path, Options{}, nil) // její správnost ověřuje TestLosslessSamples
	if err != nil {
		t.Fatal(err)
	}
	src := inspect(t, "mp4", lossless.Output)
	for _, opts := range []Options{{Lossy: LossyStrong, Audio: AudioAAC}, {Plus: true}} {
		start := time.Now()
		res, err := Convert(t.Context(), path, opts, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %d snímků, %d B, %v, varování %q", filepath.Base(res.Output), res.Frames, res.OutputSize, time.Since(start), res.Warnings)
		info := inspect(t, "mp4", res.Output)
		sameTiming(t, src, info)
		sameSound(t, lossless.Output, res.Output)
		if v := info.Streams[0]; v.PixFmt != "yuvj420p" || v.ColorRange != "pc" {
			t.Errorf("barvy %+v", v)
		}
	}
}

func TestCancelLossySample(t *testing.T) {
	if testing.Short() {
		t.Skip("kódování 4K je pomalé")
	}
	files, key := samples(t)
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	start := time.Now()
	_, err := Convert(ctx, files[0], Options{Key: key, OutputDir: dir, Plus: true}, nil)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 10*time.Second {
		t.Errorf("%v po %v", err, time.Since(start))
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("zůstalo %v", left)
	}
}

// Nedostažená nahrávka končí čistě, pozná se jen podle času konce v názvu.
func TestCutSample(t *testing.T) {
	files, key := samples(t)
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	half := len(data)/2 + bytes.Index(data[len(data)/2:], []byte{0, 0, 1, 0xBA})
	input := filepath.Join(t.TempDir(), filepath.Base(files[0]))
	if err := os.WriteFile(input, data[:half], 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Convert(t.Context(), input, Options{Key: key}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(res.Warnings, "\n"), "nestáhla celá") {
		t.Errorf("chybí varování: %q", res.Warnings)
	}
}

// Poškozená nahrávka se převede v obou režimech, ale uživatel se to musí dozvědět.
func TestDamagedSample(t *testing.T) {
	files, key := samples(t)
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	for i := range data[len(data)/2:][:300_000] {
		data[len(data)/2+i] = 0
	}
	input := filepath.Join(t.TempDir(), "poskozena.mp4")
	if err := os.WriteFile(input, data, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, lossy := range []Lossy{LossyOff, LossyStrong} {
		if lossy != LossyOff && testing.Short() {
			continue
		}
		res, err := Convert(t.Context(), input, Options{Key: key, Lossy: lossy}, nil)
		if err != nil {
			// Ztrátově nejde převést, když chybí větší část obrazu; musí ale poradit, co s tím.
			if lossy == LossyOff || !strings.Contains(err.Error(), "poškozená") {
				t.Errorf("%q: %v", lossy, err)
			}
			continue
		}
		if !strings.Contains(strings.Join(res.Warnings, "\n"), "poškozená") {
			t.Errorf("%q: chybí varování: %q", lossy, res.Warnings)
		}
		t.Logf("%q: %d snímků, %q", lossy, res.Frames, res.Warnings)
	}
}
