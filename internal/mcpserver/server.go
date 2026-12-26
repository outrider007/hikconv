// Package mcpserver zpřístupňuje převod nahrávek jako lokální MCP server přes stdio.
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/outrider007/hikconv/internal/convert"
	"github.com/outrider007/hikconv/internal/lang"
)

// cleanupTimeout omezuje čekání na úklid po zrušení úloh při ukončení.
const cleanupTimeout = 3 * time.Second

// Texty, které čte jen Claude, jsou anglicky; uživateli odpovídá v jeho jazyce.
const instructions = `Converts encrypted recordings from Hikvision cameras (NVR) to ordinary MP4. Never changes or deletes the originals.
Works only in the allowed folders. When the user turned on access to all folders, any folder on the drives of this computer works too: ask which folder to use instead of searching whole drives.
Steps: list_recordings finds recordings, start_conversion converts them in the background and returns a job_id at once, job_status shows the progress and the results. A conversion can take tens of minutes; do not keep polling the status, tell the user they can ask later.
The default mode lossless keeps the picture unchanged. Lossy modes encode the picture again: the file is smaller but it takes much longer; use them only when the user wants them. The same goes for vca, which draws the detection lines into the picture.
Every output says Hikvision as the maker and the camera name as the model, so photo apps such as Immich can filter by them. When a recording has no camera in the list, its file name does not contain it: ask the user which camera it is and pass it as camera. That name applies to the whole job, so start a separate job for each camera. Outputs made by an older version lack these details: offer to convert them again, with force only when the user agrees.
Pass on every warning about a recording: it can mean that a part of it is missing.
The encryption key is set outside the chat (in the settings of the extension or in the .env file). Never ask for it in the chat.
Talk to the user in their language, whatever the language of the messages from the tools.`

// Converter odděluje server od skutečného převodu, aby šel testovat bez ffmpeg.
type Converter interface {
	Find(ctx context.Context, paths []string) ([]string, error)
	OutputPath(input string, opts convert.Options) string
	Convert(ctx context.Context, input string, opts convert.Options, progress func(convert.Progress)) (convert.Result, error)
}

type Config struct {
	AllowedDirs []string // jediná místa, odkud se čte a kam se zapisuje
	AllFolders  bool     // povolit i všechny ostatní složky na discích počítače
	Key         string
	Location    *time.Location // nil = time.Local
	Version     string
	Converter   Converter
}

type Server struct {
	mcp  *mcp.Server
	cfg  Config
	red  redactor
	jobs *jobs
	stop context.CancelFunc
}

// NewServer připraví server a spustí frontu úloh. Zrušení ctx zruší i úlohy.
func NewServer(ctx context.Context, cfg Config) (*Server, error) {
	if cfg.Converter == nil {
		return nil, errors.New("missing Converter")
	}
	if cfg.Location == nil {
		cfg.Location = time.Local
	}
	dirs, err := cleanDirs(cfg.AllowedDirs)
	if err != nil {
		return nil, err
	}
	cfg.AllowedDirs = dirs

	ctx, stop := context.WithCancel(ctx)
	s := &Server{cfg: cfg, red: newRedactor(cfg.Key), stop: stop}
	s.jobs = startJobs(ctx, cfg.Converter, dirs, cfg.AllFolders)
	s.mcp = mcp.NewServer(
		&mcp.Implementation{Name: "hikconv", Title: lang.T("hikconv – převod kamerových nahrávek", "hikconv – camera recordings to MP4"), Version: cfg.Version},
		&mcp.ServerOptions{Instructions: instructions, Capabilities: &mcp.ServerCapabilities{}})
	s.addTools()
	s.mcp.AddReceivingMiddleware(s.red.middleware)
	return s, nil
}

// Connect připojí klienta; pro stdio slouží Run.
func (s *Server) Connect(ctx context.Context, t mcp.Transport) (*mcp.ServerSession, error) {
	return s.mcp.Connect(ctx, t, nil)
}

// Close zruší všechny úlohy a krátce počká, až po sobě uklidí.
func (s *Server) Close() error {
	s.stop()
	select {
	case <-s.jobs.stopped:
		return nil
	case <-time.After(cleanupTimeout):
		return lang.NewError("převod se nestihl včas ukončit", "the conversion did not stop in time")
	}
}

// Run obsluhuje klienta na stdin a stdout, dokud klient spojení nezavře nebo neskončí ctx.
func Run(ctx context.Context, cfg Config) error {
	stdout := os.Stdout
	// Stdout patří jen protokolu; případný zbloudilý výpis odjinud půjde na stderr.
	os.Stdout = os.Stderr
	defer func() { os.Stdout = stdout }()
	return serve(ctx, cfg, os.Stdin, stdout)
}

func serve(ctx context.Context, cfg Config, in io.Reader, out io.Writer) error {
	s, err := NewServer(ctx, cfg)
	if err != nil {
		return newRedactor(cfg.Key).err(err)
	}
	inputEnded := make(chan struct{})
	transport := &mcp.IOTransport{
		// Úlohy se ruší hned při konci vstupu, ne až SDK dokončí rozdělaná volání: Claude Code
		// na Windows zabije proces už 300 ms po zavření stdin.
		Reader: io.NopCloser(&watchedReader{r: in, onEnd: func() { s.stop(); close(inputEnded) }}),
		Writer: nopWriteCloser{out},
	}
	result := make(chan error, 1)
	go func() { result <- s.mcp.Run(ctx, transport) }()

	select {
	case err = <-result:
	case <-inputEnded:
	case <-ctx.Done():
	}
	closeErr := s.Close()
	if err == nil {
		// Rozdělané volání nemusí skončit hned, konec programu na něj nesmí čekat.
		select {
		case err = <-result:
		case <-time.After(time.Second):
		}
	}
	if ctx.Err() != nil {
		err = nil
	}
	return s.red.err(errors.Join(err, closeErr))
}

type watchedReader struct {
	r     io.Reader
	once  sync.Once
	onEnd func()
}

func (w *watchedReader) Read(p []byte) (int, error) {
	n, err := w.r.Read(p)
	if err != nil {
		w.once.Do(w.onEnd)
	}
	return n, err
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

// findRecordings vrátí nahrávky, které po rozbalení odkazů leží v povolených složkách,
// a počet těch, které leží mimo ně.
// Nepřístupné soubory vrací zvlášť, aby kvůli nim nešlo přijít o ostatní nálezy.
func (s *Server) findRecordings(ctx context.Context, a allowed, paths []string) (files []string, outside int, unreadable []string, err error) {
	seen := map[string]bool{}
	var errs []error
	for _, p := range paths {
		if err := ctx.Err(); err != nil {
			return nil, 0, nil, err
		}
		real, err := a.existing(p)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		found, err := s.cfg.Converter.Find(ctx, []string{real})
		if u, ok := errors.AsType[*convert.UnreadableError](err); ok {
			unreadable = append(unreadable, u.Paths...)
		} else if err != nil {
			errs = append(errs, fmt.Errorf(lang.T("prohledávání %q: %w", "searching %q: %w"), p, err))
			continue
		}
		if len(found) == 0 && err == nil {
			errs = append(errs, fmt.Errorf(lang.T("%q: žádná nahrávka z Hikvision", "%q: no Hikvision recording"), p))
		}
		for _, f := range found {
			f, err := a.existing(f)
			if err != nil {
				outside++
				continue
			}
			if !seen[f] {
				seen[f] = true
				files = append(files, f)
			}
		}
	}
	return files, outside, unreadable, errors.Join(errs...)
}
