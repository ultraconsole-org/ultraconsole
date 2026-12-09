package servers

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Workflows: un disparador (horario, intervalo, cron, evento o manual) y etapas que van una tras otra;
// los pasos de una misma etapa corren a la vez. Cada ejecución es su propia goroutine con su contexto:
// no espera a otras acciones del panel ni a workflows de otros servidores, y se corta al pasar el límite.

const (
	wfKeepRuns   = 25
	wfMaxSteps   = 60
	wfLogLines   = 200
	wfDefaultMax = 30
)

var (
	errWfTimeout = errors.New("límite de tiempo")
	errWfCancel  = errors.New("cancelado")
	errWfGone    = errors.New("workflow borrado")
)

type WfStep struct {
	ID   string         `json:"id"`
	Type string         `json:"type"`
	Name string         `json:"name"`
	Cfg  map[string]any `json:"cfg"`
}

type WfTrigger struct {
	Kind  string   `json:"kind"`
	Times []string `json:"times"`
	Days  []int    `json:"days"`
	Every int      `json:"every,omitempty"`
	Unit  string   `json:"unit,omitempty"`
	From  string   `json:"from,omitempty"`
	Date  string   `json:"date,omitempty"`
	Time  string   `json:"time,omitempty"`
	Expr  string   `json:"expr,omitempty"`
	Event string   `json:"event,omitempty"`
	Value float64  `json:"value,omitempty"`
}

type WfStepRun struct {
	Status string   `json:"status"` // pending, running, ok, fail, skipped
	Logs   []string `json:"logs"`
	Start  int64    `json:"start,omitempty"`
	End    int64    `json:"end,omitempty"`
}

type WfRun struct {
	ID     string                `json:"id"`
	N      int                   `json:"n"`
	At     int64                 `json:"at"`
	End    int64                 `json:"end,omitempty"`
	By     string                `json:"by"`     // Programado, Manual, Evento
	Status string                `json:"status"` // running, ok, fail, timeout, cancelled, skipped
	Error  string                `json:"error,omitempty"`
	Limit  int                   `json:"limit"` // minutos
	Stages [][]WfStep            `json:"stages"`
	Steps  map[string]*WfStepRun `json:"steps"`
}

type Workflow struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	On      bool       `json:"on"`
	Trigger WfTrigger  `json:"trigger"`
	Stages  [][]WfStep `json:"stages"`
	Seq     int        `json:"seq"`
	Slot    int64      `json:"slot,omitempty"` // último minuto programado que ya se disparó (unix / 60)
	Created int64      `json:"created"`
	Updated int64      `json:"updated"`
	Runs    []*WfRun   `json:"runs"`
}

type wfFile struct {
	Workflows []*Workflow `json:"workflows"`
}

type wfActive struct {
	server, wf string
	cancel     context.CancelCauseFunc
}

type wfEngine struct {
	mu      sync.Mutex
	files   map[string]*wfFile
	active  map[string]*wfActive // id de ejecución
	tpsLow  map[string]bool      // workflow → el TPS ya estaba bajo en la última lectura
	tpsAt   map[string]time.Time // servidor → última lectura
	tpsNo   map[string]bool      // servidor sin comando tps
	tpsBusy map[string]bool
}

func newWfEngine() *wfEngine {
	return &wfEngine{files: map[string]*wfFile{}, active: map[string]*wfActive{}, tpsLow: map[string]bool{}, tpsAt: map[string]time.Time{}, tpsNo: map[string]bool{}, tpsBusy: map[string]bool{}}
}

var WfEvents = []string{"server_start", "server_crash", "player_join", "empty", "tps_low"}

var wfProfiles = [][2]string{
	{"worlds", "Solo mundos"},
	{"config", "Solo configuración"},
	{"all", "Todo el servidor"},
	{"plan", "Lo mismo que el respaldo automático"},
}

