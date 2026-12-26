package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/outrider007/hikconv/internal/convert"
	"github.com/outrider007/hikconv/internal/lang"
)

// Testy porovnávají česká znění hlášení, na jazyku počítače nesmí záležet.
func TestMain(m *testing.M) {
	lang.SetCzech(true)
	// Testy nesmí čekat na skutečné kódování, které na počítači zrovna běží.
	dir, err := os.MkdirTemp("", "hikconv")
	if err != nil {
		panic(err)
	}
	os.Setenv("XDG_CACHE_HOME", dir)
	os.Setenv("LocalAppData", dir)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// fake převádí okamžitě, pokud blokující kanál gate neříká jinak.
type fake struct {
	gate     chan struct{} // když není nil, převod čeká na zprávu nebo zrušení
	started  chan string
	findErr  error
	fail     func(input string) error
	warnings []string

	mu        sync.Mutex
	running   int
	maxAtOnce int
	cancelled []string
	opts      []convert.Options
}

func (f *fake) Find(_ context.Context, paths []string) ([]string, error) {
	if f.findErr != nil {
		return nil, f.findErr
	}
	var out []string
	for _, p := range paths {
		filepath.WalkDir(p, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(p, ".mp4") && !strings.Contains(p, "_h26") {
				out = append(out, p)
			}
			return nil
		})
	}
	return out, nil
}

func (f *fake) OutputPath(input string, o convert.Options) string {
	dir := o.OutputDir
	if dir == "" {
		dir = filepath.Dir(input)
	}
	name := strings.TrimSuffix(filepath.Base(input), ".mp4") + "_h265"
	if o.Lossy != "" {
		name += "_" + string(o.Lossy)
	}
	return filepath.Join(dir, name+".mp4")
}

func (f *fake) Convert(ctx context.Context, input string, o convert.Options, progress func(convert.Progress)) (convert.Result, error) {
	f.mu.Lock()
	f.running++
	f.maxAtOnce = max(f.maxAtOnce, f.running)
	f.opts = append(f.opts, o)
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.running--
		f.mu.Unlock()
	}()
	progress(convert.Progress{Fraction: 0.425, Frames: 77})
	if f.started != nil {
		f.started <- input
	}
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			f.mu.Lock()
			f.cancelled = append(f.cancelled, input)
			f.mu.Unlock()
			return convert.Result{}, ctx.Err()
		}
	}
	if f.fail != nil {
		if err := f.fail(input); err != nil {
			return convert.Result{}, err
		}
	}
	out := f.OutputPath(input, o)
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return convert.Result{}, err
	}
	if err := os.WriteFile(out, []byte("mp4"), 0o644); err != nil {
		return convert.Result{}, err
	}
	return convert.Result{Input: input, Output: out, InputSize: 4, OutputSize: 3, Frames: 100, Duration: 5, Warnings: f.warnings}, nil
}

type harness struct {
	t      *testing.T
	dir    string
	server *Server
	client *mcp.ClientSession
}

func connect(t *testing.T, cfg Config) *harness {
	t.Helper()
	dir := ""
	if len(cfg.AllowedDirs) > 0 {
		dir = cfg.AllowedDirs[0]
	}
	s, err := NewServer(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	ct, st := mcp.NewInMemoryTransports()
	if _, err := s.Connect(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	c, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(); s.Close() })
	return &harness{t, dir, s, c}
}

func newHarness(t *testing.T, f *fake, files ...string) *harness {
	t.Helper()
	dir := realDir(t)
	for _, name := range files {
		mkdir(t, filepath.Dir(filepath.Join(dir, name)))
		write(t, filepath.Join(dir, name))
	}
	return connect(t, Config{AllowedDirs: []string{dir}, Key: "tajne-heslo", Version: "1", Converter: f})
}

