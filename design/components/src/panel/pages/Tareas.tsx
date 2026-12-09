import { AlertDialog, Button, Dropdown, Label, Spinner, Tooltip, toast } from "@heroui/react";
import { IconArrowLeft, IconChevronRight, IconDots, IconHourglass, IconPencil, IconPlayerPlay, IconPlayerStop, IconPlus, IconSettings, IconTemplate, IconTrash } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useCallback, useEffect, useState } from "react";
import { EASE } from "../../ui";
import { api, messageOf } from "../api";
import { Dot, Page, PageHeader, Toggle, stagger } from "../common";
import { navigate } from "../router";
import { useServer } from "../server";
import { StepEditor, TriggerEditor, fieldCls } from "./tareas/Editors";
import { Graph, StatusIcon } from "./tareas/Graph";
import { useCan } from "../team";
import { STEP_META, TEMPLATES, allSteps, fmtNext, fmtWhen, newStep, runDur, stepDur, triggerText, type Run, type Step, type Workflow, type WorkflowsView } from "./tareas/model";

const base = (sid: string) => `/api/servers/${encodeURIComponent(sid)}/workflows`;

/** Datos reales del servidor; se refrescan seguido mientras algo corre. */
function useWorkflows(sid: string) {
  const [data, setData] = useState<WorkflowsView | null>(null);
  const [error, setError] = useState<string | null>(null);
  const load = useCallback(async () => {
    try {
      const v = await api.get<WorkflowsView>(base(sid));
      setData(v);
      setError(null);
    } catch (e) {
      setError(messageOf(e));
    }
  }, [sid]);
  const busy = !!data?.workflows.some((w) => w.running);
  useEffect(() => {
    load();
    const id = setInterval(() => document.visibilityState === "visible" && load(), busy ? 1500 : 8000);
    return () => clearInterval(id);
  }, [load, busy]);
  const patch = (w: Workflow) => setData((d) => (d ? { ...d, workflows: d.workflows.some((x) => x.id === w.id) ? d.workflows.map((x) => (x.id === w.id ? w : x)) : [...d.workflows, w] } : d));
  const drop = (id: string) => setData((d) => (d ? { ...d, workflows: d.workflows.filter((x) => x.id !== id) } : d));
  return { data, error, load, patch, drop };
}
type Store = ReturnType<typeof useWorkflows>;

function Confirm({ open, title, body, action, danger, busy, onConfirm, onClose }: { open: boolean; title: string; body: string; action: string; danger?: boolean; busy?: boolean; onConfirm: () => void; onClose: () => void }) {
  return (
    <AlertDialog.Backdrop isOpen={open} onOpenChange={(v) => !v && onClose()}>
      <AlertDialog.Container>
        <AlertDialog.Dialog className="sm:max-w-[420px]">
          <AlertDialog.Header>
            <AlertDialog.Icon status={danger ? "danger" : "warning"} />
            <AlertDialog.Heading>{title}</AlertDialog.Heading>
          </AlertDialog.Header>
          <AlertDialog.Body>
            <p className="text-sm text-muted">{body}</p>
          </AlertDialog.Body>
          <AlertDialog.Footer>
            <Button slot="close" variant="secondary">
              Volver
            </Button>
            <Button variant={danger ? "danger" : "primary"} isDisabled={busy} onPress={onConfirm}>
              {busy && <Spinner size="sm" color="current" />}
              {action}
            </Button>
          </AlertDialog.Footer>
        </AlertDialog.Dialog>
      </AlertDialog.Container>
    </AlertDialog.Backdrop>
  );
}

/** Dónde se cambia el límite: se ve el valor y lleva directo a su sección en Ajustes. */
function LimitLink({ min, label = "Límite por ejecución" }: { min: number; label?: string }) {
  return (
    <Tooltip delay={300}>
      <button onClick={() => navigate("/ajustes#workflows")} className="group/lim flex items-center gap-1.5 text-muted transition-colors hover:text-foreground">
        <IconHourglass className="size-3.5" />
        {label} <span className="num text-foreground">{min} min</span>
        <IconSettings className="size-3.5 opacity-60 transition-opacity group-hover/lim:opacity-100" />
      </button>
      <Tooltip.Content className="max-w-64 text-xs">Si una ejecución pasa de este tiempo se corta y se liberan sus procesos. Se cambia en Ajustes › Workflows.</Tooltip.Content>
    </Tooltip>
  );
}

