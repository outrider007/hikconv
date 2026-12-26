package hik

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func loadKey(t *testing.T) string {
	b, err := os.ReadFile("../../.env")
	if err != nil {
		t.Skip("chybí .env")
	}
	for line := range strings.Lines(strings.TrimPrefix(string(b), "\ufeff")) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "SIFROVACI_KLIC="); ok {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	t.Skip("v .env není klíč")
	return ""
}

func TestSamples(t *testing.T) {
	files, _ := filepath.Glob("../../vzorky/*.mp4")
	if len(files) == 0 {
		t.Skip("chybí vzorky")
	}
	key := loadKey(t)
	// Počet snímků, jejichž všechny PES jsou v souboru celé.
	frames := []int{84, 106, 100, 76}
	codecs := []Codec{H264, H265, H265, H265}
	cut := []bool{false, false, true, true}
	if len(files) != len(frames) {
		t.Fatalf("vzorků je %d, čekáno %d", len(files), len(frames))
	}

	for i, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			if !IsRecording(file) {
				t.Error("IsRecording = false")
			}
			f, err := os.Open(file)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			var out bytes.Buffer
			st, err := Decrypt(context.Background(), f, &out, Options{Key: key})
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%+v, %d B", st, out.Len())
			if st.Frames != frames[i] {
				t.Errorf("Frames = %d, čekáno %d", st.Frames, frames[i])
			}
			if !st.Encrypted || st.DroppedIncomplete != cut[i] || st.Codec != codecs[i] || Probe(file) != codecs[i] || st.TimeJumps != 0 || st.IncompleteFrames != 0 {
				t.Errorf("stats = %+v", st)
			}

			ffmpeg, err := exec.LookPath("ffmpeg")
			if err != nil {
				t.Skip("chybí ffmpeg")
			}
			run := func(args ...string) string {
				cmd := exec.Command(ffmpeg, append([]string{"-hide_banner", "-nostdin"}, args...)...)
				cmd.Stdin = bytes.NewReader(out.Bytes())
				b, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("ffmpeg: %v\n%s", err, b)
				}
				return string(b)
			}
			if msg := run("-v", "warning", "-f", "mpeg", "-i", "-", "-fps_mode", "passthrough", "-enc_time_base", "demux", "-f", "null", "-"); msg != "" {
				t.Errorf("ffmpeg hlásí:\n%s", msg)
			}
			info := run("-f", "mpeg", "-i", "-", "-c", "copy", "-f", "null", "-")
			if !strings.Contains(info, "pcm_mulaw") || !strings.Contains(info, "8000 Hz") {
				t.Errorf("zvuk není rozpoznán jako pcm_mulaw 8000 Hz:\n%s", info)
			}
		})
	}
}