func realDir(t *testing.T) string {
	dir, err := realPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

type args = map[string]any

func (h *harness) raw(tool string, a args) *mcp.CallToolResult {
	h.t.Helper()
	res, err := h.client.CallTool(h.t.Context(), &mcp.CallToolParams{Name: tool, Arguments: a})
	if err != nil {
		h.t.Fatalf("%s: %v", tool, err)
	}
	return res
}

func (h *harness) ok(tool string, a args, out any) {
	h.t.Helper()
	res := h.raw(tool, a)
	if res.IsError {
		h.t.Fatalf("%s: %s", tool, text(res))
	}
	if err := json.Unmarshal([]byte(text(res)), out); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) refused(tool string, a args, want string) {
	h.t.Helper()
	res := h.raw(tool, a)
	if !res.IsError || !strings.Contains(text(res), want) {
		h.t.Errorf("%s(%v): chci chybu s %q, mám: %s", tool, a, want, text(res))
	}
}

func text(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		b.WriteString(c.(*mcp.TextContent).Text)
	}
	return b.String()
}

func (h *harness) start(a args) jobView {
	h.t.Helper()
	var j jobView
	h.ok("start_conversion", a, &j)
	return j
}

func (h *harness) status(id string) jobView {
	h.t.Helper()
	var out statusOutput
	h.ok("job_status", args{"job_id": id}, &out)
	return out.Jobs[0]
}

func (h *harness) waitFor(id string, states ...string) jobView {
	h.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if j := h.status(id); slices.Contains(states, j.State) {
			return j
		}
	}
	h.t.Fatalf("úloha %s není ve stavu %v: %+v", id, states, h.status(id))
	return jobView{}
}

func recv(t *testing.T, ch chan string) string {
	t.Helper()
	select {
	case s := <-ch:
		return s
	case <-time.After(5 * time.Second):
		t.Fatal("převod nezačal")
		return ""
	}
}

func TestToolList(t *testing.T) {
	h := newHarness(t, &fake{})
	res, err := h.client.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	type hints struct{ readOnly, destructive, idempotent bool }
	want := map[string]hints{
		"list_recordings":  {true, false, true},
		"start_conversion": {false, true, false},
		"job_status":       {true, false, true},
		"cancel_job":       {false, true, true},
	}
	if len(res.Tools) != len(want) {
		t.Errorf("nástrojů je %d", len(res.Tools))
	}
	for _, tool := range res.Tools {
		a := tool.Annotations
		if got := (hints{a.ReadOnlyHint, *a.DestructiveHint, a.IdempotentHint}); got != want[tool.Name] {
			t.Errorf("%s: %+v", tool.Name, got)
		}
		if tool.Description == "" || *a.OpenWorldHint {
			t.Errorf("%s: chybí popis nebo je openWorld", tool.Name)
		}
	}
}

func TestListRecordings(t *testing.T) {
	h := newHarness(t, &fake{}, "a.mp4", "b.mp4", "sub/c.mp4", "a_h265_medium.mp4", "sub/c_h264.mp4")
	var out listOutput
	h.ok("list_recordings", args{"limit": 2}, &out)
	if out.Total != 3 || len(out.Recordings) != 2 || out.NextOffset != 2 {
		t.Fatalf("%+v", out)
	}
	if r := out.Recordings[0]; !r.OutputExists || r.Size != 4 || r.ModifiedAt == "" {
		t.Errorf("a.mp4: %+v", r)
	}
	if out.Recordings[1].OutputExists {
		t.Error("b.mp4 ještě výstup nemá")
	}
	out = listOutput{}
	h.ok("list_recordings", args{"offset": 2}, &out)
	if len(out.Recordings) != 1 || out.NextOffset != 0 || !out.Recordings[0].OutputExists {
		t.Errorf("druhá stránka: %+v", out)
	}
	out = listOutput{}
	h.ok("list_recordings", args{"folder": filepath.Join(h.dir, "sub"), "offset": 99}, &out)
	if out.Total != 1 || len(out.Recordings) != 0 {
		t.Errorf("podsložka: %+v", out)
	}
}

func TestConversionSucceeds(t *testing.T) {
	f := &fake{warnings: []string{"poslední snímek byl neúplný"}}
	h := newHarness(t, f, "a.mp4", "b.mp4")
	outDir := filepath.Join(h.dir, "nova", "slozka")
	j := h.start(args{"paths": []string{h.dir}, "output_folder": outDir})
	if j.JobID == "" || j.FilesTotal != 2 || j.Mode != "lossless" {
		t.Fatalf("%+v", j)
	}
	j = h.waitFor(j.JobID, stateDone)
	if j.FilesDone != 2 || j.Percent != 100 || j.FinishedAt == "" {
		t.Errorf("%+v", j)
	}
	if r := j.Files[0]; r.Output != filepath.Join(outDir, "a_h265.mp4") || r.Frames != 100 || len(r.Warnings) != 1 {
		t.Errorf("%+v", r)
	}
	if _, err := os.Stat(j.Files[1].Output); err != nil {
		t.Error(err)
	}
	if o := f.opts[0]; o.Audio != convert.AudioFLAC || o.Lossy != convert.LossyOff || o.Force || o.Key != "tajne-heslo" {
		t.Error("nečekané výchozí volby")
	}
}