func wfID(prefix string) string {
	b := make([]byte, 5)
	rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

/* ---------- Guardado ---------- */

func (m *Manager) wfPath(id string) string {
	return filepath.Join(m.Cfg.DataDir, "workflows", id+".json")
}

// wfLoad devuelve los workflows de un servidor. Hay que tener e.mu.
func (m *Manager) wfLoad(id string) *wfFile {
	e := m.wf
	if f, ok := e.files[id]; ok {
		return f
	}
	f := &wfFile{}
	if b, err := os.ReadFile(m.wfPath(id)); err == nil {
		json.Unmarshal(b, f)
	}
	// Lo que estaba corriendo cuando el panel se cerró ya no avanza.
	dirty := false
	for _, w := range f.Workflows {
		for _, r := range w.Runs {
			if r.Status != "running" {
				continue
			}
			dirty = true
			r.Status, r.Error = "fail", "El panel se reinició mientras corría."
			if r.End == 0 {
				r.End = time.Now().UnixMilli()
			}
			for _, sr := range r.Steps {
				switch sr.Status {
				case "running":
					sr.Status = "fail"
					sr.Logs = append(sr.Logs, "Interrumpido: el panel se reinició")
					sr.End = r.End
				case "pending":
					sr.Status = "skipped"
				}
			}
		}
	}
	e.files[id] = f
	if dirty {
		m.wfSave(id)
	}
	return f
}

// wfSave escribe los workflows de un servidor. Hay que tener e.mu.
func (m *Manager) wfSave(id string) {
	f := m.wf.files[id]
	if f == nil {
		return
	}
	b, err := json.Marshal(f)
	if err != nil {
		return
	}
	p := m.wfPath(id)
	os.MkdirAll(filepath.Dir(p), 0o750)
	tmp := p + ".tmp"
	if os.WriteFile(tmp, b, 0o640) == nil {
		os.Rename(tmp, p)
	}
}

func (f *wfFile) find(id string) *Workflow {
	for _, w := range f.Workflows {
		if w.ID == id {
			return w
		}
	}
	return nil
}

// wfDrop se llama al quitar un servidor: corta lo que esté corriendo y borra sus workflows.
func (m *Manager) wfDrop(id string) {
	e := m.wf
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, a := range e.active {
		if a.server == id {
			a.cancel(errWfGone)
		}
	}
	delete(e.files, id)
	os.Remove(m.wfPath(id))
}

func wfMaxMin(meta json.RawMessage) int {
	var v struct {
		N int `json:"workflowMaxMin"`
	}
	json.Unmarshal(meta, &v)
	if v.N < 1 || v.N > 1440 {
		return wfDefaultMax
	}
	return v.N
}

/* ---------- Zona horaria ---------- */

func localTZ() string {
	if tz := strings.TrimPrefix(os.Getenv("TZ"), ":"); tz != "" && !strings.HasPrefix(tz, "/") {
		return tz
	}
	if b, err := os.ReadFile("/etc/timezone"); err == nil {
		if s := strings.TrimSpace(string(b)); s != "" {
			return s
		}
	}
	if p, err := filepath.EvalSymlinks("/etc/localtime"); err == nil {
		if i := strings.Index(p, "zoneinfo/"); i >= 0 {
			return p[i+len("zoneinfo/"):]
		}
	}
	name, _ := time.Now().Zone()
	return name
}

/* ---------- Disparadores ---------- */

func hmOf(s string) (int, bool) {
	if len(s) != 5 || s[2] != ':' {
		return 0, false
	}
	h, e1 := strconv.Atoi(s[:2])
	mi, e2 := strconv.Atoi(s[3:])
	if e1 != nil || e2 != nil || h < 0 || h > 23 || mi < 0 || mi > 59 {
		return 0, false
	}
	return h*60 + mi, true
}

// cronField devuelve qué valores acepta un campo: asterisco, listas (a,b), rangos (a-b) y pasos (/n).
func cronField(spec string, lo, hi int) ([]bool, bool) {
	ok := make([]bool, hi+1)
	for _, part := range strings.Split(spec, ",") {
		rng, stepS, hasStep := strings.Cut(part, "/")
		step := 1
		if hasStep {
			n, err := strconv.Atoi(stepS)
			if err != nil || n < 1 {
				return nil, false
			}
			step = n
		}
		a, b := lo, hi
		if rng != "*" {
			x, y, isRange := strings.Cut(rng, "-")
			n, err := strconv.Atoi(x)
			if err != nil || n < lo || n > hi {
				return nil, false
			}
			a, b = n, n
			if hasStep {
				b = hi
			}
			if isRange {
				n2, err := strconv.Atoi(y)
				if err != nil || n2 < a || n2 > hi {
					return nil, false
				}
				b = n2
			}
		}
		for v := a; v <= b; v += step {
			ok[v] = true
		}
	}
	return ok, true
}

func cronMatcher(expr string) func(time.Time) bool {
	f := strings.Fields(expr)
	if len(f) != 5 {
		return nil
	}
	min, ok1 := cronField(f[0], 0, 59)
	hour, ok2 := cronField(f[1], 0, 23)
	dom, ok3 := cronField(f[2], 1, 31)
	mon, ok4 := cronField(f[3], 1, 12)
	dow, ok5 := cronField(f[4], 0, 7)
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
		return nil
	}
	if dow[7] {
		dow[0] = true
	}
	anyDom, anyDow := f[2] == "*", f[4] == "*"
	return func(d time.Time) bool {
		if !min[d.Minute()] || !hour[d.Hour()] || !mon[int(d.Month())] {
			return false
		}
		a, b := dom[d.Day()], dow[int(d.Weekday())]
		switch {
		case anyDom && anyDow:
			return true
		case anyDom:
			return b
		case anyDow:
			return a
		}
		return a || b // como en cron: con los dos restringidos basta uno
	}
}

// wfMatcher dice si un minuto (hora local) toca. nil si el disparador no es por tiempo o no es válido.
func wfMatcher(t WfTrigger) func(time.Time) bool {
	switch t.Kind {
	case "times":
		var mins []int
		for _, x := range t.Times {
			if v, ok := hmOf(x); ok {
				mins = append(mins, v)
			}
		}
		if len(mins) == 0 {
			return nil
		}
		days := t.Days
		return func(d time.Time) bool {
			return (len(days) == 0 || slices.Contains(days, int(d.Weekday()))) && slices.Contains(mins, d.Hour()*60+d.Minute())
		}
	case "interval":
		every := max(1, t.Every)
		f, _ := hmOf(t.From)
		switch t.Unit {
		case "min":
			return func(d time.Time) bool { return (d.Hour()*60+d.Minute())%every == 0 }
		case "h":
			return func(d time.Time) bool {
				return d.Minute() == f%60 && (d.Hour()*60-(f-f%60)+1440)%(every*60) == 0
			}
		case "d":
			return func(d time.Time) bool {
				day := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC).Unix() / 86400
				return d.Hour()*60+d.Minute() == f && day%int64(every) == 0
			}
		}
	case "once":
		at, err := time.ParseInLocation("2006-01-02 15:04", t.Date+" "+t.Time, time.Local)
		if err != nil {
			return nil
		}
		return func(d time.Time) bool { return d.Equal(at) }
	case "cron":
		return cronMatcher(t.Expr)
	}
	return nil
}

// wfNext calcula las próximas n ejecuciones (ms) buscando minuto a minuto hasta 40 días.
func wfNext(t WfTrigger, n int) []int64 {
	out := []int64{}
	now := time.Now()
	if t.Kind == "once" {
		at, err := time.ParseInLocation("2006-01-02 15:04", t.Date+" "+t.Time, time.Local)
		if err == nil && at.After(now) {
			out = append(out, at.UnixMilli())
		}
		return out
	}
	match := wfMatcher(t)
	if match == nil {
		return out
	}
	d := now.Truncate(time.Minute).Add(time.Minute)
	for i := 0; i < 60*24*40 && len(out) < n; i++ {
		if match(d) {
			out = append(out, d.UnixMilli())
		}
		d = d.Add(time.Minute)
	}
	return out
}

/* ---------- Validación ---------- */

var wfStepTypes = []string{"message", "command", "wait", "save", "backup", "restart", "stop", "start", "condition", "webhook"}

func cfgStr(c map[string]any, k string) string {
	switch v := c[k].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

func cfgNum(c map[string]any, k string, def float64) float64 {
	switch v := c[k].(type) {
	case float64:
		return v
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			return f
		}
	}
	return def
}

func cfgBool(c map[string]any, k string) bool {
	v, _ := c[k].(bool)
	return v
}

func profileID(p string) string {
	for _, x := range wfProfiles {
		if p == x[0] || p == x[1] {
			return x[0]
		}
	}
	if p == "Completo" {
		return "all"
	}
	return ""
}

