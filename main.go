// Program hikconv převádí nahrávky z Hikvision NVR do běžného MP4.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // Windows nemá databázi časových zón, kterou Go umí číst

	"github.com/outrider007/hikconv/internal/convert"
	"github.com/outrider007/hikconv/internal/lang"
	"github.com/outrider007/hikconv/internal/mcpserver"
)

var version = "0.2.0"

func usage() string {
	return lang.T(`hikconv – převod nahrávek z Hikvision NVR do běžného MP4

Použití:
  hikconv [volby] soubor|složka ...
  hikconv mcp [--env SOUBOR] [--tz ZÓNA] [--all-folders] složka ...    server pro ovládání z Claude

Bez voleb se obraz jen odšifruje a přebalí, kvalita se nezmění.

Volby:
  -o SLOŽKA                    kam ukládat (výchozí: vedle originálu)
  --lossy light|medium|strong  ztrátová komprese (CRF 26 / 28 / 32)
  --crf N                      ztrátová komprese s vlastním CRF (1–51, víc = menší soubor)
  --plus                       úsporný režim: méně klíčových snímků (sám zapne --lossy medium)
  --vca                        vykreslit do obrazu čáry a oblasti detekce (sám zapne --lossy light)
  --audio flac|aac|none        zvuk (výchozí: flac, bez ztráty)
  --camera NÁZEV               název kamery do údajů o videu (výchozí: podle názvu souboru)
  --tz ZÓNA                    časová zóna nahrávek, např. Europe/Prague (výchozí: podle systému)
  --env SOUBOR                 soubor s klíčem (výchozí: .env zde, pak vedle programu)
  --force                      přepsat už existující výstup
  --json                       výsledek jako JSON na standardní výstup
  --version                    verze programu

Claude smí jen do složek uvedených za mcp. S --all-folders smí do všech složek počítače, na Windows kromě síťových.

Jazyk hlášení je podle systému, jinak ho určí proměnná prostředí HIKCONV_LANG (cs nebo en).
Šifrovací klíč patří do .env jako SIFROVACI_KLIC=... nebo do stejnojmenné proměnné prostředí.
Návratový kód: 0 v pořádku, 1 něco se nepovedlo, 2 špatné použití.
`, `hikconv – converts Hikvision NVR recordings to ordinary MP4

Usage:
  hikconv [options] file|folder ...
  hikconv mcp [--env FILE] [--tz ZONE] [--all-folders] folder ...    server for control by Claude

Without options the picture is only decrypted and repackaged, the quality does not change.

Options:
  -o FOLDER                    where to save (default: next to the original)
  --lossy light|medium|strong  lossy compression (CRF 26 / 28 / 32)
  --crf N                      lossy compression with your own CRF (1–51, more = smaller file)
  --plus                       space saving mode: fewer key frames (turns on --lossy medium)
  --vca                        draw the detection lines and areas into the picture (turns on --lossy light)
  --audio flac|aac|none        sound (default: flac, lossless)
  --camera NAME                camera name for the video details (default: from the file name)
  --tz ZONE                    time zone of the recordings, e.g. Europe/Prague (default: of the system)
  --env FILE                   file with the key (default: .env here, then next to the program)
  --force                      replace an existing output
  --json                       result as JSON on the standard output
  --version                    version of the program

Claude may use only the folders given after mcp. With --all-folders it may use every folder of the computer, on Windows except network ones.

Messages are in Czech on a Czech system, otherwise in English; the environment variable HIKCONV_LANG (cs or en) overrides it.
The encryption key belongs in .env as SIFROVACI_KLIC=... or in the environment variable of the same name.
Exit code: 0 all is well, 1 something failed, 2 wrong usage.
`)
}