func TestOptionsReachConverter(t *testing.T) {
	f := &fake{}
	h := newHarness(t, f, "a.mp4")
	j := h.start(args{"paths": []string{filepath.Join(h.dir, "a.mp4")}, "mode": "strong", "crf": 30, "plus": true, "audio": "aac", "force": true})
	h.waitFor(j.JobID, stateDone)
	o := f.opts[0]
	if o.Lossy != convert.LossyStrong || o.CRF != 30 || !o.Plus || o.Audio != convert.AudioAAC || !o.Force {
		t.Errorf("volby se nepředaly: lossy=%q crf=%d plus=%v audio=%q force=%v", o.Lossy, o.CRF, o.Plus, o.Audio, o.Force)
	}
}

func TestBadArguments(t *testing.T) {
	h := newHarness(t, &fake{}, "a.mp4", "sub/a.mp4")
	a := filepath.Join(h.dir, "a.mp4")
	for _, bad := range []args{
		{}, {"paths": []string{}}, {"paths": []string{a}, "crf": 52}, {"paths": []string{a}, "mode": "ultra"}, {"paths": []string{a}, "audio": "mp3"},
	} {
		h.refused("start_conversion", bad, "arguments")
	}
	h.refused("start_conversion", args{"paths": []string{a}, "mode": "lossless", "crf": 30}, "ztrátovou")
	h.refused("start_conversion", args{"paths": []string{filepath.Join(h.dir, "neni.mp4")}}, "neexistuje")
	h.refused("start_conversion", args{"paths": []string{h.dir}, "output_folder": filepath.Join(h.dir, "ven")}, "do stejného souboru")
	h.refused("job_status", args{"job_id": "job-9"}, "neexistuje")
	h.refused("cancel_job", args{"job_id": "job-9"}, "neexistuje")
}

func TestProgressAndQueue(t *testing.T) {
	f := &fake{gate: make(chan struct{}), started: make(chan string, 10)}
	h := newHarness(t, f, "a.mp4", "b.mp4", "c.mp4")
	one := h.start(args{"paths": []string{filepath.Join(h.dir, "a.mp4"), filepath.Join(h.dir, "b.mp4")}})
	two := h.start(args{"paths": []string{filepath.Join(h.dir, "c.mp4")}})

	recv(t, f.started)
	j := h.status(one.JobID)
	if j.State != stateRunning || j.Percent != 21.3 || j.Files[0].Percent != 42.5 || j.Files[0].Frames != 77 {
		t.Errorf("průběh: %+v", j)
	}
	if q := h.status(two.JobID); q.State != stateQueued || q.QueuePosition != 1 {
		t.Errorf("druhá úloha: %+v", q)
	}
	var all statusOutput
	h.ok("job_status", nil, &all)
	if len(all.Jobs) != 2 || all.Jobs[0].JobID != two.JobID || all.Jobs[0].Files != nil {
		t.Errorf("výpis úloh: %+v", all)
	}

	f.gate <- struct{}{}
	if got := recv(t, f.started); filepath.Base(got) != "b.mp4" {
		t.Errorf("druhý se zpracoval %s", got)
	}
	f.gate <- struct{}{}
	if got := recv(t, f.started); filepath.Base(got) != "c.mp4" {
		t.Errorf("třetí se zpracoval %s", got)
	}
	f.gate <- struct{}{}
	h.waitFor(two.JobID, stateDone)
	h.waitFor(one.JobID, stateDone)
	if f.maxAtOnce != 1 {
		t.Errorf("najednou běželo %d převodů", f.maxAtOnce)
	}
}