function useRunActions(sid: string, store: Store) {
  const run = async (w: Workflow) => {
    try {
      await api.post(`${base(sid)}/${w.id}/run`);
      await store.load();
      return true;
    } catch (e) {
      toast.danger("No se pudo ejecutar", { description: messageOf(e) });
      return false;
    }
  };
  const toggle = async (w: Workflow, on: boolean) => {
    store.patch({ ...w, on });
    try {
      store.patch(await api.post<Workflow>(`${base(sid)}/${w.id}/toggle`, { on }));
    } catch (e) {
      store.patch(w);
      toast.danger(on ? "No se pudo reanudar" : "No se pudo pausar", { description: messageOf(e) });
    }
  };
  const remove = async (w: Workflow) => {
    try {
      await api.del(`${base(sid)}/${w.id}`);
      store.drop(w.id);
      toast.success(`${w.name} eliminado`);
      return true;
    } catch (e) {
      toast.danger("No se pudo eliminar", { description: messageOf(e) });
      return false;
    }
  };
  return { run, toggle, remove };
}

/* ---------------------------------------------------------------- */

function MiniChain({ wf }: { wf: Workflow }) {
  const r = wf.runs.find((x) => x.status !== "skipped");
  const stages = r?.stages?.length ? r.stages : wf.stages;
  return (
    <span className="flex items-center gap-1">
      {stages.map((stage, i) => (
        <span key={stage[0]?.id ?? i} className="flex items-center gap-1">
          {i > 0 && <span className="h-px w-1.5 bg-[#333]" />}
          <span className="flex flex-col gap-0.5">
            {stage.map((s) => {
              const st = r?.steps[s.id]?.status ?? "pending";
              const bg = st === "ok" ? "bg-success" : st === "fail" ? "bg-danger" : st === "running" ? "bg-warning" : st === "skipped" ? "bg-[#2a2a2a]" : "bg-[#222]";
              const h = stage.length > 1 ? "h-[5px]" : "h-2.5";
              return <motion.span key={s.id} className={`w-2.5 ${h} rounded-[2px] ${bg}`} animate={st === "running" ? { opacity: [0.4, 1, 0.4] } : { opacity: 1 }} transition={st === "running" ? { repeat: Infinity, duration: 1 } : {}} title={s.name} />;
            })}
          </span>
        </span>
      ))}
    </span>
  );
}

const lastText = (r?: Run) => (!r ? "Nunca" : r.status === "running" ? "En curso" : r.status === "skipped" ? `#${r.n} · no corrió` : `#${r.n} · ${runDur(r) ?? ""}`);

