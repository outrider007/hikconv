package convert

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/outrider007/hikconv/internal/hik"
	"github.com/outrider007/hikconv/internal/lang"
)

// maxOverlays omezuje počet obrázků s čarami; každý je další vstup ffmpeg.
const maxOverlays = 50

// ErrNoRules se vrací s volbou VCA, když v nahrávce žádné čáry nejsou.
var ErrNoRules = lang.NewError("v nahrávce nejsou uložené žádné čáry VCA, převeď ji bez této volby",
	"there are no VCA lines in the recording, convert it without this option")

// ErrUnreadableRules se vrací, když v nahrávce čáry být můžou, ale nejde je přečíst.
var ErrUnreadableRules = lang.NewError("čáry VCA v této nahrávce nejde přečíst: jsou poškozené, nebo je kamera ukládá způsobem, který program nezná; převeď ji bez této volby",
	"the VCA lines in this recording cannot be read: they are damaged, or the camera stores them in a way the program does not know; convert it without this option")

// vcaLines jsou nakreslené čáry pro obraz daných rozměrů.
type vcaLines struct {
	images        []overlay
	width, height int
	cut           bool // čáry se měnily víckrát, než kolik jde vložit
}

// overlay je průhledný obrázek s čarami, platný od času from do času to.
type overlay struct {
	path     string
	from, to float64
}

// overlays projde celou nahrávku, zjistí rozměry obrazu a čáry VCA a nakreslí je do složky dir.
func (t tools) overlays(ctx context.Context, in io.Reader, key, dir string) (*vcaLines, error) {
	stats, width, height, err := t.scan(ctx, in, key)
	if err != nil {
		return nil, err
	}
	lines, rules := &vcaLines{width: width, height: height}, stats.Rules
	if len(rules) > maxOverlays {
		rules, lines.cut = rules[:maxOverlays], true
	}
	for i, r := range rules {
		if len(r.Shapes) == 0 {
			continue
		}
		o := overlay{path: filepath.Join(dir, fmt.Sprintf("%d.png", i)), from: r.At, to: math.Inf(1)}
		if i == 0 {
			o.from = 0 // čáry přijdou až s druhým nebo třetím snímkem
		}
		if i+1 < len(rules) {
			o.to = rules[i+1].At
		}
		if err := writePNG(o.path, drawShapes(width, height, r.Shapes)); err != nil {
			return nil, err
		}
		lines.images = append(lines.images, o)
	}
	if len(lines.images) == 0 {
		if stats.BadRules > 0 || len(stats.Rules) == 0 && stats.LockedPrivate > 0 {
			return nil, ErrUnreadableRules
		}
		return nil, ErrNoRules
	}
	return lines, nil
}

// scan nahrávku jen odšifruje. Rozměry zjistí ffprobe, který si přečte začátek.
func (t tools) scan(ctx context.Context, in io.Reader, key string) (stats hik.Stats, width, height int, err error) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := command(runCtx, t.ffprobe, "-v", "error", "-f", "mpeg", "-select_streams", "v:0",
		"-show_entries", "stream=width,height", "-of", "csv=p=0:s=x", "-i", "pipe:0")
	var out, messages tailBuffer
	cmd.Stdout, cmd.Stderr = &out, &messages
	pipe, err := cmd.StdinPipe()
	if err != nil {
		return hik.Stats{}, 0, 0, err
	}
	if err := cmd.Start(); err != nil {
		return hik.Stats{}, 0, 0, fmt.Errorf(lang.T("ffprobe nejde spustit: %w", "ffprobe cannot be started: %w"), err)
	}
	stats, err = decrypt(runCtx, in, &untilError{w: pipe}, hik.Options{Key: key})
	pipe.Close()
	if err != nil {
		cancel()
	}
	runErr := cmd.Wait()
	if err := errors.Join(ctx.Err(), err); err != nil {
		return hik.Stats{}, 0, 0, err
	}
	if n, _ := fmt.Sscanf(strings.TrimSpace(string(out.b)), "%dx%d", &width, &height); n != 2 || width < 1 || height < 1 || width > 1<<14 || height > 1<<14 {
		return hik.Stats{}, 0, 0, fmt.Errorf(lang.T("nejde zjistit rozměry obrazu (%v): %s", "the size of the picture cannot be found out (%v): %s"), runErr, messages.summary())
	}
	return stats, width, height, nil
}