func TestCancel(t *testing.T) {
	f := &fake{gate: make(chan struct{}), started: make(chan string, 10)}
	h := newHarness(t, f, "a.mp4", "b.mp4", "c.mp4", "d.mp4")
	one := h.start(args{"paths": []string{filepath.Join(h.dir, "a.mp4"), filepath.Join(h.dir, "b.mp4")}})
	two := h.start(args{"paths": []string{filepath.Join(h.dir, "d.mp4")}})
	three := h.start(args{"paths": []string{filepath.Join(h.dir, "c.mp4")}})
	recv(t, f.started)

	var j jobView
	h.ok("cancel_job", args{"job_id": two.JobID}, &j)
	if j.State != stateCancelled {
		t.Errorf("čekající úloha: %+v", j)
	}
	h.ok("cancel_job", args{"job_id": one.JobID}, &j)
	if j.State != stateCancelled || j.Files[0].State != stateCancelled || j.Files[1].State != stateCancelled {
		t.Errorf("běžící úloha: %+v", j)
	}
	h.ok("cancel_job", args{"job_id": one.JobID}, &j) // opakování nevadí

	if got := recv(t, f.started); filepath.Base(got) != "c.mp4" {
		t.Errorf("po zrušení se rozběhl %s", got)
	}
	f.gate <- struct{}{}
	h.waitFor(three.JobID, stateDone)
	h.ok("cancel_job", args{"job_id": three.JobID}, &j)
	if j.State != stateDone {
		t.Errorf("zrušení hotové úlohy změnilo stav: %+v", j)
	}
}

func TestConversionErrors(t *testing.T) {
	f := &fake{fail: func(in string) error {
		switch filepath.Base(in) {
		case "a.mp4":
			return errors.New("ffmpeg skončil chybou")
		case "b.mp4":
			return fmt.Errorf("b: %w", convert.ErrOutputExists)
		}
		return nil
	}}
	h := newHarness(t, f, "a.mp4", "b.mp4", "c.mp4")
	j := h.waitFor(h.start(args{"paths": []string{h.dir}}).JobID, statePartial)
	if j.FilesFailed != 1 || j.FilesSkipped != 1 || j.FilesDone != 1 || !strings.Contains(j.Files[0].Error, "ffmpeg") {
		t.Errorf("%+v", j)
	}
	j = h.waitFor(h.start(args{"paths": []string{filepath.Join(h.dir, "a.mp4")}}).JobID, stateFailed)
	if j.Files[0].State != stateFailed {
		t.Errorf("%+v", j)
	}
}

