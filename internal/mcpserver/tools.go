package mcpserver

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/outrider007/hikconv/internal/convert"
	"github.com/outrider007/hikconv/internal/lang"
)

const (
	defaultLimit = 50
	maxLimit     = 200
)

type listInput struct {
	Folder string `json:"folder,omitempty" jsonschema:"full path of a folder, searched with its subfolders; without it the folders picked by the user (allowed_folders) are searched, never the whole computer"`
	Limit  int    `json:"limit,omitempty" jsonschema:"how many recordings to return, 50 by default"`
	Offset int    `json:"offset,omitempty" jsonschema:"how many recordings to skip from the start"`
}

type recording struct {
	Path            string   `json:"path"`
	Size            int64    `json:"size" jsonschema:"bytes"`
	RecordedAt      string   `json:"recorded_at,omitempty" jsonschema:"start of the recording by its file name"`
	Camera          string   `json:"camera,omitempty" jsonschema:"camera name by the file name; missing when the file name does not contain it"`
	ModifiedAt      string   `json:"modified_at"`
	OutputExists    bool     `json:"output_exists" jsonschema:"a converted MP4 (of any mode) is already next to the original"`
	ExistingOutputs []string `json:"existing_outputs,omitempty"`
}

type listOutput struct {
	AllowedFolders []string    `json:"allowed_folders"`
	AllFolders     bool        `json:"all_folders,omitempty" jsonschema:"the user allowed every folder on the drives of this computer, not only the allowed ones"`
	Total          int         `json:"total" jsonschema:"number of all recordings found"`
	Recordings     []recording `json:"recordings"`
	NextOffset     int         `json:"next_offset,omitempty" jsonschema:"offset of the next page; missing when nothing is left"`
	Warnings       []string    `json:"warnings,omitempty"`
}

type startInput struct {
	Paths        []string `json:"paths" jsonschema:"full paths of recordings or folders (a folder includes its subfolders)"`
	Mode         string   `json:"mode,omitempty" jsonschema:"lossless (default) keeps the picture unchanged; light, medium and strong encode it again into a smaller file, strong is the smallest with the lowest quality"`
	CRF          int      `json:"crf,omitempty" jsonschema:"quality of the lossy compression 1–51, more means a smaller file and a worse picture; overrides the level from mode"`
	Plus         bool     `json:"plus,omitempty" jsonschema:"space saving mode with fewer key frames: smaller file, slower seeking; always lossy, same as medium unless another level is given"`
	VCA          bool     `json:"vca,omitempty" jsonschema:"draw the detection lines and areas set in the camera (VCA) into the picture; only when the user asks for them; always lossy, same as light unless another level is given; fails for recordings without lines"`
	Audio        string   `json:"audio,omitempty" jsonschema:"sound: flac (default, lossless), aac (plays everywhere) or none"`
	Camera       string   `json:"camera,omitempty" jsonschema:"camera name written into the video details, Immich shows it as the camera model; applies to all the given paths; without it the name is taken from the file name"`
	OutputFolder string   `json:"output_folder,omitempty" jsonschema:"full path of the output folder, created when needed; without it the output is saved next to the original"`
	Force        bool     `json:"force,omitempty" jsonschema:"replace an existing output; only when the user explicitly asks for it"`
}

type statusInput struct {
	JobID string `json:"job_id,omitempty" jsonschema:"the job to show; without it all jobs are listed, without their files"`
}

type statusOutput struct {
	Jobs []jobView `json:"jobs"`
}

type cancelInput struct {
	JobID string `json:"job_id"`
}

