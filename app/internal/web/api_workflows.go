package web

import (
	"net/http"

	"ultraconsole/internal/account"
	"ultraconsole/internal/servers"
)

func (a *serversAPI) workflows(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	v, err := a.m.Workflows(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (a *serversAPI) workflowCreate(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.Workflow
	if err := decodeN(r, &req, 512<<10); err != nil {
		writeError(w, a.log, err)
		return
	}
	v, err := a.m.CreateWorkflow(r.Context(), r.PathValue("id"), req, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 201, v)
}

func (a *serversAPI) workflowUpdate(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.Workflow
	if err := decodeN(r, &req, 512<<10); err != nil {
		writeError(w, a.log, err)
		return
	}
	v, err := a.m.UpdateWorkflow(r.Context(), r.PathValue("id"), r.PathValue("wid"), req, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (a *serversAPI) workflowToggle(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		On bool `json:"on"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	v, err := a.m.ToggleWorkflow(r.Context(), r.PathValue("id"), r.PathValue("wid"), req.On, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (a *serversAPI) workflowDelete(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	if err := a.m.DeleteWorkflow(r.Context(), r.PathValue("id"), r.PathValue("wid"), id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *serversAPI) workflowRun(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	run, err := a.m.RunWorkflow(r.Context(), r.PathValue("id"), r.PathValue("wid"), id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 202, map[string]any{"run": run})
}

func (a *serversAPI) workflowCancel(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	if err := a.m.CancelWorkflowRun(r.Context(), r.PathValue("id"), r.PathValue("wid"), r.PathValue("rid"), id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *serversAPI) workflowPreview(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Trigger servers.WfTrigger `json:"trigger"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	next, err := a.m.PreviewTrigger(req.Trigger)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"next": next})
}

func (a *serversAPI) workflowSettings(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		MaxMin int `json:"maxMin"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.m.SetWorkflowMax(r.Context(), r.PathValue("id"), req.MaxMin, id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(204)
}