func TestPathsOutsideAreRefused(t *testing.T) {
	base := realDir(t)
	in, out := filepath.Join(base, "foo"), filepath.Join(base, "foobar")
	mkdir(t, in, out)
	write(t, filepath.Join(in, "a.mp4"), filepath.Join(out, "tajne.mp4"))
	if err := os.Symlink(out, filepath.Join(in, "ven")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(filepath.Join(out, "tajne.mp4"), filepath.Join(in, "odkaz.mp4")); err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	h := connect(t, Config{AllowedDirs: []string{in}, Version: "1", Converter: f})

	const outside = "mimo povolené složky"
	for _, p := range []string{
		filepath.Join(out, "tajne.mp4"), in + "/../foobar/tajne.mp4", filepath.Join(in, "ven", "tajne.mp4"), filepath.Join(in, "odkaz.mp4"), out, base,
	} {
		h.refused("start_conversion", args{"paths": []string{p}}, outside)
		h.refused("list_recordings", args{"folder": p}, outside)
	}
	a := filepath.Join(in, "a.mp4")
	for _, p := range []string{out, filepath.Join(out, "nova"), in + "/../nova", filepath.Join(in, "ven", "nova")} {
		h.refused("start_conversion", args{"paths": []string{a}, "output_folder": p}, outside)
	}
	h.refused("start_conversion", args{"paths": []string{"a.mp4"}}, "není úplná")
	h.refused("start_conversion", args{"paths": []string{in}}, outside) // složka obsahuje odkaz ven

	var list listOutput
	h.ok("list_recordings", nil, &list)
	if list.Total != 1 || list.Recordings[0].Path != a || len(list.Warnings) != 1 {
		t.Errorf("odkaz ven má z výpisu zmizet: %+v", list)
	}
	if len(f.opts) != 0 {
		t.Error("nějaký převod se přesto spustil")
	}
}

// Cesta se musí ověřit i těsně před převodem, ne jen při zařazení do fronty.
func TestPathSwappedWhileQueued(t *testing.T) {
	f := &fake{gate: make(chan struct{}), started: make(chan string, 10)}
	h := newHarness(t, f, "a.mp4", "sub/b.mp4")
	outside := realDir(t)
	write(t, filepath.Join(outside, "b.mp4"))
	h.start(args{"paths": []string{filepath.Join(h.dir, "a.mp4")}})
	recv(t, f.started)
	j := h.start(args{"paths": []string{filepath.Join(h.dir, "sub", "b.mp4")}})
	if err := os.RemoveAll(filepath.Join(h.dir, "sub")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(h.dir, "sub")); err != nil {
		t.Skip(err)
	}
	f.gate <- struct{}{}
	if j = h.waitFor(j.JobID, stateFailed); !strings.Contains(j.Files[0].Error, "mimo povolené") {
		t.Errorf("%+v", j)
	}
}

func TestNoAllowedDirs(t *testing.T) {
	h := connect(t, Config{Version: "1", Converter: &fake{}})
	h.refused("list_recordings", nil, "povolené složky")
	h.refused("start_conversion", args{"paths": []string{"/etc"}}, "povolené složky")
}

func TestKeyNeverLeaks(t *testing.T) {
	for _, key := range []string{"HESLO12", `Uvoz"ovky\<&>ě-a-delsi-nez-16`, "percent", "100"} {
		t.Run(key, func(t *testing.T) {
			f := &fake{
				warnings: []string{"varování " + key, fmt.Sprintf("%q", key)},
				fail: func(in string) error {
					if strings.HasSuffix(in, "a.mp4") {
						return fmt.Errorf("ffmpeg -key %s: %q", key, key)
					}
					return nil
				},
			}
			dir := realDir(t)
			write(t, filepath.Join(dir, "a.mp4"), filepath.Join(dir, "b.mp4"))
			h := connect(t, Config{AllowedDirs: []string{dir}, Key: key, Version: "1", Converter: f})
			red := newRedactor(key)

			check := func(what string, v any) {
				t.Helper()
				walkStrings(v, func(s string) {
					if red.text(s) != s {
						t.Errorf("%s: klíč unikl", what)
					}
				})
			}
			call := func(tool string, a args) string {
				t.Helper()
				res, err := h.client.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: a})
				if err != nil {
					if strings.Contains(err.Error(), key) {
						t.Errorf("%s: klíč unikl v chybě protokolu", tool)
					}
					return ""
				}
				check(tool, res.StructuredContent)
				body := text(res)
				var v any
				if json.Unmarshal([]byte(body), &v) == nil {
					check(tool, v)
				} else {
					check(tool, body)
				}
				return body
			}

			call("list_recordings", nil)
			call("start_conversion", args{"paths": []string{dir}})
			for deadline := time.Now().Add(5 * time.Second); !strings.Contains(call("job_status", args{"job_id": "job-1"}), "finished_at"); {
				if time.Now().After(deadline) {
					t.Fatal("úloha neskončila")
				}
			}
			if body := call("job_status", args{"job_id": "job-1"}); !strings.Contains(body, redacted()) {
				t.Errorf("chyba převodu se měla objevit s nahrazeným klíčem: %s", body)
			}
			call("job_status", nil)
			call("job_status", args{"job_id": key})
			call("cancel_job", args{"job_id": key})
			call("list_recordings", args{"folder": filepath.Join(dir, key)})
			call("start_conversion", args{"paths": []string{dir}, "mode": key})
			call("nastroj-"+key, nil)
			f.findErr = errors.New("hledání: " + key)
			call("list_recordings", nil)
			call("start_conversion", args{"paths": []string{dir}})
		})
	}
}

func walkStrings(v any, visit func(string)) {
	switch v := v.(type) {
	case string:
		visit(v)
	case []any:
		for _, x := range v {
			walkStrings(x, visit)
		}
	case map[string]any:
		for _, x := range v {
			walkStrings(x, visit)
		}
	}
}