func wfCleanTrigger(t WfTrigger) (WfTrigger, error) {
	switch t.Kind {
	case "times":
		var times []string
		for _, x := range t.Times {
			if _, ok := hmOf(x); !ok {
				return t, bad("trigger", "La hora %q no es válida.", x)
			}
			if !slices.Contains(times, x) {
				times = append(times, x)
			}
		}
		if len(times) == 0 || len(times) > 48 {
			return t, bad("trigger", "Pon entre 1 y 48 horas.")
		}
		days := []int{}
		for _, d := range t.Days {
			if d < 0 || d > 6 {
				return t, bad("trigger", "Día no válido.")
			}
			if !slices.Contains(days, d) {
				days = append(days, d)
			}
		}
		if len(days) == 7 {
			days = []int{}
		}
		slices.Sort(times)
		slices.Sort(days)
		return WfTrigger{Kind: "times", Times: times, Days: days}, nil
	case "interval":
		lim := map[string]int{"min": 1440, "h": 24, "d": 365}[t.Unit]
		if lim == 0 {
			return t, bad("trigger", "Elige minutos, horas o días.")
		}
		if t.Every < 1 || t.Every > lim {
			return t, bad("trigger", "El intervalo va de 1 a %d.", lim)
		}
		from := t.From
		if t.Unit == "min" || from == "" {
			from = "00:00"
		}
		if _, ok := hmOf(from); !ok {
			return t, bad("trigger", "La hora de inicio no es válida.")
		}
		return WfTrigger{Kind: "interval", Every: t.Every, Unit: t.Unit, From: from}, nil
	case "once":
		if _, err := time.ParseInLocation("2006-01-02 15:04", t.Date+" "+t.Time, time.Local); err != nil {
			return t, bad("trigger", "La fecha o la hora no son válidas.")
		}
		return WfTrigger{Kind: "once", Date: t.Date, Time: t.Time}, nil
	case "cron":
		expr := strings.Join(strings.Fields(t.Expr), " ")
		if cronMatcher(expr) == nil {
			return t, bad("trigger", "La expresión cron no es válida.")
		}
		return WfTrigger{Kind: "cron", Expr: expr}, nil
	case "event":
		if !slices.Contains(WfEvents, t.Event) {
			return t, bad("trigger", "Ese evento no está disponible.")
		}
		out := WfTrigger{Kind: "event", Event: t.Event}
		if t.Event == "tps_low" {
			if t.Value < 1 || t.Value > 20 {
				return t, bad("trigger", "El TPS va de 1 a 20.")
			}
			out.Value = t.Value
		}
		return out, nil
	case "manual":
		return WfTrigger{Kind: "manual"}, nil
	}
	return t, bad("trigger", "Elige un disparador.")
}

func wfCleanStep(st *WfStep) error {
	if !slices.Contains(wfStepTypes, st.Type) {
		return bad("steps", "Tipo de paso desconocido.")
	}
	st.Name = strings.TrimSpace(st.Name)
	if st.Name == "" {
		st.Name = st.Type
	}
	if len([]rune(st.Name)) > 80 {
		return bad("steps", "El nombre de un paso es muy largo.")
	}
	c := st.Cfg
	if c == nil {
		c = map[string]any{}
	}
	out := map[string]any{}
	switch st.Type {
	case "message":
		t := strings.TrimSpace(cfgStr(c, "text"))
		if t == "" {
			return bad("steps", "“%s”: escribe el mensaje.", st.Name)
		}
		if len(t) > 1000 {
			return bad("steps", "“%s”: el mensaje es muy largo.", st.Name)
		}
		out["text"] = t
	case "command":
		cmd := strings.TrimSpace(strings.ReplaceAll(cfgStr(c, "cmd"), "\r", ""))
		if cmd == "" {
			return bad("steps", "“%s”: escribe al menos un comando.", st.Name)
		}
		if len(strings.Split(cmd, "\n")) > 50 || len(cmd) > 20000 {
			return bad("steps", "“%s”: demasiados comandos en un paso.", st.Name)
		}
		out["cmd"] = cmd
		out["expect"] = strings.TrimSpace(cfgStr(c, "expect"))
		to := int(cfgNum(c, "timeout", 60))
		if to < 1 || to > 3600 {
			return bad("steps", "“%s”: espera entre 1 y 3600 segundos.", st.Name)
		}
		out["timeout"] = to
	case "wait":
		unit := cfgStr(c, "unit")
		mult := map[string]float64{"s": 1, "min": 60, "h": 3600}[unit]
		amount := cfgNum(c, "amount", 0)
		if mult == 0 || amount <= 0 || amount*mult > 24*3600 {
			return bad("steps", "“%s”: espera entre 1 segundo y 24 horas.", st.Name)
		}
		out["amount"], out["unit"] = amount, unit
	case "backup":
		p := profileID(cfgStr(c, "profile"))
		if p == "" {
			p = "worlds"
		}
		out["profile"] = p
	case "restart":
		out["waitOnline"] = cfgBool(c, "waitOnline")
	case "condition":
		when, other := cfgStr(c, "when"), cfgStr(c, "otherwise")
		if !slices.Contains([]string{"players", "noplayers", "tps", "online"}, when) {
			return bad("steps", "“%s”: elige una condición.", st.Name)
		}
		if !slices.Contains([]string{"skip", "skip-next-3", "fail"}, other) {
			return bad("steps", "“%s”: elige qué pasa si no se cumple.", st.Name)
		}
		out["when"], out["otherwise"] = when, other
	case "webhook":
		raw := strings.TrimSpace(cfgStr(c, "url"))
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || len(raw) > 2048 {
			return bad("steps", "“%s”: la URL del webhook no es válida.", st.Name)
		}
		t := strings.TrimSpace(cfgStr(c, "text"))
		if t == "" || len(t) > 1900 {
			return bad("steps", "“%s”: escribe el mensaje (hasta 1900 caracteres).", st.Name)
		}
		out["url"], out["text"] = raw, t
	}
	st.Cfg = out
	return nil
}

func wfClean(in *Workflow) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return bad("name", "Ponle un nombre.")
	}
	if len([]rune(in.Name)) > 80 {
		return bad("name", "El nombre es muy largo.")
	}
	t, err := wfCleanTrigger(in.Trigger)
	if err != nil {
		return err
	}
	in.Trigger = t
	var stages [][]WfStep
	seen := map[string]bool{}
	n := 0
	for _, stage := range in.Stages {
		var keep []WfStep
		for _, st := range stage {
			if err := wfCleanStep(&st); err != nil {
				return err
			}
			if st.ID == "" || seen[st.ID] || len(st.ID) > 40 {
				st.ID = wfID("s")
			}
			seen[st.ID] = true
			keep = append(keep, st)
			n++
		}
		if len(keep) > 0 {
			stages = append(stages, keep)
		}
	}
	if n == 0 {
		return bad("steps", "Agrega al menos un paso.")
	}
	if n > wfMaxSteps {
		return bad("steps", "Un workflow tiene como mucho %d pasos.", wfMaxSteps)
	}
	in.Stages = stages
	return nil
}

