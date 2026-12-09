package servers

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"sync"
	"time"
)

// Un trabajo es una instalación o conexión en curso. La interfaz lo consulta mientras avanza;
// si se cierra el navegador, sigue corriendo y se puede volver a mirar.

const (
	StageWait = "wait"
	StageRun  = "run"
	StageOK   = "ok"
	StageFail = "fail"
	StageSkip = "skip"
)

type Stage struct {
	Key      string  `json:"key"`
	Label    string  `json:"label"`
	State    string  `json:"state"`
	Detail   string  `json:"detail,omitempty"`
	Progress float64 `json:"progress,omitempty"` // 0..1, 0 = sin medida
}

type Job struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	ServerID string   `json:"serverId"`
	Title    string   `json:"title"`
	Stages   []*Stage `json:"stages"`
	Done     bool     `json:"done"`
	Error    string   `json:"error,omitempty"`
	// Últimas líneas de lo que está corriendo (BuildTools, primer arranque).
	Log []string `json:"log,omitempty"`
	// Datos para la pantalla final (dirección, secreto que hay que copiar a mano…).
	Result map[string]any `json:"result,omitempty"`
	At     int64          `json:"at"`

	mu  sync.Mutex
	cur int
}

type Jobs struct {
	// Prefix: en un agente, el id de su máquina y "~", para que el panel sepa a quién preguntar por el trabajo.
	Prefix string

	mu   sync.Mutex
	jobs map[string]*Job
}

func newJobs() *Jobs { return &Jobs{jobs: map[string]*Job{}} }

func (j *Jobs) New(kind, serverID, title string) *Job {
	b := make([]byte, 8)
	rand.Read(b)
	job := &Job{ID: j.Prefix + hex.EncodeToString(b), Kind: kind, ServerID: serverID, Title: title, At: time.Now().UnixMilli()}
	j.mu.Lock()
	defer j.mu.Unlock()
	for id, x := range j.jobs {
		if x.Done && time.Since(time.UnixMilli(x.At)) > 6*time.Hour {
			delete(j.jobs, id)
		}
	}
	j.jobs[job.ID] = job
	return job
}

func (j *Jobs) Get(id string) *Job {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.jobs[id]
}

type RunningJob struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

// Running son los trabajos de un servidor que siguen en curso, de los tipos pedidos (más viejo primero).
func (j *Jobs) Running(serverID string, kinds ...string) []RunningJob {
	j.mu.Lock()
	defer j.mu.Unlock()
	var list []*Job
	for _, x := range j.jobs {
		if x.ServerID != serverID {
			continue
		}
		x.mu.Lock()
		done := x.Done
		x.mu.Unlock()
		if done {
			continue
		}
		for _, k := range kinds {
			if x.Kind == k {
				list = append(list, x)
			}
		}
	}
	sort.Slice(list, func(a, b int) bool { return list[a].At < list[b].At })
	out := []RunningJob{}
	for _, x := range list {
		out = append(out, RunningJob{ID: x.ID, Kind: x.Kind})
	}
	return out
}

// ForServer es el último trabajo de un servidor (para retomar la pantalla de instalación).
func (j *Jobs) ForServer(id string) *Job {
	j.mu.Lock()
	defer j.mu.Unlock()
	var best *Job
	for _, x := range j.jobs {
		if x.ServerID == id && (best == nil || x.At > best.At) {
			best = x
		}
	}
	return best
}

// Plan fija las etapas antes de empezar, para que la interfaz las muestre todas desde el principio.
func (job *Job) Plan(stages ...Stage) {
	job.mu.Lock()
	defer job.mu.Unlock()
	for i := range stages {
		s := stages[i]
		s.State = StageWait
		job.Stages = append(job.Stages, &s)
	}
}

func (job *Job) find(key string) *Stage {
	for _, s := range job.Stages {
		if s.Key == key {
			return s
		}
	}
	return nil
}

// Begin marca una etapa como en curso (y puede cambiar su texto).
func (job *Job) Begin(key, label string) {
	job.mu.Lock()
	defer job.mu.Unlock()
	if s := job.find(key); s != nil {
		s.State = StageRun
		if label != "" {
			s.Label = label
		}
		s.Detail, s.Progress = "", 0
	}
}

func (job *Job) Detail(key, detail string, progress float64) {
	job.mu.Lock()
	defer job.mu.Unlock()
	if s := job.find(key); s != nil {
		s.Detail, s.Progress = detail, progress
	}
}

func (job *Job) OK(key, detail string) {
	job.mu.Lock()
	defer job.mu.Unlock()
	if s := job.find(key); s != nil {
		s.State, s.Detail, s.Progress = StageOK, detail, 0
	}
}

func (job *Job) Skip(key, detail string) {
	job.mu.Lock()
	defer job.mu.Unlock()
	if s := job.find(key); s != nil {
		s.State, s.Detail = StageSkip, detail
	}
}

// labelOf es el texto actual de una etapa.
func (job *Job) labelOf(key string) string {
	job.mu.Lock()
	defer job.mu.Unlock()
	if s := job.find(key); s != nil {
		return s.Label
	}
	return key
}

// Rename cambia el texto de una etapa sin cambiar su estado.
func (job *Job) Rename(key, label string) {
	job.mu.Lock()
	defer job.mu.Unlock()
	if s := job.find(key); s != nil {
		s.Label = label
	}
}

// Fail termina el trabajo con error en la etapa en curso.
func (job *Job) Fail(err error) {
	job.mu.Lock()
	defer job.mu.Unlock()
	for _, s := range job.Stages {
		if s.State == StageRun {
			s.State = StageFail
			s.Progress = 0
		}
	}
	job.Error = err.Error()
	job.Done = true
}

func (job *Job) Finish(result map[string]any) {
	job.mu.Lock()
	defer job.mu.Unlock()
	if job.Result == nil {
		job.Result = map[string]any{}
	}
	for k, v := range result {
		job.Result[k] = v
	}
	job.Done = true
}

func (job *Job) SetLog(lines []string) {
	job.mu.Lock()
	defer job.mu.Unlock()
	if len(lines) > 12 {
		lines = lines[len(lines)-12:]
	}
	job.Log = lines
}

// Snapshot copia el trabajo para mandarlo como JSON sin carreras.
func (job *Job) Snapshot() *Job {
	job.mu.Lock()
	defer job.mu.Unlock()
	c := &Job{ID: job.ID, Kind: job.Kind, ServerID: job.ServerID, Title: job.Title, Done: job.Done, Error: job.Error, Log: append([]string(nil), job.Log...), Result: job.Result, At: job.At}
	for _, s := range job.Stages {
		x := *s
		c.Stages = append(c.Stages, &x)
	}
	return c
}

// MB da "12.4 de 51.4 MB".
func MB(done, total int64) string {
	if total <= 0 {
		return fmt.Sprintf("%.1f MB", float64(done)/(1<<20))
	}
	return fmt.Sprintf("%.1f de %.1f MB", float64(done)/(1<<20), float64(total)/(1<<20))
}

func frac(done, total int64) float64 {
	if total <= 0 {
		return 0
	}
	return float64(done) / float64(total)
}
