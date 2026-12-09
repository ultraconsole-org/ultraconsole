import { AlertDialog, Button, Spinner, Tooltip, toast } from "@heroui/react";
import { IconArrowLeft, IconArrowRight, IconCheck, IconFolder, IconGripVertical, IconLock, IconPackage, IconRefresh, IconTrash, IconUpload } from "@tabler/icons-react";
import { AnimatePresence, Reorder, motion } from "motion/react";
import { useCallback, useEffect, useRef, useState } from "react";
import { EASE } from "../../ui";
import { ApiError, api, messageOf } from "../api";
import { Dot, Page, PageHeader, stagger } from "../common";
import { navigate } from "../router";
import { useCan } from "../team";
import { useServer } from "../server";

type Pack = {
  id: string;
  name: string;
  desc: string;
  format?: string;
  warn?: string;
  builtin: boolean;
  locked?: string;
  folder: boolean;
  size: number;
  restart: boolean;
  missing: boolean;
  new: boolean;
  path?: string;
};
type View = {
  supported: boolean;
  reason?: string;
  dir: string;
  format?: string;
  online: boolean;
  live: boolean;
  folia: boolean;
  noWorld: boolean;
  enabled: string[];
  packs: Pack[];
};
type Job = { done: boolean; error?: string; result?: Record<string, unknown>; stages?: { detail?: string; progress?: number }[] };

async function pollJob(id: string, onTick?: (j: Job) => void): Promise<Job> {
  for (;;) {
    try {
      const j = await api.get<Job>(`/api/jobs/${encodeURIComponent(id)}`);
      onTick?.(j);
      if (j.done) return j;
    } catch {
      /* se reintenta */
    }
    await new Promise((r) => setTimeout(r, 600));
  }
}

/** Revisión en el navegador; el panel vuelve a revisar todo (contenido incluido) al recibirlo. */
async function looksLikeZip(f: File) {
  if (!f.name.toLowerCase().endsWith(".zip")) return "Los datapacks se suben como .zip.";
  if (f.size > 512 << 20) return "El datapack pasa de 512 MB.";
  const head = new Uint8Array(await f.slice(0, 4).arrayBuffer());
  if (head[0] !== 0x50 || head[1] !== 0x4b || head[2] !== 0x03 || head[3] !== 0x04) return "Ese archivo no es un .zip de verdad.";
  return null;
}

function uploadZip(url: string, file: File, onProgress: (p: number) => void) {
  return new Promise<Pack>((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("POST", url);
    xhr.setRequestHeader("Content-Type", "application/octet-stream");
    xhr.upload.onprogress = (e) => e.lengthComputable && onProgress(e.loaded / e.total);
    xhr.onload = () => {
      let data: Record<string, unknown> = {};
      try {
        data = JSON.parse(xhr.responseText);
      } catch {
        /* sin cuerpo */
      }
      if (xhr.status >= 200 && xhr.status < 300) resolve(data as Pack);
      else reject(new ApiError(xhr.status, String(data.error ?? "unknown"), String(data.message ?? "No se pudo subir.")));
    };
    xhr.onerror = () => reject(new ApiError(0, "offline", "Se cortó la conexión con el panel durante la subida."));
    xhr.send(file);
  });
}

function size(b: number) {
  if (b >= 1 << 20) return `${(b / (1 << 20)).toFixed(1)} MB`;
  if (b >= 1024) return `${Math.round(b / 1024)} KB`;
  return b ? `${b} B` : "";
}

type Change = "enable" | "disable" | "move" | "new" | undefined;
const CHANGE_LABEL: Record<Exclude<Change, undefined>, string> = { enable: "Se activará", disable: "Se desactivará", move: "Cambia de prioridad", new: "Subido" };

