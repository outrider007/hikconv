package convert

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/outrider007/hikconv/internal/hik"
	"github.com/outrider007/hikconv/internal/lang"
)

const (
	x265Common = "log-level=error:open-gop=0"
	x265Normal = x265Common + ":keyint=50" // jako kamera
	// Nejvýš 15 s mezi klíčovými snímky (při 20 snímcích za sekundu). Delší GOP už ušetří
	// málo a zhorší přetáčení. Na statické scéně nejvíc pomáhá pevná řada osmi B snímků;
	// adaptivní volba (b-adapt=2) kvůli šumu kamery B snímky skoro nepoužívá a soubor zvětší.
	x265Plus = x265Common + ":keyint=300:bframes=8:b-adapt=0"
)

type tools struct{ ffmpeg, ffprobe string }

func findTools() (tools, error) {
	t := tools{findTool("ffmpeg"), findTool("ffprobe")}
	if t.ffmpeg == "" || t.ffprobe == "" {
		return tools{}, ErrFFmpegMissing
	}
	return t, nil
}

func findTool(name string) string {
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		// LookPath u cesty se složkou nehledá v PATH, jen ověří, že jde o program.
		if path, err := exec.LookPath(filepath.Join(filepath.Dir(exe), name+exeSuffix)); err == nil {
			return path
		}
	}
	path, err := exec.LookPath(name + exeSuffix)
	if err != nil {
		return ""
	}
	return path
}

func command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	// Klíč mohl uživatel předat proměnnou prostředí; cizí program ho nepotřebuje.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool {
		return strings.HasPrefix(strings.ToUpper(v), "SIFROVACI_KLIC=")
	})
	cmd.WaitDelay = 5 * time.Second
	hideWindow(cmd)
	return cmd
}

// fileArg zabrání tomu, aby ffmpeg cestu pochopil jako přepínač nebo protokol.
func fileArg(path string) string { return "file:" + path }

func encodeArgs(output string, opts Options, codec hik.Codec, recorded time.Time, camera string, lines *vcaLines) []string {
	args := []string{
		"-hide_banner", "-nostdin", "-v", "error", "-nostats", "-progress", "pipe:1", "-stats_period", "0.5", "-y",
		// Zvuk může začít o desítky sekund později než obraz a ve výchozích 5 MB by se nenašel.
		"-probesize", "100M", "-analyzeduration", "60M",
		// Mezeru v časech nahrávky zachovat, ne srovnat.
		"-dts_delta_threshold", "1000000",
	}
	if lines != nil {
		args = append(args, "-reinit_filter", "0") // viz vcaLines.args
	}
	args = append(args, "-f", "mpeg", "-i", "pipe:0")
	video := "0:v:0"
	if lines != nil {
		inputs, filter := lines.args()
		args = append(append(args, inputs...), "-filter_complex", filter)
		video = "[v]"
	}
	args = append(args, "-map", video, "-map_metadata", "-1", "-map_chapters", "-1")

	if crf := opts.crf(); crf == 0 {
		args = append(args, "-c:v", "copy")
	} else {
		x265 := x265Normal
		if opts.Plus {
			x265 = x265Plus
		}
		args = append(args,
			"-c:v", "libx265", "-preset", "fast", "-crf", strconv.Itoa(crf), "-x265-params", x265,
			// Bez obojího by se časy snímků zaokrouhlily na 1/25 s a některé snímky zmizely.
			"-fps_mode", "passthrough", "-enc_time_base:v", "demux")
	}
	args = append(args, "-tag:v", videoTag(codec), "-video_track_timescale", "90000")

	switch opts.audio() {
	case AudioFLAC:
		args = append(args, "-map", "0:a:0?", "-c:a", "flac")
	case AudioAAC:
		args = append(args, "-map", "0:a:0?", "-c:a", "aac", "-b:a", "32k")
	}

	// Stejné údaje zapisuje iPhone, Immich podle nich filtruje výrobce a model.
	args = append(args, "-metadata", "com.apple.quicktime.make="+cameraMake)
	if camera != "" {
		args = append(args, "-metadata", "com.apple.quicktime.model="+camera)
	}
	if !recorded.IsZero() {
		args = append(args, "-metadata", "com.apple.quicktime.creationdate="+recorded.Format("2006-01-02T15:04:05-0700"))
	}
	return append(args, "-movflags", "+faststart+use_metadata_tags", "-f", "mp4", fileArg(output))
}

// outputCodec vrátí formát obrazu na výstupu: kóduje se vždy do H.265.
func (o Options) outputCodec(source hik.Codec) hik.Codec {
	if o.Reencodes() {
		return hik.H265
	}
	return source
}