function List({ sid, store, onOpen, onNew }: { sid: string; store: Store; onOpen: (id: string, edit?: boolean) => void; onNew: (t: number) => void }) {
  const { data, error } = store;
  const acts = useRunActions(sid, store);
  const can = useCan(sid);
  const canEdit = can("tareas.edit");
  const canRun = can("tareas.run");
  const [del, setDel] = useState<Workflow | null>(null);
  const [busy, setBusy] = useState(false);
  const wfs = data?.workflows ?? [];
  return (
    <Page>
      <PageHeader
        title="Workflows"
        meta={
          data && (
            <>
              <span>
                <span className="num text-foreground">{wfs.filter((w) => w.on && w.trigger.kind !== "manual").length}</span> activos
              </span>
              <Dot />
              <span>{data.tz}</span>
              <Dot />
              <LimitLink min={data.maxMin} />
            </>
          )
        }
      >
        <Dropdown>
          <Button size="sm" variant="primary" isDisabled={!data} className={canEdit ? "" : "hidden"}>
            <IconPlus /> Nuevo workflow
          </Button>
          <Dropdown.Popover className="min-w-56">
            <Dropdown.Menu onAction={(k) => onNew(Number(k))}>
              {TEMPLATES.map((t, i) => (
                <Dropdown.Item key={t.name} id={String(i)} textValue={t.name}>
                  <IconTemplate className="size-4 text-muted" />
                  <Label>{t.name}</Label>
                </Dropdown.Item>
              ))}
            </Dropdown.Menu>
          </Dropdown.Popover>
        </Dropdown>
      </PageHeader>

      {!data && !error && (
        <div className="grid h-40 place-items-center">
          <Spinner size="sm" />
        </div>
      )}
      {!data && error && (
        <div className="flex flex-col items-center gap-3 rounded-xl border border-line px-6 py-10 text-center">
          <p className="text-[13.5px] text-danger">{error}</p>
          <Button size="sm" variant="secondary" onPress={() => store.load()}>
            Reintentar
          </Button>
        </div>
      )}
      {data && wfs.length === 0 && (
        <motion.div variants={stagger.item} className="flex flex-col items-center gap-4 rounded-xl border border-dashed border-line-strong px-6 py-12 text-center">
          <p className="text-[13.5px] font-medium">Este servidor no tiene workflows</p>
          <div className={`flex flex-wrap justify-center gap-2 ${canEdit ? "" : "hidden"}`}>
            {TEMPLATES.map((t, i) => (
              <Button key={t.name} size="sm" variant="secondary" onPress={() => onNew(i)}>
                <IconTemplate /> {t.name}
              </Button>
            ))}
          </div>
        </motion.div>
      )}
      {wfs.length > 0 && (
        <motion.ul variants={stagger.item} className="overflow-hidden rounded-xl border border-line bg-surface">
          <AnimatePresence initial={false}>
            {wfs.map((w) => {
              const r = w.runs[0];
              const manual = w.trigger.kind === "manual";
              return (
                <motion.li
                  key={w.id}
                  layout
                  exit={{ opacity: 0, height: 0 }}
                  transition={{ duration: 0.2, ease: EASE }}
                  className="group grid grid-cols-[20px_minmax(0,1.5fr)_minmax(0,1fr)_110px_130px_auto] items-center gap-5 border-b border-line px-5 py-4 last:border-b-0 hover:bg-[#141414]"
                >
                  <StatusIcon s={r ? r.status : "pending"} size={16} />
                  <button onClick={() => onOpen(w.id)} className={`min-w-0 text-left ${w.on || manual ? "" : "opacity-55"}`}>
                    <span className="block truncate text-[13.5px] font-medium group-hover:underline">{w.name}</span>
                    <span className="block truncate text-xs text-subtle">{triggerText(w.trigger)}</span>
                  </button>
                  <MiniChain wf={w} />
                  <span className="text-[13px]">
                    <span className="block text-xs text-subtle">Próxima</span>
                    <span className="num">{manual ? "Manual" : !w.on ? "Pausado" : w.trigger.kind === "event" ? "Por evento" : w.next ? fmtNext(w.next) : "Ninguna"}</span>
                  </span>
                  <span className="text-[13px]">
                    <span className="block text-xs text-subtle">Última</span>
                    <span className={`num ${r && ["fail", "timeout"].includes(r.status) ? "text-danger" : r?.status === "running" ? "text-warning" : ""}`}>{lastText(r)}</span>
                  </span>
                  <span className="flex items-center gap-2">
                    <Button size="sm" variant="ghost" isIconOnly aria-label={`Ejecutar ${w.name}`} isDisabled={!!w.running || !canRun} onPress={async () => (await acts.run(w)) && onOpen(w.id)}>
                      <IconPlayerPlay />
                    </Button>
                    {manual || !canEdit ? <span className="w-9" /> : <Toggle label={`${w.on ? "Pausar" : "Reanudar"} ${w.name}`} on={w.on} onChange={(v) => acts.toggle(w, v)} />}
                    <Dropdown>
                      <Button size="sm" variant="ghost" isIconOnly aria-label={`Más opciones de ${w.name}`}>
                        <IconDots />
                      </Button>
                      <Dropdown.Popover className="min-w-44">
                        <Dropdown.Menu onAction={(k) => (k === "edit" ? onOpen(w.id, true) : setDel(w))} disabledKeys={canEdit ? [] : ["edit", "delete"]}>
                          <Dropdown.Item id="edit" textValue="Editar">
                            <IconPencil className="size-4 text-muted" />
                            <Label>Editar</Label>
                          </Dropdown.Item>
                          <Dropdown.Item id="delete" textValue="Eliminar" variant="danger">
                            <IconTrash className="size-4" />
                            <Label>Eliminar</Label>
                          </Dropdown.Item>
                        </Dropdown.Menu>
                      </Dropdown.Popover>
                    </Dropdown>
                    <button aria-label={`Abrir ${w.name}`} onClick={() => onOpen(w.id)} className="grid size-7 place-items-center rounded-md text-subtle hover:text-foreground">
                      <IconChevronRight className="size-4" />
                    </button>
                  </span>
                </motion.li>
              );
            })}
          </AnimatePresence>
        </motion.ul>
      )}
      <Confirm
        open={!!del}
        danger
        busy={busy}
        title={`¿Eliminar ${del?.name ?? ""}?`}
        body={del?.running ? "Está corriendo ahora: se corta en el paso en que vaya. Se borran también sus ejecuciones." : "Se borran también sus ejecuciones. No se puede deshacer."}
        action="Eliminar"
        onClose={() => setDel(null)}
        onConfirm={async () => {
          if (!del) return;
          setBusy(true);
          await acts.remove(del);
          setBusy(false);
          setDel(null);
        }}
      />
    </Page>
  );
}