function PackRow({ p, side, onMove, onDelete, change, busy }: { p: Pack; side: "on" | "off"; onMove: () => void; onDelete: () => void; change: Change; busy: boolean }) {
  const movable = !p.locked && !p.missing;
  const note = p.missing ? (
    <span className="text-danger">El archivo ya no está en la carpeta</span>
  ) : p.warn ? (
    <span className="text-warning">{p.warn}</span>
  ) : p.restart && (change === "enable" || side === "on") ? (
    <span className="text-warning">Cambia la generación del mundo: necesita reiniciar</span>
  ) : p.new ? (
    <span className="text-accent-text">Nuevo: Minecraft lo activa solo al encender</span>
  ) : null;
  return (
    <div className="group relative flex min-h-14 items-center gap-3 px-3 py-2">
      <AnimatePresence>{change && <motion.span initial={{ scaleY: 0 }} animate={{ scaleY: 1 }} exit={{ scaleY: 0 }} className={`absolute inset-y-3 left-0 w-0.5 rounded-full ${change === "new" ? "bg-accent" : "bg-warning"}`} />}</AnimatePresence>
      {side === "on" && movable ? <IconGripVertical className="size-4 shrink-0 cursor-grab text-[#3a3a3a] active:cursor-grabbing" /> : <span className="w-4 shrink-0" />}
      <span className="grid size-8 shrink-0 place-items-center rounded-md bg-[#161616] text-muted">{p.locked ? <IconLock className="size-4" /> : p.folder ? <IconFolder className="size-4" /> : <IconPackage className="size-4" />}</span>
      <span className="min-w-0 flex-1">
        <span className="flex items-baseline gap-2">
          <span className="truncate font-mono text-[13px]">{p.name}</span>
          {p.format && <span className="num shrink-0 text-[11px] text-subtle">formato {p.format}</span>}
          {!p.folder && p.size > 0 && <span className="num shrink-0 text-[11px] text-subtle">{size(p.size)}</span>}
        </span>
        <span className="block truncate text-xs text-subtle" title={p.warn ?? p.desc}>
          {change ? <span className={change === "new" ? "text-accent-text" : "text-warning"}>{CHANGE_LABEL[change]}</span> : (note ?? (p.desc || (p.locked ? p.locked : "")))}
        </span>
      </span>
      {p.locked ? (
        <span className="shrink-0 text-[11px] text-subtle">{p.locked}</span>
      ) : (
        <span className="flex shrink-0 items-center gap-0.5">
          {!p.builtin && (
            <Tooltip delay={400}>
              <button
                onClick={onDelete}
                disabled={busy}
                aria-label={`Quitar ${p.name}`}
                className="grid size-7 place-items-center rounded-md text-subtle opacity-0 transition hover:bg-[#1d1d1d] hover:text-danger group-hover:opacity-100 focus-visible:opacity-100 disabled:pointer-events-none"
              >
                <IconTrash className="size-4" />
              </button>
              <Tooltip.Content className="text-xs">Quitar</Tooltip.Content>
            </Tooltip>
          )}
          {movable && (
            <Tooltip delay={400}>
              <button
                onClick={onMove}
                disabled={busy}
                aria-label={side === "on" ? `Desactivar ${p.name}` : `Activar ${p.name}`}
                className="grid size-7 place-items-center rounded-md text-subtle transition-colors hover:bg-[#1d1d1d] hover:text-foreground disabled:pointer-events-none"
              >
                {side === "on" ? <IconArrowRight className="size-4" /> : <IconArrowLeft className="size-4" />}
              </button>
              <Tooltip.Content className="text-xs">{side === "on" ? "Desactivar" : "Activar"}</Tooltip.Content>
            </Tooltip>
          )}
        </span>
      )}
    </div>
  );
}

