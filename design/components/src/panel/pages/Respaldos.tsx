import { AlertDialog, Button, Checkbox, Dropdown, Label, Modal, Spinner, Tooltip, toast } from "@heroui/react";
import { IconArchive, IconCheck, IconClock, IconDots, IconDownload, IconFileText, IconFolderPlus, IconHistory, IconLoader2, IconSettings, IconTrash, IconWorld, IconX } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useCallback, useEffect, useRef, useState } from "react";
import { EASE } from "../../ui";
import { api, messageOf } from "../api";
import { Dot, Page, PageHeader, stagger } from "../common";
import { useServer } from "../server";
import { useCan } from "../team";
import { fieldCls } from "./tareas/Editors";

/* Lo que se puede respaldar: lo detecta el backend en la carpeta del servidor. */
type Group = "worlds" | "server" | "other";
type Src = { id: string; label: string; group: Group; detail?: string; size: number; paths: string[] };
type Item = { id: string; label: string; paths: string[] };
type Kind = "manual" | "auto" | "pre";
type Backup = { id: string; file: string; created: number; kind: Kind; note?: string; items: Item[]; size: number; secs: number; format: "zip" | "tar.gz" };
type Plan = { every: number; items: string[]; keep: number };
type RunJob = { id: string; kind: "backup" | "restore" };
type Res = { backups: Backup[]; sources: Src[]; plan: Plan; next?: number; used: number; free: number; dir: string; jobs?: RunJob[] };
/** Código corto del respaldo: los de antes llevaban la fecha delante del código. */
const code = (id: string) => (id.includes("_") ? id.slice(id.lastIndexOf("-") + 1) : id);
type Stage = { key: string; label: string; state: "wait" | "run" | "ok" | "fail" | "skip"; detail?: string; progress?: number };
type Job = { id: string; title: string; stages: Stage[]; done: boolean; error?: string; result?: Record<string, unknown> };

const GROUPS: { id: Group; label: string; icon: typeof IconWorld }[] = [
  { id: "worlds", label: "Mundos", icon: IconWorld },
  { id: "server", label: "Servidor", icon: IconSettings },
  { id: "other", label: "Otros", icon: IconFileText },
];
const KIND: Record<Kind, { label: string; cls: string }> = {
  manual: { label: "Manual", cls: "text-accent-text" },
  auto: { label: "Automático", cls: "text-muted" },
  pre: { label: "Antes de restaurar", cls: "text-warning" },
};
const EVERY: [number, string][] = [
  [0, "Apagado"],
  [1, "Cada hora"],
  [3, "Cada 3 horas"],
  [6, "Cada 6 horas"],
  [12, "Cada 12 horas"],
  [24, "Una vez al día"],
  [168, "Una vez a la semana"],
];

const bytes = (b: number) => (b >= 1 << 30 ? `${(b / (1 << 30)).toFixed(2)} GB` : b >= 1 << 20 ? `${Math.round(b / (1 << 20))} MB` : `${Math.max(1, Math.round(b / 1024))} KB`);
const sizeOf = (srcs: Src[], ids: string[]) => srcs.filter((s) => ids.includes(s.id)).reduce((a, s) => a + s.size, 0);
const hhmm = (ms: number) => new Date(ms).toLocaleTimeString("es-MX", { hour: "2-digit", minute: "2-digit", hour12: false });
function dayOf(ms: number) {
  const d = new Date(ms);
  const today = new Date();
  const y = new Date(Date.now() - 86_400_000);
  if (d.toDateString() === today.toDateString()) return "Hoy";
  if (d.toDateString() === y.toDateString()) return "Ayer";
  return d.toLocaleDateString("es", { weekday: "long", day: "numeric", month: "long" }).replace(/^./, (c) => c.toUpperCase());
}

function summary(items: { id: string; label: string }[]) {
  const worlds = items.filter((i) => i.id.startsWith("w:"));
  const rest = items.filter((i) => !i.id.startsWith("w:")).map((i) => (i.id.startsWith("x:") ? i.label : i.label.toLowerCase()));
  const parts: string[] = [];
  if (worlds.length === 1) parts.push(worlds[0].label);
  else if (worlds.length) parts.push(`${worlds.length} mundos`);
  return [...parts, ...rest].join(" · ");
}