func (s *Server) addTools() {
	no, yes := false, true

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "list_recordings",
		Title:       lang.T("Seznam nahrávek", "List recordings"),
		Description: "Finds Hikvision recordings in the allowed folders and shows their size, date and whether they are already converted.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, DestructiveHint: &no, OpenWorldHint: &no},
		InputSchema: schema[listInput](func(p map[string]*jsonschema.Schema) {
			limits(p["limit"], 1, maxLimit)
			p["offset"].Minimum = jsonschema.Ptr(0.0)
		}),
	}, s.listRecordings)

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:  "start_conversion",
		Title: lang.T("Spustit převod", "Start conversion"),
		Description: "Converts recordings to MP4 in the background and returns a job_id at once. By default without loss of quality, with FLAC sound. " +
			"Files are processed one at a time, other jobs wait in a queue. The originals stay unchanged.",
		// Destruktivní kvůli force, které přepíše dřívější výstup.
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &yes, OpenWorldHint: &no},
		InputSchema: schema[startInput](func(p map[string]*jsonschema.Schema) {
			p["paths"].Types, p["paths"].Type = nil, "array"
			p["paths"].MinItems = jsonschema.Ptr(1)
			p["mode"].Enum = []any{"lossless", string(convert.LossyLight), string(convert.LossyMedium), string(convert.LossyStrong)}
			p["audio"].Enum = []any{string(convert.AudioFLAC), string(convert.AudioAAC), string(convert.AudioNone)}
			limits(p["crf"], 1, 51)
		}),
	}, s.startConversion)

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "job_status",
		Title:       lang.T("Stav převodu", "Conversion status"),
		Description: "Shows the state and progress of a job, the result of each file, warnings and errors. Without job_id lists all jobs from the newest.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, DestructiveHint: &no, OpenWorldHint: &no},
	}, s.jobStatus)

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "cancel_job",
		Title:       lang.T("Zrušit převod", "Cancel conversion"),
		Description: "Cancels a running or waiting job. The unfinished file is discarded, finished outputs and the originals stay.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &yes, IdempotentHint: true, OpenWorldHint: &no},
	}, s.cancelJob)
}

func (s *Server) listRecordings(ctx context.Context, _ *mcp.CallToolRequest, in listInput) (*mcp.CallToolResult, listOutput, error) {
	var out listOutput
	a, err := openAllowed(s.cfg.AllowedDirs, s.cfg.AllFolders)
	if err != nil {
		return nil, out, err
	}
	paths := a.real
	if in.Folder != "" {
		if _, err := a.existing(in.Folder); err != nil {
			return nil, out, err
		}
		paths = []string{in.Folder}
	} else if len(paths) == 0 {
		return nil, out, lang.NewError("povolené jsou všechny složky, ale žádná není vybraná; napiš, kterou prohledat",
			"all folders are allowed, but none is picked; say which one to search")
	}
	files, outside, unreadable, err := s.findRecordings(ctx, a, paths)
	if ctx.Err() != nil {
		return nil, out, ctx.Err()
	}
	out = listOutput{AllowedFolders: a.given, AllFolders: a.all, Total: len(files), Recordings: []recording{}}
	if err != nil {
		out.Warnings = append(out.Warnings, err.Error())
	}
	out.Warnings = append(out.Warnings, unreadableWarnings(unreadable)...)
	if n := len(a.given) - len(a.real); n > 0 {
		out.Warnings = append(out.Warnings, fmt.Sprintf(lang.T("nedostupné povolené složky: %d", "allowed folders that are not available: %d"), n))
	}
	if outside > 0 {
		out.Warnings = append(out.Warnings, fmt.Sprintf(lang.T("vynechané odkazy mimo povolené složky: %d", "links outside the allowed folders left out: %d"), outside))
	}

	if in.Limit == 0 {
		in.Limit = defaultLimit
	}
	start := min(in.Offset, len(files))
	end := min(start+in.Limit, len(files))
	dirs := map[string][]os.DirEntry{}
	for _, f := range files[start:end] {
		info, err := os.Stat(f)
		if err != nil {
			out.Warnings = append(out.Warnings, err.Error())
			continue
		}
		r := recording{Path: f, Size: info.Size(), ModifiedAt: info.ModTime().In(s.cfg.Location).Format(time.RFC3339), Camera: convert.CameraName(f)}
		if t, ok := convert.RecordedAt(filepath.Base(f), s.cfg.Location); ok {
			r.RecordedAt = t.Format(time.RFC3339)
		}
		r.ExistingOutputs = s.existingOutputs(f, dirs)
		r.OutputExists = len(r.ExistingOutputs) > 0
		out.Recordings = append(out.Recordings, r)
	}
	if end < len(files) {
		out.NextOffset = end
	}
	return nil, out, nil
}

// existingOutputs najde vedle originálu výstupy všech režimů i s vlastním CRF. V dirs si pamatuje už přečtené složky.
func (s *Server) existingOutputs(input string, dirs map[string][]os.DirEntry) []string {
	dir, name := filepath.Split(input)
	name = strings.TrimSuffix(name, filepath.Ext(name))
	entries, ok := dirs[dir]
	if !ok {
		entries, _ = os.ReadDir(dir)
		dirs[dir] = entries
	}
	var found []string
	for _, e := range entries {
		n := e.Name()
		if (strings.HasPrefix(n, name+"_h264") || strings.HasPrefix(n, name+"_h265")) && strings.HasSuffix(n, ".mp4") && !strings.HasSuffix(n, ".part.mp4") {
			found = append(found, dir+n)
		}
	}
	return found
}