// untilError po první chybě zápisu další data zahazuje: ffprobe skončí, jakmile ví dost.
type untilError struct {
	w      io.Writer
	failed bool
}

func (u *untilError) Write(p []byte) (int, error) {
	if !u.failed {
		_, err := u.w.Write(p)
		u.failed = err != nil
	}
	return len(p), nil
}

// args vrátí vstupy s obrázky a filtr, který je vloží do obrazu. Výsledek je [v].
func (l *vcaLines) args() (inputs []string, filter string) {
	var f strings.Builder
	// Když se rozměry uprostřed nahrávky změní, srovná je scale. Musí k tomu patřit
	// -reinit_filter 0, jinak ffmpeg filtr sestaví znovu a obrázky, už přečtené, z něj zmizí.
	fmt.Fprintf(&f, "[0:v:0]scale=%d:%d[m];", l.width, l.height)
	from := "[m]"
	for i, o := range l.images {
		inputs = append(inputs, "-i", fileArg(o.path))
		// Obraz z kamery má plný rozsah barev, obrázek se mu musí přizpůsobit, ne naopak.
		fmt.Fprintf(&f, "[%d:v]scale=out_range=pc,format=yuva420p[p%d];", i+1, i)
		// Proměnná t běží od začátku zvuku, když je před obrazem. Čas prvního snímku se
		// proto uloží do ld(0) a počítá se od něj.
		enable := fmt.Sprintf("st(0,if(ld(1),ld(0),t));st(1,1);gte(t-ld(0),%.6f)", o.from)
		if !math.IsInf(o.to, 1) {
			enable += fmt.Sprintf("*lt(t-ld(0),%.6f)", o.to)
		}
		to := fmt.Sprintf("[v%d]", i)
		if i == len(l.images)-1 {
			to = "[v]"
		}
		fmt.Fprintf(&f, "%s[p%d]overlay=enable='%s'%s", from, i, enable, to)
		if i < len(l.images)-1 {
			f.WriteByte(';')
		}
		from = to
	}
	return inputs, f.String()
}

func writePNG(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		return err
	}
	return f.Close()
}

// drawShapes nakreslí čáry modře na průhledné pozadí, stejně jako přehrávač.
func drawShapes(width, height int, shapes []hik.Shape) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	thickness := max(float64(height)/300, 2)
	for _, s := range shapes {
		at := func(i int) (x, y float64) {
			p := s.Points[i%len(s.Points)]
			return p.X * float64(width-1), p.Y * float64(height-1)
		}
		segments := len(s.Points) - 1
		if s.Closed {
			segments++
		}
		for i := range segments {
			x0, y0 := at(i)
			x1, y1 := at(i + 1)
			drawLine(img, x0, y0, x1, y1, thickness)
		}
	}
	return img
}

// drawLine nakreslí úsečku s vyhlazeným okrajem. Postupuje po delším směru a v každém
// kroku projde jen body kolem ní, takže nezáleží na tom, jak velkou plochu přetíná.
func drawLine(img *image.NRGBA, x0, y0, x1, y1, thickness float64) {
	steep := math.Abs(y1-y0) > math.Abs(x1-x0)
	if steep {
		x0, y0, x1, y1 = y0, x0, y1, x1
	}
	dx, dy := x1-x0, y1-y0
	length2 := max(dx*dx+dy*dy, 1e-9)
	reach := thickness + 1
	for a := int(math.Floor(min(x0, x1) - reach)); float64(a) <= max(x0, x1)+reach; a++ {
		middle := y0
		if dx != 0 {
			middle += dy * min(max((float64(a)-x0)/dx, 0), 1)
		}
		for b := int(math.Floor(middle - reach)); float64(b) <= middle+reach; b++ {
			px, py := float64(a)-x0, float64(b)-y0
			t := min(max((px*dx+py*dy)/length2, 0), 1)
			cover := min(thickness/2+0.5-math.Hypot(px-t*dx, py-t*dy), 1)
			x, y := a, b
			if steep {
				x, y = b, a
			}
			if cover <= 0 || !image.Pt(x, y).In(img.Rect) {
				continue
			}
			alpha := max(uint8(cover*255), img.NRGBAAt(x, y).A)
			img.SetNRGBA(x, y, color.NRGBA{B: 255, A: alpha})
		}
	}
}