func TestCloseCancelsRunningJob(t *testing.T) {
	f := &fake{gate: make(chan struct{}), started: make(chan string, 10)}
	h := newHarness(t, f, "a.mp4", "b.mp4")
	h.start(args{"paths": []string{h.dir}})
	recv(t, f.started)
	if err := h.server.Close(); err != nil {
		t.Fatal(err)
	}
	if len(f.cancelled) != 1 || len(f.opts) != 1 {
		t.Errorf("zrušeno %v, spuštěno %d", f.cancelled, len(f.opts))
	}
	h.refused("start_conversion", args{"paths": []string{h.dir}}, "ukončuje")
}

// Konec stdin musí zrušit převod okamžitě a na stdout smí být jen zprávy protokolu.
func TestServeStopsOnEndOfInput(t *testing.T) {
	f := &fake{gate: make(chan struct{}), started: make(chan string, 10)}
	dir := realDir(t)
	write(t, filepath.Join(dir, "a.mp4"))
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var wire bytes.Buffer
	served := make(chan error, 1)
	go func() {
		served <- serve(t.Context(), Config{AllowedDirs: []string{dir}, Version: "1", Converter: f}, inR, io.MultiWriter(&wire, outW))
	}()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), &mcp.IOTransport{Reader: outR, Writer: inW}, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, dir: dir, client: client}
	h.start(args{"paths": []string{dir}})
	recv(t, f.started)

	begin := time.Now()
	inW.Close()
	select {
	case err := <-served:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server neskončil")
	}
	if took := time.Since(begin); took > 250*time.Millisecond {
		t.Errorf("ukončení trvalo %v", took)
	}
	if len(f.cancelled) != 1 {
		t.Error("běžící převod se nezrušil")
	}
	for line := range strings.Lines(wire.String()) {
		var msg struct{ JSONRPC string }
		if json.Unmarshal([]byte(line), &msg) != nil || msg.JSONRPC != "2.0" {
			t.Errorf("cizí výpis na stdout: %q", line)
		}
	}
}

func TestServeStopsOnContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	inR, _ := io.Pipe()
	served := make(chan error, 1)
	go func() {
		served <- serve(ctx, Config{AllowedDirs: []string{t.TempDir()}, Version: "1", Converter: &fake{}}, inR, io.Discard)
	}()
	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server neskončil")
	}
}

func TestPickFilesPrefersProblems(t *testing.T) {
	files := make([]fileView, 300)
	for i := range 200 { // varování má skoro každá nahrávka
		files[i].State, files[i].Warnings = stateDone, []string{"poslední snímek byl neúplný"}
	}
	files[120].State = stateFailed
	files[200].State = stateRunning
	files[299].State = stateFailed
	got := pickFiles(files)
	count := map[string]int{}
	for _, f := range got {
		count[f.State]++
	}
	if len(got) != maxFilesShown || count[stateFailed] != 2 || count[stateRunning] != 1 || got[len(got)-1].State != stateFailed {
		t.Errorf("vybráno %d: %v", len(got), count)
	}
	for i := range files[:200] {
		files[i].State = stateFailed
	}
	if got := pickFiles(files); got[len(got)-1].State != stateRunning {
		t.Error("mezi mnoha chybami chybí právě převáděný soubor")
	}
}

func TestSameOutputInTwoJobs(t *testing.T) {
	f := &fake{gate: make(chan struct{}, 2), started: make(chan string, 2)}
	h := newHarness(t, f, "a/x.mp4", "b/x.mp4")
	out := filepath.Join(h.dir, "out")
	first := h.start(args{"paths": []string{filepath.Join(h.dir, "a", "x.mp4")}, "output_folder": out, "force": true})
	recv(t, f.started)
	second := args{"paths": []string{filepath.Join(h.dir, "b", "x.mp4")}, "output_folder": out, "force": true}
	h.refused("start_conversion", second, first.JobID)
	f.gate <- struct{}{}
	h.waitFor(first.JobID, stateDone)
	f.gate <- struct{}{}
	h.waitFor(h.start(second).JobID, stateDone) // po skončení první úlohy už jde o výslovné přání
}