/* ---------- API ---------- */

type WorkflowView struct {
	Workflow
	Next    int64  `json:"next,omitempty"`
	Running string `json:"running,omitempty"`
}

type WorkflowsView struct {
	TZ        string         `json:"tz"`
	MaxMin    int            `json:"maxMin"`
	Events    []string       `json:"events"`
	Profiles  [][2]string    `json:"profiles"`
	Workflows []WorkflowView `json:"workflows"`
}

// wfCopy hace una copia independiente (para responder sin tener el candado). Hay que tener e.mu.
func wfCopy(w *Workflow) Workflow {
	var out Workflow
	b, _ := json.Marshal(w)
	json.Unmarshal(b, &out)
	return out
}

func (m *Manager) runningOf(server, wf string) string {
	for id, a := range m.wf.active {
		if a.server == server && a.wf == wf {
			return id
		}
	}
	return ""
}

func (m *Manager) wfView(server string, w *Workflow) WorkflowView {
	return WorkflowView{Workflow: wfCopy(w), Running: m.runningOf(server, w.ID)}
}

func withNext(v WorkflowView) WorkflowView {
	if v.On {
		if n := wfNext(v.Trigger, 1); len(n) > 0 {
			v.Next = n[0]
		}
	}
	return v
}

func (m *Manager) Workflows(ctx context.Context, id string) (*WorkflowsView, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	e := m.wf
	e.mu.Lock()
	f := m.wfLoad(id)
	list := make([]WorkflowView, 0, len(f.Workflows))
	for _, w := range f.Workflows {
		list = append(list, m.wfView(id, w))
	}
	e.mu.Unlock()
	for i := range list {
		list[i] = withNext(list[i])
	}
	return &WorkflowsView{TZ: localTZ(), MaxMin: wfMaxMin(s.Meta), Events: WfEvents, Profiles: wfProfiles, Workflows: list}, nil
}

func (m *Manager) CreateWorkflow(ctx context.Context, id string, in Workflow, by string) (*WorkflowView, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := wfClean(&in); err != nil {
		return nil, err
	}
	now := time.Now()
	w := &Workflow{ID: wfID("w"), Name: in.Name, On: in.On, Trigger: in.Trigger, Stages: in.Stages, Created: now.UnixMilli(), Updated: now.UnixMilli(), Slot: now.Unix() / 60, Runs: []*WfRun{}}
	e := m.wf
	e.mu.Lock()
	f := m.wfLoad(id)
	if len(f.Workflows) >= 100 {
		e.mu.Unlock()
		return nil, bad("name", "Este servidor ya tiene 100 workflows.")
	}
	f.Workflows = append(f.Workflows, w)
	m.wfSave(id)
	v := m.wfView(id, w)
	e.mu.Unlock()
	m.Audit(by, "workflow.create", s.Name, w.Name)
	v = withNext(v)
	return &v, nil
}

func (m *Manager) UpdateWorkflow(ctx context.Context, id, wid string, in Workflow, by string) (*WorkflowView, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := wfClean(&in); err != nil {
		return nil, err
	}
	e := m.wf
	e.mu.Lock()
	f := m.wfLoad(id)
	w := f.find(wid)
	if w == nil {
		e.mu.Unlock()
		return nil, bad("conflict", "Ese workflow ya no existe.")
	}
	if w.Trigger.Kind != in.Trigger.Kind || !w.On && in.On {
		w.Slot = time.Now().Unix() / 60 // al cambiar el horario no se dispara por el minuto en curso
	}
	w.Name, w.On, w.Trigger, w.Stages, w.Updated = in.Name, in.On, in.Trigger, in.Stages, time.Now().UnixMilli()
	m.wfSave(id)
	v := m.wfView(id, w)
	e.mu.Unlock()
	m.Audit(by, "workflow.update", s.Name, w.Name)
	v = withNext(v)
	return &v, nil
}

func (m *Manager) ToggleWorkflow(ctx context.Context, id, wid string, on bool, by string) (*WorkflowView, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	e := m.wf
	e.mu.Lock()
	w := m.wfLoad(id).find(wid)
	if w == nil {
		e.mu.Unlock()
		return nil, bad("conflict", "Ese workflow ya no existe.")
	}
	if on && !w.On {
		w.Slot = time.Now().Unix() / 60
	}
	w.On = on
	m.wfSave(id)
	v := m.wfView(id, w)
	e.mu.Unlock()
	act := "workflow.pause"
	if on {
		act = "workflow.resume"
	}
	m.Audit(by, act, s.Name, w.Name)
	v = withNext(v)
	return &v, nil
}

func (m *Manager) DeleteWorkflow(ctx context.Context, id, wid, by string) error {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	e := m.wf
	e.mu.Lock()
	f := m.wfLoad(id)
	w := f.find(wid)
	if w == nil {
		e.mu.Unlock()
		return nil
	}
	for _, a := range e.active {
		if a.server == id && a.wf == wid {
			a.cancel(errWfGone)
		}
	}
	f.Workflows = slices.DeleteFunc(f.Workflows, func(x *Workflow) bool { return x.ID == wid })
	m.wfSave(id)
	e.mu.Unlock()
	m.Audit(by, "workflow.delete", s.Name, w.Name)
	return nil
}

func (m *Manager) RunWorkflow(ctx context.Context, id, wid, by string) (*WfRun, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	run, err := m.wfStart(s, wid, "Manual")
	if err == nil {
		m.Audit(by, "workflow.run", s.Name, wid)
	}
	return run, err
}

func (m *Manager) CancelWorkflowRun(ctx context.Context, id, wid, rid, by string) error {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	e := m.wf
	e.mu.Lock()
	a := e.active[rid]
	e.mu.Unlock()
	if a == nil || a.server != id || a.wf != wid {
		return bad("conflict", "Esa ejecución ya terminó.")
	}
	a.cancel(errWfCancel)
	m.Audit(by, "workflow.cancel", s.Name, wid)
	return nil
}

func (m *Manager) PreviewTrigger(t WfTrigger) ([]int64, error) {
	ct, err := wfCleanTrigger(t)
	if err != nil {
		return nil, err
	}
	return wfNext(ct, 4), nil
}