func main() {
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) { // nohup má převod nechat běžet i po zavření terminálu
		signals = append(signals, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(context.Background(), signals...)
	// Zavřená roura (třeba „| head“) by jinak program ukončila dřív, než po sobě uklidí.
	signal.Ignore(syscall.SIGPIPE)
	args, err := fixArgs(os.Args[1:], runtime.GOOS == "windows")
	var code int
	if err != nil {
		fmt.Fprintln(os.Stderr, lang.T("Chyba:", "Error:"), err)
		code = 2
	} else if len(args) > 0 && args[0] == "mcp" {
		code = runMCP(ctx, args[1:])
	} else {
		code = runCLI(ctx, args, os.Stdout, os.Stderr)
	}
	stop()
	os.Exit(code)
}

// fixArgs napraví cesty v uvozovkách zakončené zpětným lomítkem. Windows v "složka\" bere \"
// jako uvozovku uvnitř cesty, a když za ní něco následuje, připojí k ní i další argumenty.
func fixArgs(args []string, windows bool) ([]string, error) {
	if !windows {
		return args, nil
	}
	fixed := make([]string, len(args))
	for i, arg := range args {
		path, quoted := strings.CutSuffix(arg, `"`)
		if strings.Contains(path, `"`) {
			return nil, fmt.Errorf(lang.T(`uvozovka uprostřed cesty: %s
Cesta v uvozovkách nesmí končit zpětným lomítkem. Místo "D:\Moje kamery\" napiš "D:\Moje kamery".`,
				`quotation mark inside a path: %s
A path in quotes must not end with a backslash. Instead of "D:\My cameras\" write "D:\My cameras".`), arg)
		}
		if quoted {
			path += `\`
		}
		fixed[i] = path
	}
	return fixed, nil
}

func runCLI(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("hikconv", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var (
		opts                convert.Options
		lossy, audio        string
		tz, envFile         string
		asJSON, showVersion bool
	)
	fs.StringVar(&opts.OutputDir, "o", "", "")
	fs.StringVar(&lossy, "lossy", "", "")
	fs.IntVar(&opts.CRF, "crf", 0, "")
	fs.BoolVar(&opts.Plus, "plus", false, "")
	fs.BoolVar(&opts.VCA, "vca", false, "")
	fs.StringVar(&audio, "audio", string(convert.AudioFLAC), "")
	fs.StringVar(&opts.Camera, "camera", "", "")
	fs.StringVar(&tz, "tz", "", "")
	fs.StringVar(&envFile, "env", "", "")
	fs.BoolVar(&opts.Force, "force", false, "")
	fs.BoolVar(&asJSON, "json", false, "")
	fs.BoolVar(&showVersion, "version", false, "")

	fail := func(err error) int {
		fmt.Fprintln(stderr, lang.T("Chyba:", "Error:"), err)
		return 2
	}
	paths, err := parseMixed(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(stdout, usage())
		return 0
	}
	if err != nil {
		return fail(fmt.Errorf(lang.T("%w (nápověda: hikconv --help)", "%w (help: hikconv --help)"), err))
	}
	if showVersion {
		fmt.Fprintln(stdout, "hikconv", version)
		return 0
	}
	if len(paths) == 0 {
		fmt.Fprint(stderr, usage())
		return 2
	}

	opts.Lossy, opts.Audio = convert.Lossy(lossy), convert.Audio(audio)
	if opts.Location, err = loadLocation(tz); err != nil {
		return fail(err)
	}
	if opts.Key, err = loadKey(envFile, stderr); err != nil {
		return fail(err)
	}
	// Nula ve volbách znamená „nezadáno“, výslovná by proto tiše vypnula kompresi.
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "crf" && opts.CRF == 0 {
			opts.CRF = -1
		}
	})
	if err := opts.Validate(); err != nil {
		return fail(err)
	}
	files, err := convert.FindRecordings(ctx, paths)
	unreadable, partial := errors.AsType[*convert.UnreadableError](err)
	interrupted := err != nil && ctx.Err() != nil
	if err != nil && !partial && !interrupted {
		return fail(err)
	}
	if err := sameOutputs(files, opts); err != nil {
		return fail(err)
	}

	report := struct {
		Results []convert.Result `json:"results"`
		Skipped []fileNote       `json:"skipped"`
		Errors  []fileNote       `json:"errors"`
	}{[]convert.Result{}, []fileNote{}, []fileNote{}}

	if partial {
		for _, path := range unreadable.Paths {
			fmt.Fprintln(stderr, lang.T("CHYBA: nejde přečíst", "ERROR: cannot read"), path)
			report.Errors = append(report.Errors, fileNote{path, lang.T("nejde přečíst", "cannot be read")})
		}
	}
	if interrupted {
		fmt.Fprintln(stderr, lang.T("Hledání nahrávek bylo přerušeno, nic se nepřevedlo.", "The search for recordings was interrupted, nothing was converted."))
		for _, path := range paths {
			report.Errors = append(report.Errors, fileNote{path, lang.T("nezpracováno, hledání bylo přerušeno", "not processed, the search was interrupted")})
		}
	} else if len(files) == 0 {
		fmt.Fprintln(stderr, lang.T("Nenašel jsem žádné nahrávky z Hikvision.", "No Hikvision recordings were found."))
	}
	live := isTerminal(stderr)
	for i, file := range files {
		if ctx.Err() != nil {
			for _, rest := range files[i:] {
				report.Errors = append(report.Errors, fileNote{rest, lang.T("nezpracováno, převod byl přerušen", "not processed, the conversion was interrupted")})
			}
			break
		}
		fmt.Fprintf(stderr, "[%d/%d] %s\n", i+1, len(files), file)
		progress := func(p convert.Progress) {
			if live {
				fmt.Fprintf(stderr, "\r  %3.0f %%", p.Fraction*100)
			}
		}
		res, err := convert.Convert(ctx, file, opts, progress)
		if live {
			fmt.Fprint(stderr, "\r         \r")
		}
		switch {
		case errors.Is(err, convert.ErrOutputExists):
			fmt.Fprintln(stderr, lang.T("  přeskočeno, výstup už existuje (přepsat: --force)", "  skipped, the output already exists (replace it: --force)"))
			report.Skipped = append(report.Skipped, fileNote{file, err.Error()})
		case err != nil:
			fmt.Fprintln(stderr, lang.T("  CHYBA:", "  ERROR:"), err)
			report.Errors = append(report.Errors, fileNote{file, err.Error()})
		default:
			fmt.Fprintf(stderr, "  → %s (%s → %s, %+d %%)\n", res.Output,
				formatSize(res.InputSize), formatSize(res.OutputSize),
				int(math.Round(100*(float64(res.OutputSize)/float64(res.InputSize)-1))))
			for _, w := range res.Warnings {
				fmt.Fprintln(stderr, lang.T("  Pozor:", "  Warning:"), w)
			}
			report.Results = append(report.Results, res)
		}
	}
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		if err := enc.Encode(report); err != nil {
			return 1
		}
	}
	if len(report.Errors) > 0 || ctx.Err() != nil {
		return 1
	}
	return 0
}

// sameOutputs odmítne nahrávky, které by se uložily pod stejným názvem: jedna by se
// přeskočila, nebo by s --force přepsala druhou.
func sameOutputs(files []string, opts convert.Options) error {
	from := map[string]string{}
	for _, file := range files {
		key := convert.OutputKey(convert.OutputPath(file, opts))
		if other, taken := from[key]; taken {
			return fmt.Errorf(lang.T("%s a %s by se uložily do stejného souboru; převeď je zvlášť do různých složek (-o)",
				"%s and %s would be saved to the same file; convert them separately into different folders (-o)"), other, file)
		}
		from[key] = file
	}
	return nil
}

type fileNote struct {
	Input  string `json:"input"`
	Reason string `json:"reason"`
}

func runMCP(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("hikconv mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	tz := fs.String("tz", "", "")
	envFile := fs.String("env", "", "")
	// Rozšíření v Claude Desktop předává přepínač proměnnou; nevyplněný je nerozvinutý text ${…}.
	allFolders, _ := strconv.ParseBool(os.Getenv("HIKCONV_ALL_FOLDERS"))
	fs.BoolVar(&allFolders, "all-folders", allFolders, "")
	dirs, err := parseMixed(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(os.Stderr, usage())
		return 0
	}
	cfg := mcpserver.Config{AllowedDirs: dirs, AllFolders: allFolders, Version: version, Converter: converter{}}
	if err == nil {
		cfg.Location, err = loadLocation(*tz)
	}
	if err == nil {
		cfg.Key, err = loadKey(*envFile, os.Stderr)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, lang.T("Chyba:", "Error:"), err)
		return 2
	}
	if err := mcpserver.Run(ctx, cfg); err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, lang.T("Chyba:", "Error:"), err)
		return 1
	}
	return 0
}

// converter napojuje MCP server na balíček convert.
type converter struct{}

func (converter) Find(ctx context.Context, paths []string) ([]string, error) {
	return convert.FindRecordings(ctx, paths)
}

func (converter) OutputPath(input string, opts convert.Options) string {
	return convert.OutputPath(input, opts)
}

func (converter) Convert(ctx context.Context, input string, opts convert.Options, progress func(convert.Progress)) (convert.Result, error) {
	return convert.Convert(ctx, input, opts, progress)
}

// parseMixed dovolí psát volby i za názvy souborů, což balíček flag sám neumí.
func parseMixed(fs *flag.FlagSet, args []string) ([]string, error) {
	var paths []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return paths, nil
		}
		if used := len(args) - len(rest); used > 0 && args[used-1] == "--" {
			return append(paths, rest...), nil
		}
		paths = append(paths, rest[0])
		args = rest[1:]
	}
}

func loadLocation(name string) (*time.Location, error) {
	if name == "" {
		return time.Local, nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf(lang.T("neznámá časová zóna %q (příklad: Europe/Prague)", "unknown time zone %q (example: Europe/Prague)"), name)
	}
	return loc, nil
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func formatSize(n int64) string {
	if n >= 1e9 {
		return lang.Decimal(fmt.Sprintf("%.2f GB", float64(n)/1e9))
	}
	return lang.Decimal(fmt.Sprintf("%.1f MB", float64(n)/1e6))
}
