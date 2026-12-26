// Package convert převádí nahrávky do MP4 pomocí hik a externího ffmpeg.
package convert

import (
	"time"

	"github.com/outrider007/hikconv/internal/lang"
)

var (
	ErrFFmpegMissing = lang.NewError("nenašel jsem ffmpeg a ffprobe (hledám vedle programu a v PATH)", "ffmpeg and ffprobe were not found (looked next to the program and in PATH)")
	ErrOutputExists  = lang.NewError("výstupní soubor už existuje (přepsání povolí force)", "the output file already exists (force allows replacing it)")
	ErrBadOptions    = lang.NewError("neplatná kombinace voleb", "invalid options")
	ErrVerify        = lang.NewError("kontrola výstupu selhala", "the check of the output failed")
)

type Audio string

const (
	AudioFLAC Audio = "flac"
	AudioAAC  Audio = "aac"
	AudioNone Audio = "none"
)

// Lossy je úroveň ztrátové komprese; prázdná hodnota znamená bez ztráty.
type Lossy string

const (
	LossyOff    Lossy = ""
	LossyLight  Lossy = "light"  // CRF 26
	LossyMedium Lossy = "medium" // CRF 28
	LossyStrong Lossy = "strong" // CRF 32
)

type Options struct {
	Key       string         // šifrovací klíč, může být prázdný u nešifrovaných nahrávek
	OutputDir string         // prázdné = vedle originálu
	Lossy     Lossy          // prázdné = bez ztráty
	CRF       int            // 0 = podle Lossy; jinak 1–51 a zapíná ztrátový režim
	Plus      bool           // dlouhé GOP; bez Lossy/CRF znamená LossyMedium
	VCA       bool           // vykreslit čáry detekce; bez Lossy/CRF/Plus znamená LossyLight
	Audio     Audio          // prázdné = AudioFLAC
	Camera    string         // název kamery do údajů o videu; prázdné = podle názvu souboru
	Location  *time.Location // zóna času v názvu souboru; nil = time.Local
	Force     bool           // přepsat existující výstup
}

// Progress se volá průběžně, nejvýš několikrát za sekundu.
type Progress struct {
	Fraction float64 // 0–1, odhad podle přečtených bajtů vstupu
	Frames   int     // zpracované snímky podle ffmpeg, 0 = neznámé
}

type Result struct {
	Input      string    `json:"input"`
	Output     string    `json:"output"`
	InputSize  int64     `json:"input_size"`
	OutputSize int64     `json:"output_size"`
	Frames     int       `json:"frames"`
	Duration   float64   `json:"duration_seconds"`
	Lossy      bool      `json:"lossy"`
	RecordedAt time.Time `json:"recorded_at,omitzero"`
	Camera     string    `json:"camera,omitempty"`
	Warnings   []string  `json:"warnings,omitempty"`
}

// Implementace (convert.go):
//
//	func Convert(ctx context.Context, input string, opts Options, progress func(Progress)) (Result, error)
//	func (o Options) Validate() error
//	func OutputPath(input string, opts Options) string
//	func (o Options) Reencodes() bool
//	func FindRecordings(ctx context.Context, paths []string) ([]string, error)  // soubory i složky (rekurzivně), jen nahrávky podle hik.IsRecording, seřazené;
//	                                                       // s *UnreadableError vrací i to, co našla
//	func CameraName(filename string) string
//	func RecordedAt(filename string, loc *time.Location) (time.Time, bool)