func (m *Manager) SetWorkflowMax(ctx context.Context, id string, mins int, by string) error {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	if mins < 1 || mins > 1440 {
		return bad("maxMin", "Pon entre 1 y 1440 minutos.")
	}
	s.Meta = MergeMeta(s.Meta, map[string]any{"workflowMaxMin": mins})
	if err := m.Reg.Save(ctx, s); err != nil {
		return err
	}
	m.Audit(by, "workflow.limit", s.Name, fmt.Sprintf("%d min", mins))
	return nil
}

/* ---------- Ejecución ---------- */

// wfStart crea la ejecución y la lanza en su propia goroutine. No espera nada del resto del panel.
func (m *Manager) wfStart(s *Server, wid, by string) (*WfRun, error) {
	e := m.wf
	e.mu.Lock()
	defer e.mu.Unlock()
	f := m.wfLoad(s.ID)
	w := f.find(wid)
	if w == nil {
		return nil, bad("conflict", "Ese workflow ya no existe.")
	}
	if len(w.Stages) == 0 {
		return nil, bad("steps", "Este workflow no tiene pasos.")
	}
	now := time.Now().UnixMilli()
	if rid := m.runningOf(s.ID, wid); rid != "" {
		n := 0
		for _, r := range w.Runs {
			if r.ID == rid {
				n = r.N
			}
		}
		if by == "Programado" {
			// No se encima: queda anotado que esta vez no corrió.
			w.Seq++
			w.Runs = append([]*WfRun{{ID: wfID("r"), N: w.Seq, At: now, End: now, By: by, Status: "skipped", Error: fmt.Sprintf("No corrió: la ejecución #%d seguía en curso.", n), Stages: [][]WfStep{}, Steps: map[string]*WfStepRun{}}}, w.Runs...)
			w.Runs = trimRuns(w.Runs)
			m.wfSave(s.ID)
		}
		return nil, bad("conflict", "Ya se está ejecutando (#%d).", n)
	}
	limit := wfMaxMin(s.Meta)
	w.Seq++
	stages := wfCopy(&Workflow{Stages: w.Stages}).Stages
	run := &WfRun{ID: wfID("r"), N: w.Seq, At: now, By: by, Status: "running", Limit: limit, Stages: stages, Steps: map[string]*WfStepRun{}}
	for _, st := range stages {
		for _, x := range st {
			run.Steps[x.ID] = &WfStepRun{Status: "pending", Logs: []string{}}
		}
	}
	w.Runs = trimRuns(append([]*WfRun{run}, w.Runs...))
	base, cancel := context.WithCancelCause(context.Background())
	ctx, stop := context.WithTimeoutCause(base, time.Duration(limit)*time.Minute, errWfTimeout)
	e.active[run.ID] = &wfActive{server: s.ID, wf: wid, cancel: cancel}
	m.wfSave(s.ID)
	out := *run
	go m.wfExecute(ctx, func() { stop(); cancel(nil) }, s, w.Name, run)
	return &out, nil
}

func trimRuns(r []*WfRun) []*WfRun {
	if len(r) > wfKeepRuns {
		return r[:wfKeepRuns]
	}
	return r
}

type wfResult struct {
	skip int  // etapas siguientes a omitir
	stop bool // omitir todo lo que sigue
}

func (m *Manager) wfExecute(ctx context.Context, done func(), s *Server, name string, run *WfRun) {
	defer done()
	e := m.wf
	defer func() {
		e.mu.Lock()
		delete(e.active, run.ID)
		e.mu.Unlock()
	}()
	defer func() {
		if r := recover(); r != nil {
			m.Log.Error("workflow", "servidor", s.Name, "panic", r)
			m.wfFinish(s.ID, run, "fail", "Error interno del panel.")
		}
	}()
	by := "workflow:" + name
	skip, failed, stopRest := 0, false, false
	for _, stage := range run.Stages {
		if failed || stopRest || skip > 0 || ctx.Err() != nil {
			why := "Omitido"
			if skip > 0 {
				skip--
				why = "Omitido por la condición"
			}
			for _, st := range stage {
				m.wfStep(s.ID, run, st.ID, "skipped", why)
			}
			continue
		}
		res := make([]wfResult, len(stage))
		errs := make([]error, len(stage))
		var wg sync.WaitGroup
		for i, st := range stage {
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() {
					if r := recover(); r != nil {
						errs[i] = fmt.Errorf("error interno: %v", r)
					}
				}()
				m.wfStep(s.ID, run, st.ID, "running", "")
				lg := func(f string, a ...any) { m.wfLog(run, st.ID, fmt.Sprintf(f, a...)) }
				res[i], errs[i] = m.runStep(ctx, s, by, name, st, lg)
			}()
		}
		wg.Wait()
		for i, st := range stage {
			switch {
			case errs[i] != nil && ctx.Err() != nil:
				m.wfStep(s.ID, run, st.ID, "fail", m.cutReason(ctx, run))
				failed = true
			case errs[i] != nil:
				m.wfStep(s.ID, run, st.ID, "fail", "Error: "+errs[i].Error())
				failed = true
			default:
				m.wfStep(s.ID, run, st.ID, "ok", "")
				skip = max(skip, res[i].skip)
				stopRest = stopRest || res[i].stop
			}
		}
	}
	switch cause := context.Cause(ctx); {
	case ctx.Err() != nil && errors.Is(cause, errWfTimeout):
		m.wfFinish(s.ID, run, "timeout", fmt.Sprintf("Se cortó al pasar el límite de %d min.", run.Limit))
	case ctx.Err() != nil && errors.Is(cause, errWfGone):
		m.wfFinish(s.ID, run, "cancelled", "Se borró el workflow mientras corría.")
	case ctx.Err() != nil:
		m.wfFinish(s.ID, run, "cancelled", "Cancelado a mano.")
	case failed:
		m.wfFinish(s.ID, run, "fail", "")
	default:
		m.wfFinish(s.ID, run, "ok", "")
	}
}

func (m *Manager) cutReason(ctx context.Context, run *WfRun) string {
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errWfTimeout):
		return fmt.Sprintf("Cortado: pasó el límite de %d min", run.Limit)
	case errors.Is(cause, errWfGone):
		return "Cortado: se borró el workflow"
	}
	return "Cancelado"
}

func (m *Manager) wfLog(run *WfRun, step, line string) {
	if len(line) > 500 {
		line = line[:500] + "…"
	}
	e := m.wf
	e.mu.Lock()
	defer e.mu.Unlock()
	if sr := run.Steps[step]; sr != nil {
		sr.Logs = append(sr.Logs, line)
		if len(sr.Logs) > wfLogLines {
			sr.Logs = append([]string{"…"}, sr.Logs[len(sr.Logs)-wfLogLines+1:]...)
		}
	}
}

