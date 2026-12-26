package convert

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/outrider007/hikconv/internal/hik"
	"github.com/outrider007/hikconv/internal/lang"
)

// ErrProtected se vrací i s Force: originální nahrávky se nikdy nepřepisují.
var ErrProtected = lang.NewError("výstup by přepsal originální nahrávku", "the output would replace an original recording")

const (
	progressInterval = 300 * time.Millisecond
	publishAttempts  = 5
	publishDelay     = 400 * time.Millisecond
)

// Jdou v testech nahradit.
var (
	decrypt = hik.Decrypt
	chtimes = os.Chtimes
)

// Convert převede jednu nahrávku. Výstup vzniká v dočasném souboru vedle cíle a na
// své místo se přesune až po kontrole, takže neúplný soubor pod cílovým názvem nikdy není.
func Convert(ctx context.Context, input string, opts Options, progress func(Progress)) (Result, error) {
	if err := opts.Validate(); err != nil {
		return Result{}, err
	}
	if err := checkRecording(input); err != nil {
		return Result{}, err
	}
	tools, err := findTools()
	if err != nil {
		return Result{}, err
	}
	output := OutputPath(input, opts)
	if err := checkOutput(input, output, opts.Force); err != nil {
		return Result{}, err
	}

	in, err := os.Open(input)
	if err != nil {
		return Result{}, err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return Result{}, err
	}
	res := Result{Input: input, Output: output, InputSize: info.Size(), Lossy: opts.crf() != 0, Camera: opts.camera(input)}
	recorded, ambiguous, dated := recordedAt(input, opts.Location)
	if dated {
		res.RecordedAt = recorded
	}

	var lines *vcaLines
	if opts.VCA {
		dir, err := os.MkdirTemp("", "hikconv-")
		if err != nil {
			return Result{}, err
		}
		defer os.RemoveAll(dir)
		if lines, err = tools.overlays(ctx, in, opts.Key, dir); err != nil {
			return Result{}, err
		}
		if _, err := in.Seek(0, io.SeekStart); err != nil {
			return Result{}, err
		}
	}

	saved := false
	created, err := makeDir(filepath.Dir(output))
	defer func() {
		for _, dir := range created {
			if !saved {
				os.Remove(dir) // neprázdnou složku systém smazat odmítne
			}
		}
	}()
	if err != nil {
		return Result{}, err
	}
	tmp, err := createTemp(output)
	if err != nil {
		return Result{}, err
	}
	defer func() {
		if !saved {
			os.Remove(tmp)
		}
	}()

	counter := &countingReader{r: in}
	var decrypted, encoded atomic.Int64
	last := 0.0
	stopProgress := reportProgress(progress, func() Progress {
		read := float64(counter.n.Load()) / float64(max(res.InputSize, 1))
		last = max(last, fraction(read, decrypted.Load(), encoded.Load()))
		return Progress{Fraction: last, Frames: int(encoded.Load())}
	})
	stats, notes, err := tools.encode(ctx, counter, tmp, opts, opts.outputCodec(hik.Probe(input)), res.RecordedAt, res.Camera, lines, &decrypted, &encoded)
	stopProgress()
	if err != nil {
		return Result{}, err
	}

	if res.Duration, res.Frames, err = tools.verify(ctx, tmp, opts, stats); err != nil {
		return Result{}, err
	}
	size, timeErr, err := finishFile(tmp, res.RecordedAt)
	if err != nil {
		return Result{}, err
	}
	res.OutputSize = size
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if err := publish(ctx, input, tmp, output, opts.Force); err != nil {
		if errors.Is(err, ErrOutputExists) || errors.Is(err, ErrProtected) || ctx.Err() != nil {
			return Result{}, err
		}
		saved = true // kódování mohlo trvat hodiny, hotový výsledek se nezahazuje
		return Result{}, fmt.Errorf(lang.T("převod je hotový, ale nešel uložit do %s (není ten soubor otevřený v přehrávači?); výsledek zůstal v %s. Můžeš ho přejmenovat, nebo po novém převodu smazat: %w",
			"the conversion is done, but it could not be saved to %s (is that file open in a player?); the result is in %s. You can rename it, or delete it after a new conversion: %w"), output, tmp, err)
	}

	saved = true

	warn := func(when bool, text string) {
		if when {
			res.Warnings = append(res.Warnings, text)
		}
	}
	warn(!dated, lang.T("název souboru neobsahuje datum, výstup je bez data pořízení",
		"there is no date in the file name, so the output has no recording date"))
	warn(ambiguous, lang.T("čas nahrávky spadá do hodiny, která se při konci letního času opakuje; použil jsem letní čas",
		"the time of the recording is in the hour that is repeated when summer time ends; summer time was used"))
	warn(stats.Skipped > 0 || stats.IncompleteFrames > 0 || stats.Frames > res.Frames, fmt.Sprintf(lang.T("nahrávka je poškozená, v obraze můžou být chyby nebo chybějící místa (nečitelných %d B, neúplných snímků %d, vynechaných snímků %d)",
		"the recording is damaged, the picture may have flaws or missing parts (unreadable %d B, incomplete frames %d, frames left out %d)"),
		stats.Skipped, stats.IncompleteFrames, stats.Frames-res.Frames))
	warn(stats.Undecryptable > 0, fmt.Sprintf(lang.T("část nahrávky nejde odšifrovat (klíčových snímků %d) a ve výstupu chybí: jsou v ní poškozená data, nebo se během nahrávání změnil klíč",
		"part of the recording cannot be decrypted (key frames: %d) and is missing in the output: the data is damaged, or the key changed during the recording"), stats.Undecryptable))
	warn(stats.LostTail >= 0.05, fmt.Sprintf(lang.T("posledních %s s nahrávky nešlo přečíst, ve výstupu chybí",
		"the last %s s of the recording could not be read and are missing in the output"), seconds(stats.LostTail)))
	warn(stats.TimeJumps > 0, fmt.Sprintf(lang.T("časové značky v nahrávce nenavazují (%d×): srovnal jsem je, aby šel obraz přehrát, skutečný čas a délka ale můžou být jiné a chybějící data se nemusí poznat",
		"the time stamps in the recording do not follow each other (%d×): they were put in order so that the picture plays, but the real time and length may differ and missing data may go unnoticed"), stats.TimeJumps))
	warn(stats.Gaps > 0, fmt.Sprintf(lang.T("v obraze jsou časové mezery (%d, dohromady %s s): kamera tehdy nenahrávala, nebo v souboru chybí data",
		"there are gaps in the picture (%d, %s s in total): the camera did not record then, or data is missing in the file"), stats.Gaps, seconds(stats.GapSeconds)))
	covered := stats.LeadIn + stats.Duration + stats.LostTail
	end := checkTail(input, covered, opts.Location)
	warn(end.missing, fmt.Sprintf(lang.T("podle názvu má nahrávka trvat %s s, obraz ale končí po %s s; možná se z NVR nestáhla celá",
		"by its name the recording should last %s s, but the picture ends after %s s; maybe it was not downloaded from the NVR completely"), seconds(end.named), seconds(covered)))
	warn(end.unsure, fmt.Sprintf(lang.T("čas v názvu spadá do hodiny, která se při konci letního času opakuje: nahrávka mohla trvat i %s s, obraz trvá %s s",
		"the time in the name is in the hour that is repeated when summer time ends: the recording may have lasted %s s, the picture lasts %s s"), seconds(end.named), seconds(covered)))
	warn(stats.LeadIn >= 0.05, fmt.Sprintf(lang.T("začátek nahrávky (%s s) nejde přehrát, protože chybí klíčový snímek; obraz proto začíná o tolik později, než říká datum",
		"the beginning of the recording (%s s) cannot be played, because its key frame is missing; the picture starts that much later than the date says"), seconds(stats.LeadIn)))
	warn(stats.DroppedIncomplete, lang.T("poslední snímek byl v nahrávce neúplný, ve výstupu není",
		"the last frame of the recording was incomplete and is not in the output"))
	warn(opts.audio() != AudioNone && stats.UnsupportedAudio > 0, fmt.Sprintf(lang.T("zvuk nebo jeho část je v nepodporovaném formátu (typ 0x%02X, podporovaný je jen G.711), ve výstupu chybí",
		"the sound or a part of it is in an unsupported format (type 0x%02X, only G.711 is supported) and is missing in the output"), stats.AudioType))
	warn(opts.audio() != AudioNone && stats.AudioPackets == 0 && stats.UnsupportedAudio == 0, lang.T("nahrávka nemá zvuk", "the recording has no sound"))
	warn(lines != nil && lines.cut, fmt.Sprintf(lang.T("čáry VCA se v nahrávce měnily víc než %d×, od té doby zůstaly na výstupu stejné",
		"the VCA lines changed more than %d× in the recording, after that they stay the same in the output"), maxOverlays-1))
	warn(opts.VCA && stats.BadRules > 0, fmt.Sprintf(lang.T("čáry VCA jsou v nahrávce místy poškozené (%d×), ve výstupu můžou být jinak než ve skutečnosti",
		"the VCA lines are damaged in places in the recording (%d×), in the output they may differ from the real ones"), stats.BadRules))
	warn(res.OutputSize > res.InputSize, lang.T("výstup je větší než původní nahrávka", "the output is larger than the original recording"))
	warn(timeErr != nil, fmt.Sprintf(lang.T("výstupnímu souboru nešlo nastavit datum změny, datum pořízení je zapsané jen uvnitř MP4 (%v)",
		"the modification date of the output file could not be set, the recording date is only inside the MP4 (%v)"), timeErr))
	warn(notes != "", lang.T("ffmpeg při převodu hlásil: ", "ffmpeg reported during the conversion: ")+notes)

	if progress != nil {
		progress(Progress{Fraction: 1, Frames: res.Frames})
	}
	return res, nil
}