/* ---------------------------------------------------------------- */

const errLine = /^(Error|Cortado|Cancelado|Interrumpido)/;

function RunLogs({ wf, run, tz }: { wf: Workflow; run: Run; tz: string }) {
  const [open, setOpen] = useState<Set<string>>(new Set());
  const auto = (id: string) => ["running", "fail"].includes(run.steps[id]?.status ?? "");
  const isOpen = (id: string) => (auto(id) ? !open.has(id) : open.has(id));
  const toggle = (id: string) =>
    setOpen((o) => {
      const n = new Set(o);
      if (n.has(id)) n.delete(id);
      else n.add(id);
      return n;
    });
  const stages = run.stages?.length ? run.stages : [];
  return (
    <section className="overflow-hidden rounded-xl border border-line bg-[#0c0c0c]">
      <header className="flex items-center gap-3 border-b border-line px-4 py-3">
        <StatusIcon s={run.status} size={18} />
        <span className="text-[13.5px] font-semibold">
          {wf.name} <span className="num font-normal text-subtle">#{run.n}</span>
        </span>
        <span className="text-xs text-subtle">
          {run.by} · {fmtWhen(run.at, tz)}
          {runDur(run) && ` · ${runDur(run)}`}
        </span>
      </header>
      {run.error && (
        <div className={`flex flex-wrap items-center gap-x-4 gap-y-1 border-b border-line px-4 py-2.5 text-[13px] ${run.status === "timeout" || run.status === "fail" ? "bg-[#1a0f0f] text-[#f0a8aa]" : "text-muted"}`}>
          <span>{run.error}</span>
          {run.status === "timeout" && <LimitLink min={run.limit} label="Límite actual" />}
        </div>
      )}
      <ul>
        {stages
          .flatMap((stage, si) => stage.map((s, k) => ({ s, label: stage.length > 1 ? `${si + 1}${String.fromCharCode(97 + k)}` : `${si + 1}` })))
          .map(({ s, label }) => {
            const sr = run.steps[s.id] ?? { status: "pending", logs: [] };
            const o = isOpen(s.id);
            return (
              <li key={s.id} className="border-b border-line last:border-b-0">
                <button onClick={() => toggle(s.id)} disabled={!sr.logs.length} className="flex h-11 w-full items-center gap-3 px-4 text-left text-[13px] hover:bg-[#131313] disabled:hover:bg-transparent">
                  <motion.span animate={{ rotate: o ? 90 : 0 }} transition={{ duration: 0.15 }} className={sr.logs.length ? "text-subtle" : "text-transparent"}>
                    <IconChevronRight className="size-3.5" />
                  </motion.span>
                  <StatusIcon s={sr.status} size={14} />
                  <span className="num w-5 text-xs text-[#55554f]">{label}</span>
                  <span className={sr.status === "skipped" ? "text-subtle" : ""}>{s.name}</span>
                  <span className="text-xs text-[#55554f]">{STEP_META[s.type]?.label}</span>
                  <span className="num ms-auto text-xs text-subtle">{sr.status === "skipped" ? "omitido" : stepDur(sr)}</span>
                </button>
                <AnimatePresence initial={false}>
                  {o && sr.logs.length > 0 && (
                    <motion.div initial={{ height: 0 }} animate={{ height: "auto" }} exit={{ height: 0 }} transition={{ duration: 0.2, ease: EASE }} className="overflow-hidden">
                      <div className="mx-4 mb-3 max-h-80 overflow-y-auto rounded-md bg-[#080808] py-2 font-mono text-[12px] leading-[1.7]">
                        {sr.logs.map((l, j) => (
                          <div key={j} className={`flex gap-3 px-3 ${errLine.test(l) ? "text-[#f0a8aa]" : "text-[#cfcfcf]"}`}>
                            <span className="w-5 shrink-0 text-right text-[#3f3f3c] select-none">{j + 1}</span>
                            <span className="break-all whitespace-pre-wrap">{l}</span>
                          </div>
                        ))}
                      </div>
                    </motion.div>
                  )}
                </AnimatePresence>
              </li>
            );
          })}
      </ul>
    </section>
  );
}

