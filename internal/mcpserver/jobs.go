package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/outrider007/hikconv/internal/convert"
	"github.com/outrider007/hikconv/internal/lang"
)

const (
	stateQueued     = "queued"
	stateRunning    = "running"
	stateCancelling = "cancelling"
	stateDone       = "done"
	statePartial    = "done_with_errors"
	stateSkipped    = "skipped"
	stateFailed     = "failed"
	stateCancelled  = "cancelled"
)

// maxFilesShown drží odpověď v rozumné délce i u složky se stovkami nahrávek.
const maxFilesShown = 50

type fileView struct {
	Input      string   `json:"input"`
	Output     string   `json:"output" jsonschema:"where the output is saved"`
	State      string   `json:"state" jsonschema:"queued, running, done, skipped (the output already existed), failed or cancelled"`
	Percent    float64  `json:"percent"`
	Frames     int      `json:"frames,omitempty"`
	InputSize  int64    `json:"input_size,omitempty" jsonschema:"bytes"`
	OutputSize int64    `json:"output_size,omitempty" jsonschema:"bytes"`
	Duration   float64  `json:"duration_seconds,omitempty"`
	RecordedAt string   `json:"recorded_at,omitempty"`
	Camera     string   `json:"camera,omitempty" jsonschema:"camera name written into the output"`
	Warnings   []string `json:"warnings,omitempty"`
	Error      string   `json:"error,omitempty"`
}

type jobView struct {
	JobID         string     `json:"job_id"`
	State         string     `json:"state" jsonschema:"queued, running, cancelling, done, done_with_errors, failed or cancelled"`
	Mode          string     `json:"mode"`
	Percent       float64    `json:"percent" jsonschema:"progress of the whole job"`
	QueuePosition int        `json:"queue_position,omitempty" jsonschema:"position among the waiting jobs"`
	WaitsForOther bool       `json:"waits_for_other_process,omitempty" jsonschema:"another hikconv process is encoding now, this job continues after it"`
	FilesTotal    int        `json:"files_total"`
	FilesDone     int        `json:"files_done"`
	FilesSkipped  int        `json:"files_skipped"`
	FilesFailed   int        `json:"files_failed"`
	Elapsed       int        `json:"elapsed_seconds,omitempty"`
	CreatedAt     string     `json:"created_at"`
	FinishedAt    string     `json:"finished_at,omitempty"`
	Warnings      []string   `json:"warnings,omitempty"`
	Files         []fileView `json:"files,omitempty"`
	FilesOmitted  int        `json:"files_omitted,omitempty" jsonschema:"how many files did not fit in the list"`
}

type job struct {
	id                         string
	opts                       convert.Options
	files                      []fileView
	warnings                   []string
	created, started, finished time.Time
	ctx                        context.Context
	cancel                     context.CancelFunc
	done                       chan struct{}
	waiting                    bool // kóduje jiný proces hikconv
}

// jobs je fronta s jediným pracovníkem: kódování 4K vytíží celý počítač.
type jobs struct {
	ctx        context.Context
	conv       Converter
	dirs       []string
	allFolders bool
	// Zámek společný všem procesům: Claude Desktop si server spouští pro každé okno zvlášť.
	lockPath string
	wake     chan struct{}
	stopped  chan struct{}

	mu      sync.Mutex // chrání všechno níže včetně obsahu úloh
	all     []*job
	waiting []*job
}

func startJobs(ctx context.Context, conv Converter, dirs []string, all bool) *jobs {
	q := &jobs{ctx: ctx, conv: conv, dirs: dirs, allFolders: all, lockPath: encoderLockPath(), wake: make(chan struct{}, 1), stopped: make(chan struct{})}
	go q.work()
	return q
}

func (q *jobs) add(files []fileView, opts convert.Options, warnings []string) (jobView, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ctx.Err() != nil {
		return jobView{}, lang.NewError("server se právě ukončuje", "the server is shutting down")
	}
	if err := q.outputsTaken(files); err != nil {
		return jobView{}, err
	}
	ctx, cancel := context.WithCancel(q.ctx)
	j := &job{
		id: fmt.Sprintf("job-%d", len(q.all)+1), opts: opts, files: files, warnings: warnings,
		created: time.Now(), ctx: ctx, cancel: cancel, done: make(chan struct{}),
	}
	q.all = append(q.all, j)
	q.waiting = append(q.waiting, j)
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return q.view(j, true), nil
}