// fraction odhadne postup. ffmpeg si nahrávku načte dopředu, u krátké celou, proto nestačí
// přečtená část: zmenší se podle toho, kolik z už odšifrovaných snímků je opravdu hotových.
func fraction(read float64, decrypted, encoded int64) float64 {
	return min(read*min(float64(encoded)/float64(max(decrypted, 1)), 1), 0.99)
}

// makeDir vytvoří složku a vrátí všechny nově vzniklé, nejhlubší první.
func makeDir(dir string) (created []string, err error) {
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Lstat(d); !errors.Is(err, fs.ErrNotExist) || filepath.Dir(d) == d {
			break
		}
		created = append(created, d)
	}
	return created, os.MkdirAll(dir, 0o777)
}

func seconds(s float64) string {
	return lang.Decimal(strings.TrimSuffix(fmt.Sprintf("%.1f", s), ".0"))
}

// checkOutput odmítne existující výstup. Originální nahrávku chrání i s force,
// a to i když k ní výstup vede jinou cestou, symlinkem nebo pevným odkazem.
func checkOutput(input, output string, force bool) error {
	if _, err := os.Lstat(output); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if out, err := os.Stat(output); err == nil {
		in, err := os.Stat(input)
		if err != nil {
			return err
		}
		recording := hik.Check(output)
		if os.SameFile(in, out) || recording == nil {
			return fmt.Errorf("%s: %w", output, ErrProtected)
		}
		if force && !errors.Is(recording, hik.ErrNotHikvision) {
			return fmt.Errorf(lang.T("nejde ověřit, že výstup nepřepíše originální nahrávku: %w",
				"cannot verify that the output would not replace an original recording: %w"), recording)
		}
	}
	if !force {
		return fmt.Errorf("%s: %w", output, ErrOutputExists)
	}
	return nil
}