/** Perfiles rápidos armados con lo que hay en la carpeta. */
function profilesOf(srcs: Src[]) {
  const worlds = srcs.filter((s) => s.group === "worlds").map((s) => s.id);
  const main = srcs.find((s) => s.group === "worlds" && s.detail?.includes("principal"));
  const conf = srcs.filter((s) => s.id === "config" || s.id === "pdata").map((s) => s.id);
  const out = [{ name: "Completo", items: srcs.map((s) => s.id) }];
  if (worlds.length) out.push({ name: "Solo mundos", items: worlds });
  if (main && worlds.length > 1) out.push({ name: "Mundo principal", items: [main.id] });
  if (conf.length) out.push({ name: "Solo configuración", items: conf });
  return out;
}

function Check({ on, set, label, indeterminate }: { on: boolean; set: (v: boolean) => void; label: string; indeterminate?: boolean }) {
  return (
    <Checkbox isSelected={on} isIndeterminate={indeterminate} onChange={set} aria-label={label}>
      <Checkbox.Content>
        <Checkbox.Control>
          <Checkbox.Indicator />
        </Checkbox.Control>
      </Checkbox.Content>
    </Checkbox>
  );
}

/** Lista de partes con casillas, agrupadas. La usan el respaldo nuevo y los automáticos. */
function Picker({ srcs, sel, setSel, extra, setExtra }: { srcs: Src[]; sel: Set<string>; setSel: (f: (s: Set<string>) => Set<string>) => void; extra?: string[]; setExtra?: (f: (x: string[]) => string[]) => void }) {
  const [path, setPath] = useState("");
  const toggle = (id: string, v: boolean) =>
    setSel((s) => {
      const n = new Set(s);
      if (v) n.add(id);
      else n.delete(id);
      return n;
    });
  const groups = GROUPS.filter((g) => srcs.some((d) => d.group === g.id) || (g.id === "other" && setExtra));
  return (
    <div className="max-h-[340px] overflow-y-auto rounded-lg border border-line">
      {groups.map((g) => {
        const list = srcs.filter((d) => d.group === g.id);
        const all = list.length > 0 && list.every((d) => sel.has(d.id));
        const some = list.some((d) => sel.has(d.id));
        return (
          <div key={g.id} className="border-b border-line last:border-b-0">
            <div className="flex h-10 items-center gap-3 bg-[#0f0f0f] px-3">
              {list.length > 0 ? <Check on={all} indeterminate={some && !all} set={(v) => list.forEach((d) => toggle(d.id, v))} label={`Todo en ${g.label}`} /> : <span className="w-[18px]" />}
              <g.icon className="size-4 text-subtle" />
              <span className="text-[13px] font-medium">{g.label}</span>
              <span className="num ms-auto text-xs text-subtle">{bytes(list.filter((d) => sel.has(d.id)).reduce((a, d) => a + d.size, 0))}</span>
            </div>
            {list.map((d) => (
              <div key={d.id} className="flex h-12 items-center gap-3 px-3 pl-10 hover:bg-[#141414]">
                <Check on={sel.has(d.id)} set={(v) => toggle(d.id, v)} label={d.label} />
                <button onClick={() => toggle(d.id, !sel.has(d.id))} className="min-w-0 flex-1 text-left">
                  <span className={`block truncate text-[13px] ${g.id === "worlds" ? "font-mono" : ""}`}>{d.label}</span>
                  {d.detail && <span className="block truncate text-xs text-subtle">{d.detail}</span>}
                </button>
                <span className="num text-xs text-muted">{bytes(d.size)}</span>
              </div>
            ))}
            {g.id === "other" && extra && setExtra && (
              <>
                <AnimatePresence initial={false}>
                  {extra.map((x) => (
                    <motion.div key={x} initial={{ height: 0, opacity: 0 }} animate={{ height: 48, opacity: 1 }} exit={{ height: 0, opacity: 0 }} className="flex items-center gap-3 overflow-hidden px-3 pl-10">
                      <IconFolderPlus className="size-4 text-accent-text" />
                      <span className="flex-1 truncate font-mono text-[13px]">{x}</span>
                      <button aria-label={`Quitar ${x}`} onClick={() => setExtra((e) => e.filter((y) => y !== x))} className="grid size-6 place-items-center rounded text-subtle hover:text-foreground">
                        <IconX className="size-3.5" />
                      </button>
                    </motion.div>
                  ))}
                </AnimatePresence>
                <form
                  className="flex items-center gap-2 px-3 py-2 pl-10"
                  onSubmit={(e) => {
                    e.preventDefault();
                    const v = path.trim().replace(/^\/+/, "");
                    if (v && !extra.includes(v)) setExtra((x) => [...x, v]);
                    setPath("");
                  }}
                >
                  <input value={path} onChange={(e) => setPath(e.target.value)} placeholder="plugins/dynmap/web" className={`${fieldCls} h-8 flex-1 font-mono text-xs`} aria-label="Otra carpeta o archivo" />
                  <Button type="submit" size="sm" variant="secondary" isDisabled={!path.trim()}>
                    Agregar ruta
                  </Button>
                </form>
              </>
            )}
          </div>
        );
      })}
    </div>
  );
}