func (m *Manager) wfStep(server string, run *WfRun, step, status, line string) {
	e := m.wf
	e.mu.Lock()
	defer e.mu.Unlock()
	sr := run.Steps[step]
	if sr == nil {
		return
	}
	now := time.Now().UnixMilli()
	sr.Status = status
	if status == "running" {
		sr.Start = now
	} else if sr.Start > 0 {
		sr.End = now
	}
	if line != "" {
		sr.Logs = append(sr.Logs, line)
	}
	m.wfSave(server)
}

func (m *Manager) wfFinish(server string, run *WfRun, status, msg string) {
	e := m.wf
	e.mu.Lock()
	defer e.mu.Unlock()
	run.Status, run.Error, run.End = status, msg, time.Now().UnixMilli()
	for _, sr := range run.Steps {
		if sr.Status == "pending" || sr.Status == "running" {
			sr.Status = "skipped"
		}
	}
	m.wfSave(server)
	// Aviso para quien no tenga la página abierta.
	name := ""
	for _, w := range m.wfLoad(server).Workflows {
		for _, r := range w.Runs {
			if r == run {
				name = w.Name
			}
		}
	}
	if name == "" || status == "cancelled" || status == "skipped" {
		return
	}
	kind, title, body := "ok", name+" terminó", fmt.Sprintf("#%d", run.N)
	switch status {
	case "timeout":
		kind, title = "error", name+" se cortó"
	case "fail":
		kind, title = "error", name+" falló"
		if msg != "" {
			body = msg
		}
	}
	go m.Notify(context.Background(), server, kind, title, body, "/tareas", "wf:"+run.ID)
}

/* ---------- Pasos ---------- */

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func consoleSize(dir string) int64 {
	if st, err := os.Stat(ConsoleLog(dir)); err == nil {
		return st.Size()
	}
	return 0
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

// tailConsole lee lo que la consola escriba desde off hasta que match acierte, pase wait o se corte el contexto.
// Con match nil solo junta lo que salga en ese tiempo.
func tailConsole(ctx context.Context, dir string, off int64, match func(string) bool, wait time.Duration) (hit string, lines []string, err error) {
	path := ConsoleLog(dir)
	rest := ""
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		if err := sleepCtx(ctx, 200*time.Millisecond); err != nil {
			return "", lines, err
		}
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		if st, _ := f.Stat(); st != nil && st.Size() < off {
			off = 0
		}
		f.Seek(off, io.SeekStart)
		b, _ := io.ReadAll(io.LimitReader(f, 1<<20))
		f.Close()
		off += int64(len(b))
		parts := strings.Split(rest+string(b), "\n")
		rest = parts[len(parts)-1]
		for _, ln := range parts[:len(parts)-1] {
			ln = ansiRe.ReplaceAllString(strings.TrimRight(ln, "\r"), "")
			if len(lines) < 400 {
				lines = append(lines, ln)
			}
			if match != nil && match(ln) {
				return ln, lines, nil
			}
		}
	}
	return "", lines, nil
}