// publish přesune hotový soubor na místo. Na Windows to dočasně blokuje třeba antivirus,
// proto se pokus několikrát zopakuje.
func publish(ctx context.Context, input, tmp, output string, force bool) error {
	for attempt := 1; ; attempt++ {
		err := tryPublish(input, tmp, output, force)
		if err == nil || attempt == publishAttempts || errors.Is(err, ErrOutputExists) || errors.Is(err, ErrProtected) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(publishDelay):
		}
	}
}

func tryPublish(input, tmp, output string, force bool) error {
	// Kódování mohlo trvat dlouho, výstup mezitím mohl vzniknout.
	if err := checkOutput(input, output, force); err != nil {
		return err
	}
	if force {
		return os.Rename(tmp, output)
	}
	err := renameNoReplace(tmp, output)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s: %w", output, ErrOutputExists)
	}
	return err
}

// createTemp založí prázdný dočasný soubor vedle výstupu. Na rozdíl od os.CreateTemp
// s běžnými právy, protože přejmenováním se z něj stane výstup.
func createTemp(output string) (string, error) {
	base := strings.TrimSuffix(output, filepath.Ext(output))
	path := fmt.Sprintf("%s.%s.part.mp4", base, strings.ToLower(rand.Text()[:8]))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o666)
	if err != nil {
		return "", err
	}
	return path, f.Close()
}

// finishFile doplní časy, uloží soubor na disk a vrátí jeho velikost. V timeErr je chyba
// nastavení data souboru: na síťovém disku ho smí měnit jen vlastník a kvůli tomu se hotový
// převod nezahazuje.
func finishFile(path string, recorded time.Time) (size int64, timeErr, err error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return 0, nil, err
	}
	defer f.Close()
	if !recorded.IsZero() {
		if err := setMP4Times(f, recorded); err != nil {
			return 0, nil, err
		}
	}
	info, err := f.Stat()
	if err != nil {
		return 0, nil, err
	}
	if err := f.Sync(); err != nil {
		return 0, nil, err
	}
	if err := f.Close(); err != nil {
		return 0, nil, err
	}
	if !recorded.IsZero() {
		timeErr = chtimes(path, recorded, recorded)
	}
	return info.Size(), timeErr, nil
}

type countingReader struct {
	r io.Reader
	n atomic.Int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err
}

// reportProgress pravidelně volá progress. Po návratu z vrácené funkce už volání nepřijde.
func reportProgress(progress func(Progress), current func() Progress) (stop func()) {
	if progress == nil {
		return func() {}
	}
	quit, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		ticker := time.NewTicker(progressInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				progress(current())
			case <-quit:
				return
			}
		}
	}()
	return func() {
		close(quit)
		<-finished
	}
}