func videoTag(codec hik.Codec) string {
	if codec == hik.H264 {
		return "avc1"
	}
	return "hvc1"
}

// encode pustí dešifrování do ffmpeg. Vrací i to, co ffmpeg hlásil, přestože uspěl.
func (t tools) encode(ctx context.Context, in io.Reader, output string, opts Options, codec hik.Codec, recorded time.Time, camera string, lines *vcaLines, decrypted, encoded *atomic.Int64) (hik.Stats, string, error) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	cmd := command(runCtx, t.ffmpeg, encodeArgs(output, opts, codec, recorded, camera, lines)...)
	var messages tailBuffer
	cmd.Stdout = &progressParser{frames: encoded}
	cmd.Stderr = &messages
	pipe, err := cmd.StdinPipe()
	if err != nil {
		return hik.Stats{}, "", err
	}
	if err := cmd.Start(); err != nil {
		return hik.Stats{}, "", fmt.Errorf(lang.T("ffmpeg nejde spustit: %w", "ffmpeg cannot be started: %w"), err)
	}

	var stats hik.Stats
	var decryptErr error
	stdin := &errWriter{w: pipe}
	done := make(chan struct{})
	go func() {
		defer close(done)
		stats, decryptErr = decrypt(runCtx, in, stdin, hik.Options{Key: opts.Key, Frames: decrypted})
		if decryptErr != nil {
			cancel() // jinak by ffmpeg dokončil soubor z neúplných dat
		}
		pipe.Close()
	}()
	// Když ffmpeg skončí dřív, zápis do roury selže, takže dešifrování nezůstane viset.
	runErr := cmd.Wait()
	cancel()
	<-done

	if err := ctx.Err(); err != nil {
		return stats, "", err
	}
	// Chyba zápisu nebo zrušení znamená, že ffmpeg skončil dřív; příčina je pak v něm.
	stopped := stdin.err != nil || errors.Is(decryptErr, context.Canceled)
	switch {
	case decryptErr != nil && !stopped:
		return stats, "", decryptErr
	case runErr != nil:
		return stats, "", fmt.Errorf(lang.T("ffmpeg selhal (%w): %s", "ffmpeg failed (%w): %s"), runErr, messages.summary())
	case decryptErr != nil:
		return stats, "", fmt.Errorf(lang.T("ffmpeg skončil dřív, než přečetl celou nahrávku: %s", "ffmpeg ended before it read the whole recording: %s"), messages.summary())
	}
	return stats, messages.summary(), nil
}

// verify zkontroluje hotový soubor a vrátí délku obrazu a počet snímků.
func (t tools) verify(ctx context.Context, path string, opts Options, stats hik.Stats) (float64, int, error) {
	cmd := command(ctx, t.ffprobe, "-v", "error", "-of", "json", "-show_entries",
		"stream=codec_type,codec_name,codec_tag_string,nb_frames,duration", fileArg(path))
	var messages tailBuffer
	cmd.Stderr = &messages
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return 0, 0, ctx.Err()
	}
	if err != nil {
		return 0, 0, fmt.Errorf(lang.T("%w: ffprobe soubor nepřečetl (%w): %s", "%w: ffprobe could not read the file (%w): %s"), ErrVerify, err, messages.summary())
	}
	return parseProbe(out, opts, stats)
}