func (s *Server) startConversion(ctx context.Context, _ *mcp.CallToolRequest, in startInput) (*mcp.CallToolResult, jobView, error) {
	fail := func(err error) (*mcp.CallToolResult, jobView, error) { return nil, jobView{}, err }

	if in.Mode == "lossless" && (in.CRF > 0 || in.Plus || in.VCA) {
		return fail(lang.NewError("crf, plus a vca znamenají ztrátovou kompresi, nejdou spojit s mode lossless",
			"crf, plus and vca mean lossy compression, they cannot be combined with mode lossless"))
	}
	opts := convert.Options{
		Key: s.cfg.Key, CRF: in.CRF, Plus: in.Plus, VCA: in.VCA, Audio: convert.Audio(in.Audio), Camera: in.Camera,
		Location: s.cfg.Location, Force: in.Force,
	}
	if in.Mode != "lossless" {
		opts.Lossy = convert.Lossy(in.Mode)
	}
	if opts.Audio == "" {
		opts.Audio = convert.AudioFLAC
	}

	a, err := openAllowed(s.cfg.AllowedDirs, s.cfg.AllFolders)
	if err != nil {
		return fail(err)
	}
	if in.OutputFolder != "" {
		if opts.OutputDir, err = a.target(in.OutputFolder); err != nil {
			return fail(err)
		}
	}
	inputs, outside, unreadable, err := s.findRecordings(ctx, a, in.Paths)
	if err != nil {
		return fail(err)
	}
	if outside > 0 {
		return fail(fmt.Errorf(lang.T("%d nalezených nahrávek vede odkazem mimo povolené složky; vyber soubory jednotlivě",
			"%d of the recordings found are links outside the allowed folders; pick the files one by one"), outside))
	}

	if len(inputs) == 0 {
		return fail(&convert.UnreadableError{Paths: unreadable})
	}

	files := make([]fileView, 0, len(inputs))
	from := map[string]string{}
	for _, input := range inputs {
		output, err := a.target(s.cfg.Converter.OutputPath(input, opts))
		if err != nil {
			return fail(err)
		}
		if slices.Contains(inputs, output) {
			return fail(fmt.Errorf(lang.T("výstup by přepsal originál %q", "the output would replace the original %q"), output))
		}
		key := convert.OutputKey(output)
		if other, taken := from[key]; taken {
			return fail(fmt.Errorf(lang.T("%q a %q by se uložily do stejného souboru %q; převeď je zvlášť do různých složek",
				"%q and %q would be saved to the same file %q; convert them separately into different folders"), other, input, output))
		}
		from[key] = input
		files = append(files, fileView{Input: input, Output: output, State: stateQueued})
	}
	job, err := s.jobs.add(files, opts, unreadableWarnings(unreadable))
	return nil, job, err
}

func unreadableWarnings(paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	const shown = 20
	text := (&convert.UnreadableError{Paths: paths[:min(len(paths), shown)]}).Error()
	if n := len(paths) - shown; n > 0 {
		text += fmt.Sprintf(lang.T(" a dalších %d", " and %d more"), n)
	}
	return []string{text}
}

func (s *Server) jobStatus(_ context.Context, _ *mcp.CallToolRequest, in statusInput) (*mcp.CallToolResult, statusOutput, error) {
	if in.JobID == "" {
		return nil, statusOutput{s.jobs.list()}, nil
	}
	j, err := s.jobs.find(in.JobID)
	if err != nil {
		return nil, statusOutput{}, err
	}
	return nil, statusOutput{[]jobView{s.jobs.snapshot(j)}}, nil
}

func (s *Server) cancelJob(ctx context.Context, _ *mcp.CallToolRequest, in cancelInput) (*mcp.CallToolResult, jobView, error) {
	j, err := s.jobs.find(in.JobID)
	if err != nil {
		return nil, jobView{}, err
	}
	s.jobs.cancelJob(j)
	// Úklid bývá hotový hned, odpověď pak rovnou ukáže konečný stav.
	select {
	case <-j.done:
	case <-time.After(2 * time.Second):
	case <-ctx.Done():
	}
	return nil, s.jobs.snapshot(j), nil
}

func schema[T any](edit func(map[string]*jsonschema.Schema)) *jsonschema.Schema {
	s, err := jsonschema.For[T](nil)
	if err != nil {
		panic(err) // chyba v definici typu, odhalí ji každý test
	}
	edit(s.Properties)
	return s
}

func limits(s *jsonschema.Schema, low, high float64) {
	s.Minimum, s.Maximum = &low, &high
}