export function Datapacks() {
  const { info, state } = useServer();
  const canEdit = useCan(info.id)("datapacks.edit");
  const base = `/api/servers/${encodeURIComponent(info.id)}/datapacks`;
  const [view, setView] = useState<View | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [on, setOn] = useState<string[]>([]);
  const [fresh, setFresh] = useState<string[]>([]);
  const [phase, setPhase] = useState<"idle" | "applying" | "reloading" | "done">("idle");
  const [progress, setProgress] = useState("");
  const [doneText, setDoneText] = useState("");
  const [ups, setUps] = useState<{ name: string; p: number }[]>([]);
  const [del, setDel] = useState<Pack | null>(null);
  const picker = useRef<HTMLInputElement>(null);

  const load = useCallback(
    async (keepDraft = false) => {
      try {
        const v = await api.get<View>(base);
        setView(v);
        setErr(null);
        if (!keepDraft) setOn(v.enabled);
      } catch (e) {
        setErr(messageOf(e));
      }
    },
    [base],
  );
  // Se vuelve a leer al encender o apagar: cambia de dónde sale el estado (level.dat o el servidor).
  const stable = state === "online" || state === "offline";
  useEffect(() => {
    if (stable) void load();
  }, [load, state, stable]);

  const packs: Record<string, Pack> = Object.fromEntries((view?.packs ?? []).map((p) => [p.id, p]));
  const applied = view?.enabled ?? [];
  const off = (view?.packs ?? []).map((p) => p.id).filter((id) => !on.includes(id));
  const busy = phase === "applying" || phase === "reloading";

  const keptApplied = applied.filter((id) => on.includes(id));
  const keptDraft = on.filter((id) => applied.includes(id));
  const changeOf = (id: string): Change => {
    if (on.includes(id) && !applied.includes(id)) return "enable";
    if (!on.includes(id) && applied.includes(id)) return "disable";
    if (on.includes(id) && keptApplied.indexOf(id) !== keptDraft.indexOf(id)) return "move";
    if (fresh.includes(id)) return "new";
    return undefined;
  };
  const changes = (view?.packs ?? []).filter((p) => {
    const c = changeOf(p.id);
    return c && c !== "new";
  });
  const dirty = changes.length > 0;
  const blocked = view?.online && view.folia ? "Folia no permite cambiar datapacks con el servidor encendido" : view?.noWorld ? "El mundo todavía no existe: enciéndelo una vez" : null;

  const finish = (text: string) => {
    setDoneText(text);
    setPhase("done");
    setTimeout(() => setPhase("idle"), 2600);
  };

  const apply = async () => {
    if (!view) return;
    setPhase("applying");
    setProgress("");
    const t0 = performance.now();
    try {
      const r = await api.post<{ job?: string; saved?: boolean; restart?: string[] }>(`${base}/apply`, { enabled: on });
      let restart = r.restart ?? [];
      if (r.job) {
        const j = await pollJob(r.job, (j) => setProgress(j.stages?.[0]?.detail ?? ""));
        if (j.error) throw new Error(j.error);
        const errors = (j.result?.errors as string[] | undefined) ?? [];
        restart = (j.result?.restart as string[] | undefined) ?? [];
        if (errors.length) toast.danger("Algunos cambios no se aplicaron", { description: errors.join(" ") });
        finish(`Datapacks aplicados · ${((performance.now() - t0) / 1000).toFixed(1)} s`);
      } else finish("Guardado en el mundo · se aplica al encender");
      if (restart.length) toast.warning(`${restart.join(", ")} necesita reiniciar`, { description: "Cambia la generación del mundo o las dimensiones: con la recarga no basta. Los chunks ya generados no cambian." });
      setFresh([]);
    } catch (e) {
      toast.danger("No se aplicaron los datapacks", { description: messageOf(e) });
      setPhase("idle");
    }
    void load();
  };

  const reload = async () => {
    setPhase("reloading");
    try {
      const r = await api.post<{ ok: boolean; ms?: number; message?: string }>(`${base}/reload`);
      if (r.ok) finish(`Recargado · ${((r.ms ?? 0) / 1000).toFixed(1)} s`);
      else {
        toast.danger("La recarga falló", { description: r.message });
        setPhase("idle");
      }
    } catch (e) {
      toast.danger("No se recargó", { description: messageOf(e) });
      setPhase("idle");
    }
    setFresh([]);
    void load(true);
  };

  const upload = async (files: File[], overwrite = false) => {
    for (const f of files) {
      const why = await looksLikeZip(f);
      if (why) {
        toast.danger(`${f.name} no se subió`, { description: why });
        continue;
      }
      setUps((u) => [...u, { name: f.name, p: 0 }]);
      try {
        const p = await uploadZip(`${base}/upload?name=${encodeURIComponent(f.name)}${overwrite ? "&overwrite=1" : ""}`, f, (x) => setUps((u) => u.map((y) => (y.name === f.name ? { ...y, p: x } : y))));
        setFresh((x) => [...x, p.id]);
        if (p.warn) toast.warning(`${p.name} subido`, { description: p.warn });
        else toast.success(`${p.name} subido`, { description: p.restart ? "Cambia la generación del mundo: al activarlo hay que reiniciar." : undefined });
      } catch (e) {
        if (e instanceof ApiError && e.code === "exists") toast.warning(e.message, { description: "¿Reemplazarlo?", actionProps: { children: "Reemplazar", onPress: () => void upload([f], true) } });
        else toast.danger(`${f.name} no se subió`, { description: messageOf(e) });
      }
      setUps((u) => u.filter((y) => y.name !== f.name));
    }
    void load(true);
  };

  const remove = async (p: Pack) => {
    try {
      const r = await api.post<{ trash: string }>(`${base}/delete`, { id: p.id });
      setOn((l) => l.filter((x) => x !== p.id));
      toast(`${p.name} quitado`, {
        description: "Queda 7 días en la papelera de Archivos.",
        actionProps: {
          children: "Deshacer",
          onPress: async () => {
            try {
              await api.post(`/api/servers/${encodeURIComponent(info.id)}/files/restore`, { trash: r.trash });
              toast.success(`${p.name} devuelto`, { description: "Quedó desactivado; actívalo si lo quieres usar." });
            } catch (x) {
              toast.danger("No se pudo devolver", { description: messageOf(x) });
            }
            void load(true);
          },
        },
      });
    } catch (e) {
      toast.danger(`No se quitó ${p.name}`, { description: messageOf(e) });
    }
    void load(true);
  };

  if (view && !view.supported)
    return (
      <Page>
        <PageHeader title="Datapacks" />
        <motion.div variants={stagger.item} className="rounded-xl border border-line bg-surface px-6 py-14 text-center text-[13px] text-muted">
          {view.reason}
        </motion.div>
      </Page>
    );

  return (
    <Page>
      <PageHeader
        title="Datapacks"
        meta={
          view && (
            <>
              <button onClick={() => navigate(`/archivos?ruta=${encodeURIComponent(view.dir)}`)} className="font-mono text-foreground hover:underline">
                {view.dir || "datapacks"}
              </button>
              {view.format && (
                <>
                  <Dot />
                  <span>Formato del servidor {view.format}</span>
                </>
              )}
            </>
          )
        }
      >
        {canEdit && (
        <>
        <span className="inline-flex">
          <Button size="sm" variant="secondary" isDisabled={busy || !view} onPress={() => picker.current?.click()}>
            <IconUpload /> Subir datapack
          </Button>
          <input
            ref={picker}
            type="file"
            accept=".zip,application/zip"
            multiple
            className="sr-only"
            onChange={(e) => {
              const fs = [...(e.target.files ?? [])];
              e.target.value = "";
              if (fs.length) void upload(fs);
            }}
          />
        </span>
        <Tooltip delay={400}>
          <Button size="sm" variant="secondary" isDisabled={busy || dirty || !view?.online} onPress={reload}>
            <IconRefresh /> Recargar
          </Button>
          <Tooltip.Content className="text-xs">{!view?.online ? "El servidor está apagado: los lee al encender" : dirty ? "Aplica o descarta los cambios primero" : "Vuelve a leer los datapacks del disco (minecraft:reload)"}</Tooltip.Content>
        </Tooltip>
        </>
        )}
      </PageHeader>

      {err && !view && <p className="py-12 text-center text-[13px] text-danger">{err}</p>}
      {!view && !err && <p className="py-12 text-center text-[13px] text-subtle">Leyendo los datapacks…</p>}

      {view && (
        <motion.div variants={stagger.item} inert={!canEdit}>
          <AnimatePresence>
            {ups.length > 0 && (
              <motion.div initial={{ opacity: 0, height: 0 }} animate={{ opacity: 1, height: "auto" }} exit={{ opacity: 0, height: 0 }} className="mb-4 overflow-hidden rounded-xl border border-line bg-surface px-4 py-2">
                {ups.map((u) => (
                  <div key={u.name} className="flex items-center gap-3 py-1 text-xs text-muted">
                    <Spinner size="sm" className="size-3" />
                    <span className="truncate font-mono">{u.name}</span>
                    <span className="h-1 flex-1 overflow-hidden rounded-full bg-[#1f1f1f]">
                      <span className="block h-full bg-accent transition-[width]" style={{ width: `${u.p * 100}%` }} />
                    </span>
                    <span className="num w-16 text-right">{u.p < 1 ? `${Math.round(u.p * 100)}%` : "Revisando"}</span>
                  </div>
                ))}
              </motion.div>
            )}
          </AnimatePresence>
          <div className={`grid gap-5 transition-opacity duration-300 lg:grid-cols-2 ${busy ? "pointer-events-none opacity-40" : ""}`}>
            <section className="overflow-hidden rounded-xl border border-line bg-surface">
              <header className="flex h-12 items-center justify-between border-b border-line px-5">
                <h2 className="text-[13.5px] font-semibold">
                  Activos <span className="num ms-1 text-xs font-normal text-subtle">{on.length}</span>
                </h2>
                <span className="text-xs text-subtle">Los de abajo tienen prioridad</span>
              </header>
              <Reorder.Group axis="y" values={on} onReorder={setOn} className="divide-y divide-line">
                <AnimatePresence initial={false}>
                  {on
                    .filter((id) => packs[id])
                    .map((id) => (
                      <Reorder.Item
                        key={id}
                        value={id}
                        dragListener={!packs[id].locked && !packs[id].missing && !busy}
                        initial={{ opacity: 0, x: 16 }}
                        animate={{ opacity: 1, x: 0 }}
                        exit={{ opacity: 0, x: 16 }}
                        transition={{ duration: 0.22, ease: EASE }}
                        whileDrag={{ backgroundColor: "#1a1a1a", boxShadow: "0 12px 30px -10px rgb(0 0 0 / 0.9)" }}
                        className="relative bg-surface"
                      >
                        <PackRow p={packs[id]} side="on" change={changeOf(id)} busy={busy} onDelete={() => setDel(packs[id])} onMove={() => setOn((l) => l.filter((x) => x !== id))} />
                      </Reorder.Item>
                    ))}
                </AnimatePresence>
              </Reorder.Group>
              {on.length === 0 && <p className="py-12 text-center text-[13px] text-subtle">Ninguno activo</p>}
            </section>

            <section className="overflow-hidden rounded-xl border border-line bg-surface">
              <header className="flex h-12 items-center border-b border-line px-5">
                <h2 className="text-[13.5px] font-semibold">
                  Disponibles <span className="num ms-1 text-xs font-normal text-subtle">{off.length}</span>
                </h2>
              </header>
              <ul className="divide-y divide-line">
                <AnimatePresence initial={false}>
                  {off.map((id) => (
                    <motion.li key={id} layout initial={{ opacity: 0, x: -16 }} animate={{ opacity: 1, x: 0 }} exit={{ opacity: 0, x: -16 }} transition={{ duration: 0.22, ease: EASE }}>
                      <PackRow p={packs[id]} side="off" change={changeOf(id)} busy={busy} onDelete={() => setDel(packs[id])} onMove={() => setOn((l) => [...l, id])} />
                    </motion.li>
                  ))}
                </AnimatePresence>
              </ul>
              {off.length === 0 && <p className="py-12 text-center text-[13px] text-subtle">Todos están activos</p>}
            </section>
          </div>
        </motion.div>
      )}

      <AnimatePresence>
        {(dirty || phase !== "idle") && (
          <motion.div
            initial={{ y: 24, opacity: 0, x: "-50%" }}
            animate={{ y: 0, opacity: 1, x: "-50%" }}
            exit={{ y: 24, opacity: 0, x: "-50%" }}
            transition={{ duration: 0.28, ease: EASE }}
            className="fixed bottom-6 left-[calc(50%+124px)] z-30 flex h-12 items-center gap-4 overflow-hidden whitespace-nowrap rounded-xl border border-line-strong bg-[#161616] pr-2 pl-4 text-[13px] shadow-[0_16px_40px_-12px_rgb(0_0_0/0.9)]"
          >
            <AnimatePresence mode="wait" initial={false}>
              <motion.span key={phase} initial={{ opacity: 0, y: 4 }} animate={{ opacity: 1, y: 0 }} exit={{ opacity: 0, y: -4 }} transition={{ duration: 0.15 }} className="flex items-center gap-2.5">
                {busy ? (
                  <>
                    <Spinner size="sm" className="size-4" />
                    {phase === "reloading" ? "Recargando datapacks…" : view?.online ? "Aplicando con /datapack…" : "Guardando en el mundo…"}
                    {progress && <span className="num text-subtle">{progress}</span>}
                  </>
                ) : phase === "done" ? (
                  <>
                    <IconCheck className="size-4 text-success" stroke={2.5} />
                    <span>{doneText}</span>
                  </>
                ) : (
                  <span>
                    <span className="num">{changes.length}</span> {changes.length === 1 ? "cambio sin aplicar" : "cambios sin aplicar"}
                    {blocked ? <span className="text-warning"> · {blocked}</span> : view?.online ? <span className="text-subtle"> · cada cambio recarga los datapacks</span> : <span className="text-subtle"> · se guarda en el mundo</span>}
                  </span>
                )}
              </motion.span>
            </AnimatePresence>
            {phase === "idle" && (
              <span className="flex items-center gap-1">
                <Button size="sm" variant="ghost" onPress={() => setOn(applied)}>
                  Descartar
                </Button>
                <Button size="sm" variant="primary" isDisabled={!!blocked} onPress={() => void apply()}>
                  {view?.online ? <IconRefresh /> : <IconCheck />} {view?.online ? "Aplicar" : "Guardar"}
                </Button>
              </span>
            )}
          </motion.div>
        )}
      </AnimatePresence>

      <AlertDialog.Backdrop isOpen={!!del} onOpenChange={(v) => !v && setDel(null)}>
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[420px]">
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>¿Quitar {del?.name}?</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body>
              <p className="text-sm text-muted">
                {del && view?.online && applied.includes(del.id) ? "Primero se desactiva en el servidor y después el archivo va a la papelera. " : "El archivo va a la papelera. "}
                Se puede devolver durante 7 días.
              </p>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                Cancelar
              </Button>
              <Button slot="close" variant="danger" onPress={() => del && void remove(del)}>
                Quitar
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </Page>
  );
}