// parseProbe porovná odpověď ffprobe s volbami a s tím, co zapsalo dešifrování.
func parseProbe(out []byte, opts Options, stats hik.Stats) (float64, int, error) {
	var probe struct {
		Streams []struct {
			Type     string `json:"codec_type"`
			Codec    string `json:"codec_name"`
			Tag      string `json:"codec_tag_string"`
			Frames   int    `json:"nb_frames,string"`
			Duration string `json:"duration"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &probe); err != nil {
		return 0, 0, fmt.Errorf(lang.T("%w: nesrozumitelná odpověď ffprobe: %w", "%w: the answer of ffprobe makes no sense: %w"), ErrVerify, err)
	}
	fail := func(format string, args ...any) (float64, int, error) {
		reason := fmt.Sprintf(format, args...)
		if opts.crf() != 0 && damaged(stats) {
			reason += lang.T("; nahrávka je poškozená, převeď ji bez ztrátové komprese, tak se zachová vše, co v ní zbylo",
				"; the recording is damaged, convert it without lossy compression to keep everything that is left in it")
		}
		return 0, 0, fmt.Errorf("%w: %s", ErrVerify, reason)
	}
	wantAudio := 0
	if opts.audio() != AudioNone && stats.AudioPackets > 0 {
		wantAudio = 1
	}

	// Snímky s poškozenými daty dekodér vynechá; ztrátový převod jich pak má právem méně.
	mayLoseFrames := opts.crf() != 0 && damaged(stats)

	video, audio, frames, duration := 0, 0, 0, 0.0
	for _, s := range probe.Streams {
		switch s.Type {
		case "video":
			video++
			if want := opts.outputCodec(stats.Codec); s.Codec != string(want) || s.Tag != videoTag(want) {
				return fail(lang.T("obraz je %s/%s místo %s/%s", "the video is %s/%s instead of %s/%s"), s.Codec, s.Tag, want, videoTag(want))
			}
			frames = s.Frames
			if frames != stats.Frames && !(mayLoseFrames && frames > 0 && frames < stats.Frames) {
				return fail(lang.T("výstup má %d snímků, nahrávka %d", "the output has %d frames, the recording %d"), s.Frames, stats.Frames)
			}
			var err error
			if duration, err = strconv.ParseFloat(s.Duration, 64); err != nil {
				return fail("%s", lang.T("neznámá délka obrazu", "the length of the video is unknown"))
			}
		case "audio":
			audio++
			if s.Codec != string(opts.audio()) {
				return fail(lang.T("zvuk je %s místo %s", "the sound is %s instead of %s"), s.Codec, opts.audio())
			}
		default:
			return fail(lang.T("nečekaný proud typu %q", "unexpected stream of type %q"), s.Type)
		}
	}
	if video == 1 && audio < wantAudio {
		return fail("%s", lang.T("zvuk se nepodařilo převést; bez zvuku převod umožní volba audio none",
			"the sound could not be converted; the option audio none converts without it"))
	}
	if video != 1 || audio != wantAudio {
		return fail(lang.T("výstup má %d× obraz a %d× zvuk, čekal jsem 1 a %d", "the output has %d× video and %d× sound, expected 1 and %d"), video, audio, wantAudio)
	}
	// Stats.Duration nezahrnuje zobrazení posledního snímku, proto rezerva dva snímky.
	tolerance := max(0.5, 2*stats.Duration/float64(max(stats.Frames-1, 1)))
	if math.Abs(duration-stats.Duration) > tolerance {
		return fail(lang.T("výstup trvá %.2f s, nahrávka %.2f s", "the output lasts %.2f s, the recording %.2f s"), duration, stats.Duration)
	}
	return duration, frames, nil
}

// damaged říká, že uvnitř nahrávky chybí nebo jsou poškozená data.
func damaged(s hik.Stats) bool {
	return s.Skipped > 0 || s.IncompleteFrames > 0 || s.Undecryptable > 0
}

// errWriter si pamatuje chybu zápisu. Podle ní jde poznat, že dešifrování skončilo
// kvůli ffmpeg, a ne kvůli nahrávce.
type errWriter struct {
	w   io.Writer
	err error
}

func (e *errWriter) Write(p []byte) (int, error) {
	n, err := e.w.Write(p)
	if err != nil {
		e.err = err
	}
	return n, err
}

// progressParser čte výstup -progress a ukládá počet snímků.
type progressParser struct {
	frames *atomic.Int64
	rest   []byte
}

func (p *progressParser) Write(b []byte) (int, error) {
	p.rest = append(p.rest, b...)
	for {
		line, rest, ok := bytes.Cut(p.rest, []byte("\n"))
		if !ok {
			return len(b), nil
		}
		p.rest = rest
		if value, ok := bytes.CutPrefix(line, []byte("frame=")); ok {
			if n, err := strconv.ParseInt(string(bytes.TrimSpace(value)), 10, 64); err == nil {
				p.frames.Store(n)
			}
		}
	}
}

// tailBuffer drží jen konec výstupu, ať poškozená nahrávka nezaplní paměť.
type tailBuffer struct{ b []byte }

func (t *tailBuffer) Write(p []byte) (int, error) {
	const limit = 4096
	t.b = append(t.b, p...)
	if len(t.b) > limit {
		t.b = append([]byte(nil), t.b[len(t.b)-limit:]...)
	}
	return len(p), nil
}

// summary vrátí poslední řádky na jednom řádku.
func (t *tailBuffer) summary() string {
	lines := strings.FieldsFunc(string(t.b), func(r rune) bool { return r == '\n' || r == '\r' })
	return strings.Join(lines[max(0, len(lines)-3):], "; ")
}