/** Lo que falta para poder guardar, dicho en concreto. */
function missing(s: Step): string | null {
  const c = s.cfg;
  if (s.type === "message" && !String(c.text ?? "").trim()) return `Escribe el mensaje de “${s.name}”`;
  if (s.type === "command" && !String(c.cmd ?? "").trim()) return `Escribe el comando de “${s.name}”`;
  if (s.type === "webhook" && !/^https?:\/\/\S+/.test(String(c.url ?? "").trim())) return `Pon la URL de “${s.name}”`;
  if (s.type === "webhook" && !String(c.text ?? "").trim()) return `Escribe el mensaje de “${s.name}”`;
  return null;
}

const shape = (w: Workflow) => JSON.stringify({ n: w.name, o: w.on, t: w.trigger, s: w.stages });

function Detail({ sid, data, wf, isNew, startEditing, store, onBack, onCreated }: { sid: string; data: WorkflowsView; wf: Workflow; isNew: boolean; startEditing: boolean; store: Store; onBack: () => void; onCreated: (w: Workflow) => void }) {
  const acts = useRunActions(sid, store);
  const can = useCan(sid);
  const canEdit = can("tareas.edit");
  const canRun = can("tareas.run");
  const [editing, setEditing] = useState((isNew || startEditing) && canEdit);
  const [draft, setDraft] = useState<Workflow>(wf);
  const [sel, setSel] = useState<string | null>(isNew || startEditing ? "trigger" : null);
  const [runId, setRunId] = useState<string | undefined>(wf.runs[0]?.id);
  const [saving, setSaving] = useState(false);
  const [ask, setAsk] = useState<null | "delete" | "discard" | "cancel">(null);
  const [busy, setBusy] = useState(false);
  const view = editing ? draft : wf;
  const run = wf.runs.find((r) => r.id === runId) ?? wf.runs[0];
  const dirty = editing && !isNew && shape(draft) !== shape(wf);

  useEffect(() => {
    if (wf.running) setRunId(wf.running);
  }, [wf.running]);

  const step = allSteps(view).find((s) => s.id === sel);
  const steps = allSteps(draft);
  const firstMissing = steps.map((s) => ({ s, why: missing(s) })).find((x) => x.why);
  const blocker = !draft.name.trim() ? "Ponle un nombre" : steps.length === 0 ? "Agrega al menos un paso" : (firstMissing?.why ?? null);

  const save = async () => {
    if (blocker) return;
    setSaving(true);
    const body = { name: draft.name, on: draft.on, trigger: draft.trigger, stages: draft.stages };
    try {
      if (isNew) {
        const w = await api.post<Workflow>(base(sid), body);
        store.patch(w);
        toast.success("Workflow creado", { description: triggerText(w.trigger) });
        onCreated(w);
      } else {
        const w = await api.patch<Workflow>(`${base(sid)}/${wf.id}`, body);
        store.patch(w);
        setEditing(false);
        setSel(null);
        toast.success("Workflow guardado", { description: triggerText(w.trigger) });
      }
    } catch (e) {
      toast.danger("No se pudo guardar", { description: messageOf(e) });
    } finally {
      setSaving(false);
    }
  };
  const stopEditing = () => {
    if (isNew) return onBack();
    setEditing(false);
    setDraft(wf);
    setSel(null);
  };
  const back = () => (dirty ? setAsk("discard") : onBack());

  // Ver una ejecución dibuja los pasos que corrieron entonces, aunque luego se haya editado el workflow.
  const graphWf = !editing && run?.stages?.length ? { ...view, stages: run.stages } : view;

  return (
    <Page wide>
      <motion.div variants={stagger.item}>
        <button onClick={back} className="mb-3 flex items-center gap-1.5 text-[13px] text-muted transition-colors hover:text-foreground">
          <IconArrowLeft className="size-4" /> Workflows
        </button>
        <div className="flex flex-wrap items-center gap-x-4 gap-y-3">
          {editing ? (
            <input value={draft.name} onChange={(e) => setDraft({ ...draft, name: e.target.value })} maxLength={80} className={`${fieldCls} h-10 w-80 text-xl font-semibold`} aria-label="Nombre del workflow" />
          ) : (
            <h1 className="text-2xl font-semibold tracking-tight">{wf.name}</h1>
          )}
          {!editing && wf.trigger.kind !== "manual" && canEdit && (
            <Toggle label={wf.on ? "Pausar" : "Reanudar"} on={wf.on} onChange={(v) => acts.toggle(wf, v)}>
              <span className={`text-[13px] ${wf.on ? "text-success" : "text-subtle"}`}>{wf.on ? (wf.trigger.kind === "event" ? "Escuchando" : "Programado") : "Pausado"}</span>
            </Toggle>
          )}
          <div className="ml-auto flex gap-2">
            {editing ? (
              <>
                <Button size="sm" variant="ghost" onPress={() => (dirty ? setAsk("discard") : stopEditing())}>
                  Cancelar
                </Button>
                <Tooltip delay={200} isDisabled={!blocker}>
                  <span tabIndex={blocker ? 0 : -1}>
                    <Button size="sm" variant="primary" isDisabled={!!blocker || saving} onPress={save}>
                      {saving && <Spinner size="sm" color="current" />}
                      {isNew ? "Crear workflow" : "Guardar"}
                    </Button>
                  </span>
                  <Tooltip.Content className="text-xs">{blocker}</Tooltip.Content>
                </Tooltip>
              </>
            ) : (
              <>
                {canEdit && (
                  <>
                    <Button size="sm" variant="ghost" isIconOnly aria-label="Eliminar workflow" onPress={() => setAsk("delete")}>
                      <IconTrash />
                    </Button>
                    <Button size="sm" variant="secondary" onPress={() => (setDraft(wf), setEditing(true), setSel("trigger"))}>
                      <IconPencil /> Editar
                    </Button>
                  </>
                )}
                {!canRun ? null : wf.running ? (
                  <Button size="sm" variant="danger-soft" onPress={() => setAsk("cancel")}>
                    <IconPlayerStop /> Detener ejecución
                  </Button>
                ) : (
                  <Button size="sm" variant="primary" onPress={() => acts.run(wf)}>
                    <IconPlayerPlay /> Ejecutar ahora
                  </Button>
                )}
              </>
            )}
          </div>
        </div>
        <p className="mt-1.5 flex flex-wrap items-center gap-x-2 text-[13px] text-muted">
          <span>{triggerText(view.trigger)}</span>
          {!editing && wf.on && wf.next && (
            <>
              <span className="text-[#3a3a3a]">·</span>
              <span>próxima {fmtWhen(wf.next, data.tz)}</span>
            </>
          )}
          <span className="text-[#3a3a3a]">·</span>
          <LimitLink min={data.maxMin} label="Se corta a los" />
        </p>
      </motion.div>

      <motion.div variants={stagger.item}>
        <Graph
          wf={graphWf}
          run={editing ? undefined : run}
          editing={editing}
          selected={editing ? sel : null}
          onSelect={(x) => editing && setSel(x)}
          onInsertStage={(i, t) => {
            const s = newStep(t);
            setDraft((d) => ({ ...d, stages: [...d.stages.slice(0, i), [s], ...d.stages.slice(i)] }));
            setSel(s.id);
          }}
          onAddParallel={(si, t) => {
            const s = newStep(t);
            setDraft((d) => ({ ...d, stages: d.stages.map((st, j) => (j === si ? [...st, s] : st)) }));
            setSel(s.id);
          }}
          onRemove={(id) => {
            setDraft((d) => ({ ...d, stages: d.stages.map((st) => st.filter((s) => s.id !== id)).filter((st) => st.length > 0) }));
            if (sel === id) setSel("trigger");
          }}
        />
      </motion.div>

      <AnimatePresence mode="wait" initial={false}>
        {editing ? (
          <motion.section key={`ed-${sel}`} initial={{ opacity: 0, y: 8 }} animate={{ opacity: 1, y: 0 }} exit={{ opacity: 0, y: -4 }} transition={{ duration: 0.2, ease: EASE }} className="rounded-xl border border-line bg-surface">
            <header className="flex h-12 items-center border-b border-line px-5 text-[13.5px] font-semibold">{sel === "trigger" ? "Cuándo se ejecuta" : step ? `Paso: ${STEP_META[step.type].label}` : "Selecciona un paso"}</header>
            <div className="p-5">
              {sel === "trigger" && <TriggerEditor t={draft.trigger} sid={sid} tz={data.tz} events={data.events} onChange={(t) => setDraft({ ...draft, trigger: t })} />}
              {step && <StepEditor s={step} profiles={data.profiles} onChange={(s) => setDraft((d) => ({ ...d, stages: d.stages.map((st) => st.map((x) => (x.id === s.id ? s : x))) }))} />}
            </div>
          </motion.section>
        ) : (
          <motion.div key="runs" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }} className="grid items-start gap-5 lg:grid-cols-[300px_minmax(0,1fr)]">
            <section className="overflow-hidden rounded-xl border border-line bg-surface">
              <header className="flex h-11 items-center border-b border-line px-4 text-[13px] font-semibold">Ejecuciones</header>
              <ul className="max-h-[420px] overflow-y-auto p-1.5">
                <AnimatePresence initial={false}>
                  {wf.runs.map((r) => (
                    <motion.li key={r.id} layout initial={{ opacity: 0, y: -8 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.22, ease: EASE }}>
                      <button onClick={() => setRunId(r.id)} className={`relative flex w-full items-center gap-3 rounded-md px-3 py-2.5 text-left text-[13px] ${r.id === run?.id ? "" : "hover:bg-[#161616]"}`}>
                        {r.id === run?.id && <motion.span layoutId={`run-sel-${wf.id}`} className="absolute inset-0 rounded-md bg-[#1a1a1a]" transition={{ duration: 0.2, ease: EASE }} />}
                        <span className="relative">
                          <StatusIcon s={r.status} size={15} />
                        </span>
                        <span className="relative min-w-0 flex-1">
                          <span className="num block">#{r.n}</span>
                          <span className="block truncate text-xs text-subtle">
                            {r.by} · {fmtWhen(r.at, data.tz)}
                          </span>
                        </span>
                        <span className="num relative text-xs text-subtle">{r.status === "running" ? "…" : r.status === "skipped" ? "no corrió" : runDur(r)}</span>
                      </button>
                    </motion.li>
                  ))}
                </AnimatePresence>
                {wf.runs.length === 0 && <li className="py-10 text-center text-[13px] text-subtle">Sin ejecuciones</li>}
              </ul>
            </section>
            {run ? <RunLogs key={run.id} wf={wf} run={run} tz={data.tz} /> : <div className="grid h-40 place-items-center rounded-xl border border-dashed border-line text-[13px] text-subtle">Aún no se ha ejecutado</div>}
          </motion.div>
        )}
      </AnimatePresence>

      <Confirm
        open={ask === "delete"}
        danger
        busy={busy}
        title={`¿Eliminar ${wf.name}?`}
        body={wf.running ? "Está corriendo ahora: se corta en el paso en que vaya. Se borran también sus ejecuciones." : "Se borran también sus ejecuciones. No se puede deshacer."}
        action="Eliminar"
        onClose={() => setAsk(null)}
        onConfirm={async () => {
          setBusy(true);
          const ok = await acts.remove(wf);
          setBusy(false);
          setAsk(null);
          if (ok) onBack();
        }}
      />
      <Confirm
        open={ask === "cancel"}
        danger
        busy={busy}
        title="¿Detener la ejecución?"
        body="Se corta el paso que esté corriendo y los siguientes no se ejecutan. Lo que ya se hizo no se deshace."
        action="Detener"
        onClose={() => setAsk(null)}
        onConfirm={async () => {
          if (!wf.running) return setAsk(null);
          setBusy(true);
          try {
            await api.post(`${base(sid)}/${wf.id}/runs/${wf.running}/cancel`);
            await store.load();
          } catch (e) {
            toast.danger("No se pudo detener", { description: messageOf(e) });
          }
          setBusy(false);
          setAsk(null);
        }}
      />
      <Confirm
        open={ask === "discard"}
        title="¿Descartar los cambios?"
        body="Lo que cambiaste en este workflow no se guarda."
        action="Descartar"
        onClose={() => setAsk(null)}
        onConfirm={() => {
          setAsk(null);
          stopEditing();
        }}
      />
    </Page>
  );
}