func TestUnreadableIsReported(t *testing.T) {
	f := &fake{findErr: &convert.UnreadableError{Paths: []string{"/zamceno.mp4"}}}
	h := newHarness(t, f, "a.mp4")
	var list listOutput
	h.ok("list_recordings", args{}, &list)
	if !strings.Contains(strings.Join(list.Warnings, " "), "/zamceno.mp4") {
		t.Errorf("varování: %q", list.Warnings)
	}
	h.refused("start_conversion", args{"paths": []string{h.dir}}, "/zamceno.mp4")
}

func TestEncoderLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x", "zamek")
	release := waitEncoder(t.Context(), path, func(bool) {})
	waits := make(chan bool, 100)
	second := make(chan func())
	go func() { second <- waitEncoder(t.Context(), path, func(w bool) { waits <- w }) }()
	if !<-waits {
		t.Fatal("druhý nečeká")
	}
	select {
	case <-second:
		t.Fatal("zámek dostali dva najednou")
	case <-time.After(20 * time.Millisecond):
	}
	release()
	(<-second)()

	release = waitEncoder(t.Context(), path, func(bool) {})
	defer release()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	waitEncoder(ctx, path, func(bool) {})() // zrušená úloha se nesmí zaseknout
	waitEncoder(t.Context(), "", func(bool) {})()
}

// Ztrátový převod čeká na jiný proces, převod bez ztráty ne.
func TestLossyWaitsForOtherProcess(t *testing.T) {
	h := newHarness(t, &fake{}, "a.mp4")
	release := waitEncoder(t.Context(), encoderLockPath(), func(bool) {})
	a := filepath.Join(h.dir, "a.mp4")
	lossy := h.start(args{"paths": []string{a}, "mode": "strong"})
	for deadline := time.Now().Add(5 * time.Second); !h.status(lossy.JobID).WaitsForOther; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("úloha nehlásí čekání")
		}
	}
	if j := h.status(lossy.JobID); j.State != stateQueued {
		t.Errorf("čekající úloha má stav %s", j.State)
	}
	release()
	if j := h.waitFor(lossy.JobID, stateDone); j.WaitsForOther {
		t.Error("hotová úloha pořád čeká")
	}
}

func TestVCAOption(t *testing.T) {
	f := &fake{}
	h := newHarness(t, f, "a.mp4")
	a := filepath.Join(h.dir, "a.mp4")
	h.refused("start_conversion", args{"paths": []string{a}, "mode": "lossless", "vca": true}, "vca")
	j := h.start(args{"paths": []string{a}, "vca": true})
	h.waitFor(j.JobID, stateDone)
	if j.Mode != "light + vca" || !f.opts[0].VCA || !f.opts[0].Reencodes() {
		t.Errorf("%q, %+v", j.Mode, f.opts[0])
	}
}

func TestCameraOption(t *testing.T) {
	f := &fake{}
	named, unnamed := "NVR_Dvůr_NVR_20260110101500_20260110101505_1.mp4", "20260110_20260110101500_20260110101505_1.mp4"
	h := newHarness(t, f, named, unnamed)
	var list listOutput
	h.ok("list_recordings", nil, &list)
	for _, r := range list.Recordings {
		if want := map[string]string{named: "Dvůr"}[filepath.Base(r.Path)]; r.Camera != want {
			t.Errorf("%s: kamera %q", r.Path, r.Camera)
		}
	}
	j := h.start(args{"paths": []string{filepath.Join(h.dir, unnamed)}, "camera": "Garáž"})
	h.waitFor(j.JobID, stateDone)
	if f.opts[0].Camera != "Garáž" {
		t.Errorf("%+v", f.opts[0])
	}
}

func TestAllFoldersServer(t *testing.T) {
	dir := realDir(t)
	a := filepath.Join(dir, "a.mp4")
	write(t, a)
	h := connect(t, Config{AllFolders: true, Version: "1", Converter: &fake{}})
	h.refused("list_recordings", nil, "kterou prohledat")
	var list listOutput
	h.ok("list_recordings", args{"folder": dir}, &list)
	if list.Total != 1 || !list.AllFolders {
		t.Errorf("%+v", list)
	}
	j := h.start(args{"paths": []string{a}, "output_folder": filepath.Join(dir, "nova")})
	if j = h.waitFor(j.JobID, stateDone); j.FilesDone != 1 {
		t.Errorf("%+v", j)
	}
}