// outputsTaken odmítne výstup, na který už čeká jiná úloha; s force by ho druhá přepsala.
// Volá se se zamčeným mu.
func (q *jobs) outputsTaken(files []fileView) error {
	taken := map[string]string{}
	for _, j := range q.all {
		if j.finished.IsZero() {
			for _, f := range j.files {
				taken[convert.OutputKey(f.Output)] = j.id
			}
		}
	}
	for _, f := range files {
		if id, ok := taken[convert.OutputKey(f.Output)]; ok {
			return fmt.Errorf(lang.T("do %q už ukládá %s; počkej, až skončí, nebo zvol jinou složku", "%q is already being written by %s; wait until it ends, or choose another folder"), f.Output, id)
		}
	}
	return nil
}

func (q *jobs) work() {
	defer close(q.stopped)
	for {
		q.mu.Lock()
		var j *job
		if len(q.waiting) > 0 && q.ctx.Err() == nil {
			j = q.waiting[0]
			q.waiting = q.waiting[1:]
			j.started = time.Now()
		}
		q.mu.Unlock()
		if j != nil {
			q.run(j)
			continue
		}
		select {
		case <-q.wake:
		case <-q.ctx.Done():
			return
		}
	}
}

func (q *jobs) run(j *job) {
	if j.opts.Reencodes() {
		release := waitEncoder(j.ctx, q.lockPath, func(waiting bool) {
			q.mu.Lock()
			j.waiting = waiting
			q.mu.Unlock()
		})
		defer release()
	}
	for i := range j.files {
		f := &j.files[i]
		if j.ctx.Err() != nil {
			break
		}
		q.mu.Lock()
		f.State = stateRunning
		input, output := f.Input, f.Output
		q.mu.Unlock()

		res, err := q.convert(j, f, input, output)

		q.mu.Lock()
		switch {
		case err == nil:
			f.State, f.Percent = stateDone, 100
			f.Output, f.Frames, f.Duration = res.Output, res.Frames, res.Duration
			f.InputSize, f.OutputSize, f.Warnings = res.InputSize, res.OutputSize, res.Warnings
			f.Camera = res.Camera
			if !res.RecordedAt.IsZero() {
				f.RecordedAt = res.RecordedAt.Format(time.RFC3339)
			}
		case j.ctx.Err() != nil:
			f.State = stateCancelled
		case errors.Is(err, convert.ErrOutputExists):
			f.State, f.Error = stateSkipped, err.Error()
		default:
			f.State, f.Error = stateFailed, err.Error()
		}
		q.mu.Unlock()
	}
	q.mu.Lock()
	q.finish(j)
	q.mu.Unlock()
}

func (q *jobs) convert(j *job, f *fileView, input, output string) (convert.Result, error) {
	// Úloha mohla čekat ve frontě hodiny, cesty se proto ověřují znovu.
	a, err := openAllowed(q.dirs, q.allFolders)
	if err != nil {
		return convert.Result{}, err
	}
	if _, err := a.existing(input); err != nil {
		return convert.Result{}, err
	}
	if _, err := a.target(output); err != nil {
		return convert.Result{}, err
	}
	return q.conv.Convert(j.ctx, input, j.opts, func(p convert.Progress) {
		q.mu.Lock()
		defer q.mu.Unlock()
		if f.State == stateRunning {
			f.Percent, f.Frames = percent(p.Fraction), p.Frames
		}
	})
}

// finish se volá se zamčeným mu.
func (q *jobs) finish(j *job) {
	for i := range j.files {
		if j.files[i].State == stateQueued {
			j.files[i].State = stateCancelled
		}
	}
	j.finished = time.Now()
	j.cancel()
	close(j.done)
}

