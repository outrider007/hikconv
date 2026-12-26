package convert

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/outrider007/hikconv/internal/hik"
	"github.com/outrider007/hikconv/internal/lang"
)

// Validate ověří volby. Chyba vždy obsahuje ErrBadOptions a vysvětlení.
func (o Options) Validate() error {
	switch o.Lossy {
	case LossyOff, LossyLight, LossyMedium, LossyStrong:
	default:
		return fmt.Errorf(lang.T("%w: neznámá úroveň komprese %q (možnosti: light, medium, strong)", "%w: unknown compression level %q (possible: light, medium, strong)"), ErrBadOptions, string(o.Lossy))
	}
	if o.CRF < 0 || o.CRF > 51 {
		return fmt.Errorf(lang.T("%w: CRF musí být 1 až 51", "%w: CRF must be 1 to 51"), ErrBadOptions)
	}
	switch o.Audio {
	case "", AudioFLAC, AudioAAC, AudioNone:
	default:
		return fmt.Errorf(lang.T("%w: neznámý zvuk %q (možnosti: flac, aac, none)", "%w: unknown sound %q (possible: flac, aac, none)"), ErrBadOptions, string(o.Audio))
	}
	return nil
}

// Reencodes říká, zda se obraz znovu kóduje, což vytíží celý počítač.
func (o Options) Reencodes() bool { return o.crf() != 0 }

// crf vrátí výsledné CRF, 0 znamená bez ztráty. Číselné CRF má přednost před Lossy.
func (o Options) crf() int {
	if o.CRF != 0 {
		return o.CRF
	}
	switch o.Lossy {
	case LossyLight:
		return 26
	case LossyMedium:
		return 28
	case LossyStrong:
		return 32
	}
	if o.Plus {
		return 28
	}
	if o.VCA { // čáry se bez nového kódování vložit nedají
		return 26
	}
	return 0
}

func (o Options) audio() Audio {
	if o.Audio == "" {
		return AudioFLAC
	}
	return o.Audio
}

// OutputKey převede cestu na podobu, podle které jde poznat stejný výstupní soubor.
func OutputKey(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	return path
}

// OutputPath vrátí cestu výstupu pro daný vstup a volby. Formát obrazu si zjistí ze vstupu.
func OutputPath(input string, opts Options) string {
	dir := opts.OutputDir
	if dir == "" {
		dir = filepath.Dir(input)
	}
	base := filepath.Base(input)
	name := strings.TrimSuffix(base, filepath.Ext(base)) + "_h265"
	if !opts.Reencodes() && hik.Probe(input) == hik.H264 {
		name = strings.TrimSuffix(name, "5") + "4"
	}
	if opts.Plus {
		name += "plus"
	}
	if opts.VCA {
		name += "_vca"
	}
	if crf := opts.crf(); crf != 0 {
		name += fmt.Sprintf("_crf%d", crf)
	}
	return filepath.Join(dir, name+".mp4")
}