type Open = { id: string; edit: boolean } | { draft: Workflow };

export function Tareas() {
  const { info } = useServer();
  const store = useWorkflows(info.id);
  const [open, setOpen] = useState<Open | null>(null);
  const data = store.data;
  const wf = open && data ? ("draft" in open ? open.draft : data.workflows.find((w) => w.id === open.id)) : undefined;

  // Si lo borraron (otra pestaña) mientras se veía, se vuelve a la lista.
  useEffect(() => {
    if (open && "id" in open && data && !wf) setOpen(null);
  }, [open, data, wf]);

  const key = open ? ("draft" in open ? "draft" : open.id) : "list";
  return (
    <AnimatePresence mode="wait" initial={false}>
      {open && wf && data ? (
        <motion.div key={key} initial={{ opacity: 0, x: 16 }} animate={{ opacity: 1, x: 0 }} exit={{ opacity: 0, x: 16 }} transition={{ duration: 0.22, ease: EASE }}>
          <Detail sid={info.id} data={data} wf={wf} isNew={"draft" in open} startEditing={"edit" in open && open.edit} store={store} onBack={() => setOpen(null)} onCreated={(w) => setOpen({ id: w.id, edit: false })} />
        </motion.div>
      ) : (
        <motion.div key="list" initial={{ opacity: 0, x: -16 }} animate={{ opacity: 1, x: 0 }} exit={{ opacity: 0, x: -16 }} transition={{ duration: 0.22, ease: EASE }}>
          <List
            sid={info.id}
            store={store}
            onOpen={(id, edit = false) => setOpen({ id, edit })}
            onNew={(i) => setOpen({ draft: { id: "nuevo", runs: [], ...TEMPLATES[i].make() } })}
          />
        </motion.div>
      )}
    </AnimatePresence>
  );
}