func (q *jobs) find(id string) (*job, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.all {
		if j.id == id {
			return j, nil
		}
	}
	return nil, fmt.Errorf(lang.T("úloha %q neexistuje; po restartu serveru se seznam úloh maže", "job %q does not exist; the list of jobs is cleared when the server restarts"), id)
}

func (q *jobs) cancelJob(j *job) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if i := slices.Index(q.waiting, j); i >= 0 {
		q.waiting = slices.Delete(q.waiting, i, i+1)
		q.finish(j)
		return
	}
	j.cancel()
}

func (q *jobs) snapshot(j *job) jobView {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.view(j, true)
}

func (q *jobs) list() []jobView {
	q.mu.Lock()
	defer q.mu.Unlock()
	views := []jobView{}
	for _, j := range slices.Backward(q.all) {
		views = append(views, q.view(j, false))
	}
	return views
}

// view se volá se zamčeným mu.
func (q *jobs) view(j *job, withFiles bool) jobView {
	v := jobView{
		JobID: j.id, Mode: modeName(j.opts), WaitsForOther: j.waiting, FilesTotal: len(j.files),
		QueuePosition: slices.Index(q.waiting, j) + 1, Warnings: j.warnings,
		CreatedAt: j.created.Format(time.RFC3339),
	}
	sum, cancelled := 0.0, 0
	for _, f := range j.files {
		switch f.State {
		case stateDone:
			v.FilesDone++
		case stateSkipped:
			v.FilesSkipped++
		case stateFailed:
			v.FilesFailed++
		case stateCancelled:
			cancelled++
		}
		if f.State == stateSkipped || f.State == stateFailed {
			sum += 100
		} else {
			sum += f.Percent
		}
	}
	v.Percent = percent(sum / 100 / float64(len(j.files)))

	end := time.Now()
	if !j.finished.IsZero() {
		end = j.finished
		v.FinishedAt = end.Format(time.RFC3339)
	}
	if !j.started.IsZero() {
		v.Elapsed = int(end.Sub(j.started).Seconds())
	}
	switch {
	case j.finished.IsZero() && j.ctx.Err() != nil:
		v.State = stateCancelling
	case j.finished.IsZero() && (j.started.IsZero() || j.waiting):
		v.State = stateQueued
	case j.finished.IsZero():
		v.State = stateRunning
	case cancelled > 0:
		v.State = stateCancelled
	case v.FilesFailed == len(j.files):
		v.State = stateFailed
	case v.FilesFailed > 0:
		v.State = statePartial
	default:
		v.State = stateDone
	}
	if withFiles {
		v.Files = pickFiles(j.files)
		v.FilesOmitted = len(j.files) - len(v.Files)
	}
	return v
}

// pickFiles při velkém počtu souborů dá přednost těm, u kterých je co hlásit. Varování má
// skoro každá nahrávka, proto nesmí vytlačit chyby ani soubor, který se právě převádí.
func pickFiles(files []fileView) []fileView {
	if len(files) <= maxFilesShown {
		return slices.Clone(files)
	}
	priority := func(f fileView) int {
		switch {
		case f.State == stateRunning: // nejvýš jeden
			return 0
		case f.State == stateFailed:
			return 1
		case len(f.Warnings) > 0:
			return 2
		}
		return 3
	}
	order := make([]int, len(files))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return priority(files[a]) - priority(files[b]) })
	order = order[:maxFilesShown]
	slices.Sort(order)
	out := make([]fileView, 0, len(order))
	for _, i := range order {
		out = append(out, files[i])
	}
	return out
}

func percent(fraction float64) float64 {
	if !(fraction > 0) { // i NaN, které by nešlo převést na JSON
		return 0
	}
	return math.Round(min(fraction, 1)*1000) / 10
}

func modeName(o convert.Options) string {
	name := "lossless"
	switch {
	case o.CRF > 0:
		name = fmt.Sprintf("crf %d", o.CRF)
	case o.Lossy != convert.LossyOff:
		name = string(o.Lossy)
	case o.Plus:
		name = string(convert.LossyMedium)
	case o.VCA:
		name = string(convert.LossyLight)
	}
	if o.Plus {
		name += " + plus"
	}
	if o.VCA {
		name += " + vca"
	}
	return name
}