function Chips({ srcs, sel, onPick, extra = 0 }: { srcs: Src[]; sel: Set<string>; onPick: (items: string[]) => void; extra?: number }) {
  const profiles = profilesOf(srcs);
  const profile = profiles.find((p) => p.items.length === sel.size && p.items.every((i) => sel.has(i)) && !extra)?.name;
  return (
    <div className="flex flex-wrap gap-1.5">
      {profiles.map((p) => (
        <button
          key={p.name}
          onClick={() => onPick(p.items)}
          className={`h-8 rounded-md border px-3 text-[13px] transition-colors ${profile === p.name ? "border-accent/60 bg-accent/15 text-accent-text" : "border-line-strong text-muted hover:text-foreground"}`}
        >
          {p.name}
        </button>
      ))}
      {!profile && <span className="flex h-8 items-center px-2 text-[13px] text-subtle">Personalizado</span>}
    </div>
  );
}

function NewBackup({ srcs, open, onOpenChange, onStarted }: { srcs: Src[]; open: boolean; onOpenChange: (v: boolean) => void; onStarted: (job: string) => void }) {
  const { info } = useServer();
  const first = profilesOf(srcs)[srcs.some((s) => s.group === "worlds") ? 1 : 0]?.items ?? [];
  const [sel, setSel] = useState<Set<string>>(new Set(first));
  const [extra, setExtra] = useState<string[]>([]);
  const [note, setNote] = useState("");
  const [fmt, setFmt] = useState<"zip" | "tar.gz">("zip");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (open) setSel((s) => (s.size ? s : new Set(first)));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);
  const empty = sel.size === 0 && extra.length === 0;
  const create = async () => {
    setBusy(true);
    try {
      const r = await api.post<{ job: string }>(`/api/servers/${encodeURIComponent(info.id)}/backups`, { items: [...sel], extra, note, format: fmt });
      onStarted(r.job);
      onOpenChange(false);
      setNote("");
      setExtra([]);
    } catch (e) {
      toast.danger("No se pudo empezar el respaldo", { description: messageOf(e) });
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal.Backdrop isOpen={open} onOpenChange={(v) => !busy && onOpenChange(v)}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-[620px]">
          <Modal.Header>
            <Modal.Heading>Nuevo respaldo</Modal.Heading>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-5">
            <Chips srcs={srcs} sel={sel} extra={extra.length} onPick={(items) => (setSel(new Set(items)), setExtra([]))} />
            <Picker srcs={srcs} sel={sel} setSel={setSel} extra={extra} setExtra={setExtra} />
            <div className="grid grid-cols-[1fr_200px] gap-3">
              <label className="flex flex-col gap-1.5">
                <span className="text-xs text-muted">Nota</span>
                <input value={note} onChange={(e) => setNote(e.target.value)} placeholder="Antes de instalar WorldGuard" maxLength={120} className={fieldCls} />
              </label>
              <label className="flex flex-col gap-1.5">
                <span className="text-xs text-muted">Formato</span>
                <select value={fmt} onChange={(e) => setFmt(e.target.value as "zip" | "tar.gz")} className={fieldCls}>
                  <option value="zip" className="bg-[#141414]">
                    .zip (se abre en cualquier lado)
                  </option>
                  <option value="tar.gz" className="bg-[#141414]">
                    .tar.gz (Linux)
                  </option>
                </select>
              </label>
            </div>
          </Modal.Body>
          <Modal.Footer className="items-center">
            <span className="me-auto text-[13px] text-muted">
              <span className="num text-foreground">{bytes(sizeOf(srcs, [...sel]))}</span>
              <span className="text-subtle"> sin comprimir{extra.length ? ` + ${extra.length} ${extra.length === 1 ? "ruta" : "rutas"}` : ""}</span>
            </span>
            <Button slot="close" variant="secondary" isDisabled={busy}>
              Cancelar
            </Button>
            <Button variant="primary" isDisabled={empty} isPending={busy} onPress={create}>
              Crear respaldo
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

/** Configuración de los respaldos automáticos de este servidor. */
function PlanModal({ srcs, plan, open, onOpenChange, onSaved }: { srcs: Src[]; plan: Plan; open: boolean; onOpenChange: (v: boolean) => void; onSaved: () => void }) {
  const { info } = useServer();
  const [every, setEvery] = useState(plan.every);
  const [keep, setKeep] = useState(String(plan.keep));
  const [sel, setSel] = useState<Set<string>>(new Set(plan.items));
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (!open) return;
    setEvery(plan.every);
    setKeep(String(plan.keep));
    setSel(new Set(plan.items.length ? plan.items : (profilesOf(srcs)[1] ?? profilesOf(srcs)[0])?.items ?? []));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);
  const k = Number(keep);
  const keepOk = Number.isInteger(k) && k >= 1 && k <= 500;
  const save = async () => {
    setBusy(true);
    try {
      await api.post(`/api/servers/${encodeURIComponent(info.id)}/backups/plan`, { every, keep: k, items: [...sel] });
      toast.success(every ? "Respaldos automáticos guardados" : "Respaldos automáticos apagados", every ? { description: `${EVERY.find(([h]) => h === every)?.[1]} · se guardan los últimos ${k}` } : undefined);
      onSaved();
      onOpenChange(false);
    } catch (e) {
      toast.danger("No se guardó", { description: messageOf(e) });
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal.Backdrop isOpen={open} onOpenChange={(v) => !busy && onOpenChange(v)}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-[620px]">
          <Modal.Header>
            <Modal.Heading>Respaldos automáticos</Modal.Heading>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-5">
            <div className="grid grid-cols-[1fr_220px] gap-3">
              <label className="flex flex-col gap-1.5">
                <span className="text-xs text-muted">Frecuencia</span>
                <select value={every} onChange={(e) => setEvery(Number(e.target.value))} className={fieldCls}>
                  {EVERY.map(([h, l]) => (
                    <option key={h} value={h} className="bg-[#141414]">
                      {l}
                    </option>
                  ))}
                </select>
              </label>
              <label className="flex flex-col gap-1.5">
                <span className="text-xs text-muted">Cuántos guardar</span>
                <span className="relative">
                  <input value={keep} onChange={(e) => setKeep(e.target.value.replace(/\D/g, "").slice(0, 3))} inputMode="numeric" aria-label="Cuántos respaldos automáticos guardar" className={`${fieldCls} num w-full pr-24 ${keepOk ? "" : "border-danger"}`} />
                  <span className="pointer-events-none absolute inset-y-0 right-3 flex items-center text-xs text-subtle">{k === 1 ? "respaldo" : "respaldos"}</span>
                </span>
              </label>
            </div>
            <AnimatePresence initial={false}>
              {every > 0 && (
                <motion.div initial={{ opacity: 0, height: 0 }} animate={{ opacity: 1, height: "auto" }} exit={{ opacity: 0, height: 0 }} transition={{ duration: 0.2, ease: EASE }} className="flex flex-col gap-3 overflow-hidden">
                  <Chips srcs={srcs} sel={sel} onPick={(items) => setSel(new Set(items))} />
                  <Picker srcs={srcs} sel={sel} setSel={setSel} />
                </motion.div>
              )}
            </AnimatePresence>
            {every > 0 && keepOk && <p className="-mt-2 text-xs text-subtle">Se conservan los últimos {k} respaldos automáticos. Esta limpieza no afecta a los manuales.</p>}
          </Modal.Body>
          <Modal.Footer>
            <Button slot="close" variant="secondary" isDisabled={busy}>
              Cancelar
            </Button>
            <Button variant="primary" isDisabled={!keepOk || (every > 0 && sel.size === 0)} isPending={busy} onPress={save}>
              Guardar
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

/** Sigue un trabajo del backend (respaldo o restauración) hasta que termina. */
function Running({ job: id, onDone }: { job: string; onDone: (j: Job) => void }) {
  const [job, setJob] = useState<Job | null>(null);
  useEffect(() => {
    let live = true;
    let t = 0;
    const tick = async () => {
      try {
        const j = await api.get<Job>(`/api/jobs/${encodeURIComponent(id)}`);
        if (!live) return;
        setJob(j);
        if (j.done) {
          t = window.setTimeout(() => live && onDone(j), 600);
          return;
        }
      } catch {
        /* se reintenta */
      }
      if (live) t = window.setTimeout(tick, 700);
    };
    void tick();
    return () => {
      live = false;
      clearTimeout(t);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id]);
  const stages = job?.stages ?? [];
  const doneN = stages.filter((s) => s.state === "ok" || s.state === "skip").length;
  const run = stages.find((s) => s.state === "run");
  const p = job?.done ? 100 : stages.length ? ((doneN + (run?.progress ?? 0)) / stages.length) * 100 : 0;
  const failed = !!job?.error;
  return (
    <motion.div initial={{ opacity: 0, height: 0 }} animate={{ opacity: 1, height: "auto" }} exit={{ opacity: 0, height: 0 }} transition={{ duration: 0.3, ease: EASE }} className="overflow-hidden">
      <div className={`rounded-xl border p-5 ${failed ? "border-danger/40 bg-[#1a0f10]" : "border-accent/40 bg-[#0d1520]"}`}>
        <div className="flex items-baseline justify-between gap-4">
          <p className="truncate text-[13.5px] font-semibold">{job?.title ?? "Empezando…"}</p>
          <p className="num text-sm">{failed ? <span className="text-danger">Falló</span> : `${Math.floor(p)}%`}</p>
        </div>
        <div className="mt-3 h-1.5 overflow-hidden rounded-full bg-[#1a2433]">
          <motion.div className={`h-full rounded-full ${failed ? "bg-danger" : "bg-accent"}`} animate={{ width: `${p}%` }} transition={{ duration: 0.3, ease: "linear" }} />
        </div>
        <ol className="mt-4 flex flex-wrap gap-x-6 gap-y-2">
          {stages.map((s) => (
            <li key={s.key} className={`flex items-center gap-2 text-xs ${s.state === "ok" || s.state === "skip" ? "text-muted" : s.state === "run" ? "text-foreground" : s.state === "fail" ? "text-danger" : "text-subtle"}`}>
              {s.state === "ok" || s.state === "skip" ? (
                <IconCheck className="size-3.5 text-success" />
              ) : s.state === "run" ? (
                <IconLoader2 className="size-3.5 animate-spin text-accent-text" />
              ) : s.state === "fail" ? (
                <IconX className="size-3.5" />
              ) : (
                <span className="size-3.5 rounded-full border border-line-strong" />
              )}
              {s.label}
              {s.detail && <span className="text-subtle">· {s.detail}</span>}
            </li>
          ))}
        </ol>
        {failed && <p className="mt-3 text-[13px] text-danger">{job?.error}</p>}
      </div>
    </motion.div>
  );
}

export function Respaldos() {
  const { info, state } = useServer();
  const can = useCan(info.id);
  const canCreate = can("respaldos.create");
  const canRestore = can("respaldos.restore");
  const [data, setData] = useState<Res | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [jobs, setJobs] = useState<RunJob[]>([]);
  const ended = useRef(new Set<string>());
  const addJob = useCallback((j: RunJob) => setJobs((l) => (l.some((x) => x.id === j.id) || ended.current.has(j.id) ? l : [...l, j])), []);
  const load = useCallback(async () => {
    try {
      const r = await api.get<Res>(`/api/servers/${encodeURIComponent(info.id)}/backups`);
      setData(r);
      for (const j of r.jobs ?? []) addJob(j);
      setErr(null);
    } catch (e) {
      setErr(messageOf(e));
    }
  }, [info.id, addJob]);
  useEffect(() => {
    void load();
    const t = window.setInterval(load, 30_000);
    return () => clearInterval(t);
  }, [load]);

  const [creating, setCreating] = useState(false);
  const [planOpen, setPlanOpen] = useState(false);
  const [restore, setRestore] = useState<Backup | null>(null);
  const [restoreSel, setRestoreSel] = useState<Set<string>>(new Set());
  const [restoring, setRestoring] = useState(false);
  const [del, setDel] = useState<Backup | null>(null);
  const [deleting, setDeleting] = useState(false);

  const list = data?.backups ?? [];
  const srcs = data?.sources ?? [];
  const plan = data?.plan ?? { every: 0, items: [], keep: 7 };
  const days = [...new Set(list.map((b) => dayOf(b.created)))];

  const startRestore = async () => {
    if (!restore) return;
    setRestoring(true);
    try {
      const r = await api.post<{ job: string }>(`/api/servers/${encodeURIComponent(info.id)}/backups/${encodeURIComponent(restore.id)}/restore`, { items: [...restoreSel] });
      addJob({ id: r.job, kind: "restore" });
      setRestore(null);
    } catch (e) {
      toast.danger("No se pudo restaurar", { description: messageOf(e) });
    } finally {
      setRestoring(false);
    }
  };
  const remove = async () => {
    if (!del) return;
    setDeleting(true);
    try {
      await api.del(`/api/servers/${encodeURIComponent(info.id)}/backups/${encodeURIComponent(del.id)}`);
      toast(`Respaldo de las ${hhmm(del.created)} eliminado`, { description: bytes(del.size) + " liberados" });
      setDel(null);
      void load();
    } catch (e) {
      toast.danger("No se eliminó", { description: messageOf(e) });
    } finally {
      setDeleting(false);
    }
  };
  const download = (b: Backup) => {
    const a = document.createElement("a");
    a.href = `/api/servers/${encodeURIComponent(info.id)}/backups/${encodeURIComponent(b.id)}/download`;
    a.download = b.file;
    document.body.appendChild(a);
    a.click();
    a.remove();
  };

  return (
    <Page>
      <PageHeader
        title="Respaldos"
        meta={
          data ? (
            <>
              <span>
                <span className="num text-foreground">{list.length}</span> {list.length === 1 ? "respaldo" : "respaldos"}
              </span>
              <Dot />
              <span>
                <span className="num text-foreground">{bytes(data.used)}</span> usados · {bytes(data.free)} libres en disco
              </span>
              <Dot />
              <span>{plan.every ? `${EVERY.find(([h]) => h === plan.every)?.[1] ?? `Cada ${plan.every} h`} · guarda los últimos ${plan.keep}` : "Sin automáticos"}</span>
            </>
          ) : undefined
        }
      >
        {canCreate && (
          <>
            <Button size="sm" variant="ghost" isDisabled={!data} onPress={() => setPlanOpen(true)}>
              Programar
            </Button>
            <Button size="sm" variant="primary" isDisabled={!data} onPress={() => setCreating(true)}>
              <IconArchive /> Nuevo respaldo
            </Button>
          </>
        )}
      </PageHeader>

      {!data ? (
        <p className="py-16 text-center text-[13px] text-subtle">{err ? <span className="text-danger">{err}</span> : "Leyendo la carpeta del servidor…"}</p>
      ) : (
        <>
          <motion.div variants={stagger.item} className="grid gap-4 md:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
            <div className="rounded-xl border border-line bg-surface p-4">
              <p className="text-xs text-subtle">Perfiles</p>
              <ul className="mt-2 grid gap-2 sm:grid-cols-2">
                {profilesOf(srcs).map((p) => (
                  <li key={p.name} className="flex items-center justify-between gap-3 rounded-lg border border-line bg-[#0f0f0f] px-3 py-2.5">
                    <span className="min-w-0">
                      <span className="block text-[13px] font-medium">{p.name}</span>
                      <span className="block truncate text-xs text-subtle">{summary(srcs.filter((s) => p.items.includes(s.id)))}</span>
                    </span>
                    <span className="num shrink-0 text-xs text-muted">{bytes(sizeOf(srcs, p.items))}</span>
                  </li>
                ))}
              </ul>
            </div>
            <button onClick={() => setPlanOpen(true)} className="group flex flex-col rounded-xl border border-line bg-surface p-4 text-left transition-colors hover:border-line-strong">
              <span className="flex items-center gap-2 text-xs text-subtle">
                <IconClock className="size-4 text-accent-text" /> Automáticos
              </span>
              <span className="mt-2 text-[22px] leading-none font-semibold tracking-tight">{plan.every ? (EVERY.find(([h]) => h === plan.every)?.[1] ?? `Cada ${plan.every} h`) : "Apagados"}</span>
              <span className="mt-2 text-xs text-subtle">
                {plan.every ? (
                  <>
                    {summary(srcs.filter((s) => plan.items.includes(s.id))) || "Nada elegido"} · guarda los últimos {plan.keep}
                    {data.next ? ` · siguiente ${data.next <= Date.now() ? "en un momento" : `a las ${hhmm(data.next)}`}` : ""}
                  </>
                ) : (
                  "Solo se respalda cuando lo pides"
                )}
              </span>
              <span className="mt-auto pt-3 text-xs text-accent-text group-hover:underline">Cambiar</span>
            </button>
          </motion.div>

          <AnimatePresence>
            {jobs.map((job) => (
              <Running
                key={job.id}
                job={job.id}
                onDone={(j) => {
                  if (j.error) toast.danger(job.kind === "restore" ? "La restauración falló" : "El respaldo falló", { description: j.error });
                  else if (job.kind === "restore") toast.success("Respaldo restaurado", { description: "Antes se guardó una copia de lo que había." });
                  else toast.success("Respaldo creado", { description: typeof j.result?.size === "number" ? bytes(j.result.size as number) : undefined });
                  ended.current.add(job.id);
                  setJobs((l) => l.filter((x) => x.id !== job.id));
                  void load();
                }}
              />
            ))}
          </AnimatePresence>

          <motion.div variants={stagger.item} className="flex flex-col gap-6">
            {list.length === 0 && !jobs.length && (
              <div className="flex flex-col items-center gap-3 rounded-xl border border-dashed border-line-strong px-6 py-12 text-center">
                <IconArchive className="size-5 text-subtle" />
                <p className="text-[13.5px] font-medium">Este servidor todavía no tiene respaldos</p>
                <div className={`flex gap-2 ${canCreate ? "" : "hidden"}`}>
                  <Button size="sm" variant="secondary" onPress={() => setPlanOpen(true)}>
                    Programar
                  </Button>
                  <Button size="sm" variant="primary" onPress={() => setCreating(true)}>
                    <IconArchive /> Respaldar ahora
                  </Button>
                </div>
              </div>
            )}
            {days.map((d) => (
              <section key={d}>
                <h2 className="mb-2 text-xs font-medium text-subtle">{d}</h2>
                <ul className="overflow-hidden rounded-xl border border-line bg-surface">
                  <AnimatePresence initial={false}>
                    {list
                      .filter((b) => dayOf(b.created) === d)
                      .map((b) => (
                        <motion.li key={b.id} layout initial={{ opacity: 0, height: 0 }} animate={{ opacity: 1, height: "auto" }} exit={{ opacity: 0, height: 0 }} transition={{ duration: 0.25, ease: EASE }} className="border-b border-line last:border-b-0">
                          <div className="grid grid-cols-[76px_minmax(0,1fr)_150px_80px_auto] items-center gap-4 px-5 py-3 text-[13px] hover:bg-[#141414]">
                            <span className="flex flex-col">
                              <span className="num font-medium">{hhmm(b.created)}</span>
                              <span className="num text-xs text-subtle">#{code(b.id)}</span>
                            </span>
                            <span className="min-w-0">
                              <Tooltip delay={300}>
                                <span className="block cursor-default truncate">{b.note || summary(b.items)}</span>
                                <Tooltip.Content className="max-w-xs">
                                  {b.items.map((x) => x.label).join(", ")} · {b.file}
                                </Tooltip.Content>
                              </Tooltip>
                              {b.note && <span className="block truncate text-xs text-subtle">{summary(b.items)}</span>}
                            </span>
                            <span className={`text-xs whitespace-nowrap ${KIND[b.kind]?.cls ?? "text-muted"}`}>{KIND[b.kind]?.label ?? b.kind}</span>
                            <span className="num text-right text-muted">{bytes(b.size)}</span>
                            <span className="flex justify-end gap-1">
                              {canRestore && (
                                <Button size="sm" variant="secondary" onPress={() => (setRestore(b), setRestoreSel(new Set(b.items.map((i) => i.id))))}>
                                  <IconHistory /> Restaurar
                                </Button>
                              )}
                              <Dropdown>
                                <Dropdown.Trigger aria-label="Más opciones" className="grid size-8 place-items-center rounded-md text-subtle transition-colors hover:bg-[#1f1f1f] hover:text-foreground">
                                  <IconDots className="size-4" />
                                </Dropdown.Trigger>
                                <Dropdown.Popover className="min-w-44">
                                  <Dropdown.Menu onAction={(k) => (k === "dl" ? download(b) : setDel(b))}>
                                    <Dropdown.Item id="dl" textValue="Descargar">
                                      <IconDownload className="size-4 text-muted" />
                                      <Label>Descargar</Label>
                                    </Dropdown.Item>
                                    {canRestore ? (
                                      <Dropdown.Item id="del" textValue="Eliminar" variant="danger">
                                        <IconTrash className="size-4 text-danger" />
                                        <Label>Eliminar</Label>
                                      </Dropdown.Item>
                                    ) : null}
                                  </Dropdown.Menu>
                                </Dropdown.Popover>
                              </Dropdown>
                            </span>
                          </div>
                        </motion.li>
                      ))}
                  </AnimatePresence>
                </ul>
              </section>
            ))}
          </motion.div>

          <NewBackup srcs={srcs} open={creating} onOpenChange={setCreating} onStarted={(id) => addJob({ id, kind: "backup" })} />
          <PlanModal srcs={srcs} plan={plan} open={planOpen} onOpenChange={setPlanOpen} onSaved={load} />
        </>
      )}

      <AlertDialog.Backdrop isOpen={!!restore} onOpenChange={(v) => !v && !restoring && setRestore(null)}>
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[480px]">
            <AlertDialog.Header>
              <AlertDialog.Icon status="warning" />
              <AlertDialog.Heading>Restaurar #{restore ? `${code(restore.id)} · ${dayOf(restore.created).toLowerCase()}, ${hhmm(restore.created)}` : ""}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body>
              <p className="text-sm text-muted">Solo se restaura lo seleccionado. Antes se guarda una copia del estado actual{state !== "offline" ? " y el servidor se detiene durante el proceso" : ""}.</p>
              <ul className="mt-3 flex flex-col gap-1 rounded-lg border border-line p-2">
                {restore?.items.map((it) => (
                  <li key={it.id} className="flex items-center gap-2.5 px-1.5 py-1 text-[13px]">
                    <Check
                      on={restoreSel.has(it.id)}
                      label={it.label}
                      set={(v) =>
                        setRestoreSel((s) => {
                          const n = new Set(s);
                          if (v) n.add(it.id);
                          else n.delete(it.id);
                          return n;
                        })
                      }
                    />
                    <span className={it.id.startsWith("w:") || it.id.startsWith("x:") ? "font-mono" : ""}>{it.label}</span>
                  </li>
                ))}
              </ul>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary" isDisabled={restoring}>
                Cancelar
              </Button>
              <Button variant="danger" isDisabled={!restoreSel.size} isPending={restoring} onPress={startRestore}>
                {restoring ? <Spinner color="current" size="sm" /> : null} Restaurar {restoreSel.size}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>

      <AlertDialog.Backdrop isOpen={!!del} onOpenChange={(v) => !v && !deleting && setDel(null)}>
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[440px]">
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>¿Eliminar este respaldo?</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body>
              <p className="text-sm text-muted">
                {del && (
                  <>
                    {dayOf(del.created)}, {hhmm(del.created)} · {summary(del.items)} · {bytes(del.size)}. Se borra del disco y no se puede recuperar.
                  </>
                )}
              </p>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary" isDisabled={deleting}>
                Cancelar
              </Button>
              <Button variant="danger" isPending={deleting} onPress={remove}>
                Eliminar
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </Page>
  );
}