func (m *Manager) mustOnline(ctx context.Context, s *Server) (*View, error) {
	if s.Control != "manage" {
		return nil, ErrObserved
	}
	v, err := m.View(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	if v.State != "online" {
		return v, errors.New("el servidor no está en línea")
	}
	return v, nil
}

var (
	savedRe = regexp.MustCompile(`Saved the game|Saved the world|Unknown or incomplete command`)
	tpsRe   = regexp.MustCompile(`TPS from last[^:]*:\s*\*?([\d.]+)`)
	noCmdRe = regexp.MustCompile(`Unknown or incomplete command|Unknown command`)
)

// readTPS pregunta el TPS (Paper, Purpur, Folia y similares). Vanilla no tiene el comando.
func (m *Manager) readTPS(s *Server) (float64, error) {
	if t, ok := lastTicks(s.ID); ok {
		return t.TPS, nil
	}
	lines, ok := m.ask(s, "tps", regexp.MustCompile(tpsRe.String()+`|`+noCmdRe.String()), 6*time.Second)
	if !ok {
		return 0, errors.New("el servidor no respondió al comando tps")
	}
	ln := ansiRe.ReplaceAllString(lines[len(lines)-1], "")
	ln = codeRe.ReplaceAllString(ln, "")
	if mm := tpsRe.FindStringSubmatch(ln); mm != nil {
		return strconv.ParseFloat(strings.TrimSuffix(mm[1], "."), 64)
	}
	return 0, errors.New("este servidor no tiene el comando tps (sí lo tienen Paper, Purpur y Folia)")
}

func cmdLines(cmd string) []string {
	var out []string
	for _, l := range strings.Split(cmd, "\n") {
		l = strings.TrimPrefix(strings.TrimSpace(l), "/")
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// waitState espera a que el servidor llegue a un estado (o deje de estar, con leave).
func (m *Manager) waitState(ctx context.Context, id string, ok func(*View) bool, limit time.Duration) (*View, error) {
	deadline := time.Now().Add(limit)
	for {
		v, err := m.View(ctx, id)
		if err != nil {
			return nil, err
		}
		if ok(v) {
			return v, nil
		}
		if time.Now().After(deadline) {
			return v, fmt.Errorf("pasaron %s y sigue en %s", limit, v.State)
		}
		if err := sleepCtx(ctx, 2*time.Second); err != nil {
			return v, err
		}
	}
}

func (m *Manager) runStep(ctx context.Context, s *Server, by, wname string, st WfStep, lg func(string, ...any)) (wfResult, error) {
	c := st.Cfg
	switch st.Type {
	case "message":
		if _, err := m.mustOnline(ctx, s); err != nil {
			return wfResult{}, err
		}
		for _, l := range strings.Split(cfgStr(c, "text"), "\n") {
			if l = strings.TrimSpace(l); l == "" {
				continue
			}
			if err := Send(s.Dir, "say "+l); err != nil {
				return wfResult{}, err
			}
			lg("> say %s", l)
		}
		return wfResult{}, nil

	case "command":
		if _, err := m.mustOnline(ctx, s); err != nil {
			return wfResult{}, err
		}
		off := consoleSize(s.Dir)
		lines := cmdLines(cfgStr(c, "cmd"))
		for _, l := range lines {
			if err := Send(s.Dir, l); err != nil {
				return wfResult{}, err
			}
			lg("> %s", l)
		}
		m.Audit(by, "server.command", s.Name, strings.Join(lines, " · "))
		expect := cfgStr(c, "expect")
		if expect == "" {
			_, out, err := tailConsole(ctx, s.Dir, off, nil, 1500*time.Millisecond)
			for i, l := range out {
				if i == 15 {
					lg("…")
					break
				}
				lg("%s", l)
			}
			return wfResult{}, err
		}
		to := time.Duration(cfgNum(c, "timeout", 60)) * time.Second
		lg("Esperando “%s” en la consola (%s)", expect, to)
		low := strings.ToLower(expect)
		hit, _, err := tailConsole(ctx, s.Dir, off, func(l string) bool { return strings.Contains(strings.ToLower(l), low) }, to)
		if err != nil {
			return wfResult{}, err
		}
		if hit == "" {
			return wfResult{}, fmt.Errorf("no apareció en %s", to)
		}
		lg("%s", hit)
		return wfResult{}, nil

	case "wait":
		mult := map[string]time.Duration{"s": time.Second, "min": time.Minute, "h": time.Hour}[cfgStr(c, "unit")]
		d := time.Duration(cfgNum(c, "amount", 1) * float64(mult))
		lg("Esperando %s", d)
		return wfResult{}, sleepCtx(ctx, d)

	case "save":
		if _, err := m.mustOnline(ctx, s); err != nil {
			return wfResult{}, err
		}
		off := consoleSize(s.Dir)
		if err := Send(s.Dir, "save-all flush"); err != nil {
			return wfResult{}, err
		}
		lg("> save-all flush")
		hit, _, err := tailConsole(ctx, s.Dir, off, savedRe.MatchString, 2*time.Minute)
		if err != nil {
			return wfResult{}, err
		}
		if hit == "" || noCmdRe.MatchString(hit) {
			return wfResult{}, errors.New("el servidor no confirmó el guardado en 2 min")
		}
		lg("%s", hit)
		return wfResult{}, nil

	case "backup":
		return wfResult{}, m.wfBackup(ctx, s, by, wname, cfgStr(c, "profile"), lg)

	case "start", "stop", "restart":
		return wfResult{}, m.wfPower(ctx, s, by, st.Type, cfgBool(c, "waitOnline"), lg)

	case "condition":
		return m.wfCondition(ctx, s, cfgStr(c, "when"), cfgStr(c, "otherwise"), lg)

	case "webhook":
		return wfResult{}, wfWebhook(ctx, cfgStr(c, "url"), cfgStr(c, "text"), lg)
	}
	return wfResult{}, errors.New("tipo de paso desconocido")
}

func (m *Manager) wfBackup(ctx context.Context, s *Server, by, wname, profile string, lg func(string, ...any)) error {
	srcs := m.backupSources(ctx, s)
	var items []string
	switch profileID(profile) {
	case "all":
		for _, x := range srcs {
			if x.ID != "logs" {
				items = append(items, x.ID)
			}
		}
	case "config":
		for _, x := range srcs {
			if x.ID == "config" {
				items = append(items, x.ID)
			}
		}
	case "plan":
		items = backupPlan(s.Meta).Items
	default:
		for _, x := range srcs {
			if x.Group == "worlds" {
				items = append(items, x.ID)
			}
		}
	}
	if len(items) == 0 {
		return errors.New("con ese perfil no hay nada que respaldar")
	}
	job, err := m.startBackup(ctx, ctx, s.ID, BackupReq{Items: items, Format: "zip", Note: "Workflow: " + wname}, "manual", by)
	if err != nil {
		return err
	}
	lg("Respaldo iniciado")
	last := ""
	for {
		snap := job.Snapshot()
		if snap.Done {
			if snap.Error != "" {
				return errors.New(snap.Error)
			}
			id, _ := snap.Result["backup"].(string)
			size, _ := snap.Result["size"].(int64)
			lg("Listo: #%s · %s", id, humanBytes(size))
			return nil
		}
		for _, stg := range snap.Stages {
			if stg.State == "running" && stg.Label != last {
				last = stg.Label
				lg("%s", stg.Label)
			}
		}
		if ctx.Err() != nil {
			// El respaldo ve el mismo contexto: se detiene y borra el archivo a medias.
			lg("Deteniendo el respaldo…")
			for i := 0; i < 60 && !job.Snapshot().Done; i++ {
				time.Sleep(500 * time.Millisecond)
			}
			return ctx.Err()
		}
		sleepCtx(ctx, time.Second)
	}
}

func (m *Manager) wfPower(ctx context.Context, s *Server, by, action string, waitOnline bool, lg func(string, ...any)) error {
	if s.Control != "manage" {
		return ErrObserved
	}
	before, err := m.View(ctx, s.ID)
	if err != nil {
		return err
	}
	online := func(v *View) bool { return v.State == "online" || v.Crashed }
	switch action {
	case "start":
		if before.State == "online" {
			lg("Ya estaba en línea")
			return nil
		}
		if before.State == "offline" || before.Crashed {
			if err := m.Power(ctx, s.ID, "start", by); err != nil {
				return err
			}
		}
		lg("Arrancando…")
		v, err := m.waitState(ctx, s.ID, online, 10*time.Minute)
		if err != nil {
			return err
		}
		if v.Crashed {
			return errors.New("no arrancó: se cayó al iniciar")
		}
		lg("En línea")
	case "stop":
		if before.State == "offline" {
			lg("Ya estaba apagado")
			return nil
		}
		if err := m.Power(ctx, s.ID, "stop", by); err != nil {
			return err
		}
		lg("Deteniendo…")
		if _, err := m.waitState(ctx, s.ID, func(v *View) bool { return v.State == "offline" }, 5*time.Minute); err != nil {
			return err
		}
		lg("Apagado")
	case "restart":
		if err := m.Power(ctx, s.ID, "restart", by); err != nil {
			return err
		}
		lg("Reiniciando…")
		if !waitOnline {
			return nil
		}
		v, err := m.waitState(ctx, s.ID, func(v *View) bool {
			return v.Crashed || v.State == "online" && (before.State != "online" || v.Since != before.Since)
		}, 10*time.Minute)
		if err != nil {
			return err
		}
		if v.Crashed {
			return errors.New("se cayó al volver a arrancar")
		}
		lg("En línea de nuevo")
	}
	return nil
}

func (m *Manager) wfCondition(ctx context.Context, s *Server, when, otherwise string, lg func(string, ...any)) (wfResult, error) {
	v, err := m.View(ctx, s.ID)
	if err != nil {
		return wfResult{}, err
	}
	var ok bool
	switch when {
	case "players":
		ok = v.State == "online" && v.Players > 0
		lg("%d %s conectados", v.Players, plural(v.Players, "jugador", "jugadores"))
	case "noplayers":
		ok = v.Players == 0
		lg("%d %s conectados", v.Players, plural(v.Players, "jugador", "jugadores"))
	case "online":
		ok = v.State == "online"
		lg("Estado: %s", v.State)
	case "tps":
		if v.State != "online" {
			return wfResult{}, errors.New("el servidor no está en línea para leer el TPS")
		}
		tps, err := m.readTPS(s)
		if err != nil {
			return wfResult{}, err
		}
		ok = tps < 18
		lg("TPS: %.1f", tps)
	}
	if ok {
		lg("Se cumple")
		return wfResult{}, nil
	}
	switch otherwise {
	case "skip-next-3":
		lg("No se cumple: se omiten las 3 etapas siguientes")
		return wfResult{skip: 3}, nil
	case "fail":
		return wfResult{}, errors.New("no se cumple la condición")
	}
	lg("No se cumple: se omite el resto")
	return wfResult{stop: true}, nil
}

var wfHTTP = &http.Client{Timeout: 15 * time.Second}

func wfWebhook(ctx context.Context, raw, text string, lg func(string, ...any)) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("la URL no es válida")
	}
	body, _ := json.Marshal(map[string]string{"content": text, "text": text, "username": "UltraConsole"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "UltraConsole")
	lg("POST %s", u.Host)
	res, err := wfHTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("no se pudo conectar con %s", u.Host)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 300))
	if res.StatusCode >= 300 {
		return fmt.Errorf("respondió %d %s", res.StatusCode, strings.TrimSpace(string(b)))
	}
	lg("Respondió %d", res.StatusCode)
	return nil
}

/* ---------- Programador y eventos ---------- */

// workflowLoop revisa cada 10 s qué minutos pasaron y lanza lo que tocaba. Tras una suspensión
// se recuperan como mucho los últimos 3 minutos; el resto se da por perdido.
func (m *Manager) workflowLoop(ctx context.Context) {
	last := time.Now().Truncate(time.Minute).Add(-time.Minute)
	tk := time.NewTicker(10 * time.Second)
	defer tk.Stop()
	for {
		now := time.Now().Truncate(time.Minute)
		if now.After(last) {
			from := last.Add(time.Minute)
			if now.Sub(from) > 3*time.Minute {
				from = now.Add(-3 * time.Minute)
			}
			for t := from; !t.After(now); t = t.Add(time.Minute) {
				m.wfTick(ctx, t)
			}
			last = now
		}
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
		}
	}
}

func (m *Manager) wfTick(ctx context.Context, t time.Time) {
	list, err := m.Reg.List(ctx)
	if err != nil {
		return
	}
	slot := t.Unix() / 60
	lt := t.In(time.Local)
	e := m.wf
	for _, s := range list {
		if s.Status != "ready" {
			continue
		}
		var due []string
		e.mu.Lock()
		f := m.wfLoad(s.ID)
		for _, w := range f.Workflows {
			if !w.On || w.Slot >= slot {
				continue
			}
			if match := wfMatcher(w.Trigger); match != nil && match(lt) {
				w.Slot = slot
				due = append(due, w.ID)
			}
		}
		if len(due) > 0 {
			m.wfSave(s.ID)
		}
		e.mu.Unlock()
		for _, wid := range due {
			m.wfStart(s, wid, "Programado")
		}
	}
}

type wfSub struct {
	wf, event string
	value     float64
}

type wfSeen struct {
	state   string
	crashed bool
	players int
}

// workflowEvents mira cada 5 s el estado de los servidores con workflows por evento.
func (m *Manager) workflowEvents(ctx context.Context) {
	prev := map[string]wfSeen{}
	tk := time.NewTicker(5 * time.Second)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
		}
		list, err := m.Reg.List(ctx)
		if err != nil {
			continue
		}
		e := m.wf
		subs := map[string][]wfSub{}
		e.mu.Lock()
		for _, s := range list {
			if s.Status != "ready" {
				continue
			}
			for _, w := range m.wfLoad(s.ID).Workflows {
				if w.On && w.Trigger.Kind == "event" {
					subs[s.ID] = append(subs[s.ID], wfSub{w.ID, w.Trigger.Event, w.Trigger.Value})
				}
			}
		}
		e.mu.Unlock()
		for id := range prev {
			if subs[id] == nil {
				delete(prev, id)
			}
		}
		for _, s := range list {
			ss := subs[s.ID]
			if len(ss) == 0 {
				continue
			}
			v, err := m.View(ctx, s.ID)
			if err != nil {
				continue
			}
			cur := wfSeen{v.State, v.Crashed, v.Players}
			p, had := prev[s.ID]
			prev[s.ID] = cur
			for _, sub := range ss {
				fire := false
				switch sub.event {
				case "server_start":
					fire = had && p.state != "online" && cur.state == "online"
				case "server_crash":
					fire = had && (cur.crashed && !p.crashed || cur.state == "restarting" && p.state != "restarting")
				case "player_join":
					fire = had && cur.state == "online" && cur.players > p.players
				case "empty":
					fire = had && cur.state == "online" && p.players > 0 && cur.players == 0
				case "tps_low":
					if cur.state == "online" {
						m.wfCheckTPS(s, ss)
					}
				}
				if fire {
					go m.wfStart(s, sub.wf, "Evento")
				}
			}
		}
	}
}

// wfCheckTPS lee el TPS como mucho una vez por minuto y dispara al bajar del umbral (no mientras siga bajo).
func (m *Manager) wfCheckTPS(s *Server, subs []wfSub) {
	e := m.wf
	e.mu.Lock()
	if e.tpsBusy[s.ID] || e.tpsNo[s.ID] || time.Since(e.tpsAt[s.ID]) < time.Minute {
		e.mu.Unlock()
		return
	}
	e.tpsBusy[s.ID] = true
	e.tpsAt[s.ID] = time.Now()
	e.mu.Unlock()
	go func() {
		tps, err := m.readTPS(s)
		e.mu.Lock()
		e.tpsBusy[s.ID] = false
		if err != nil {
			if strings.Contains(err.Error(), "no tiene el comando") {
				e.tpsNo[s.ID] = true
			}
			e.mu.Unlock()
			return
		}
		var fire []string
		for _, sub := range subs {
			if sub.event != "tps_low" {
				continue
			}
			low := tps < sub.value
			if low && !e.tpsLow[sub.wf] {
				fire = append(fire, sub.wf)
			}
			e.tpsLow[sub.wf] = low
		}
		e.mu.Unlock()
		for _, wid := range fire {
			m.wfStart(s, wid, "Evento")
		}
	}()
}
