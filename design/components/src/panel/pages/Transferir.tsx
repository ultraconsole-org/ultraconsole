import { Button, Modal, Spinner, toast } from "@heroui/react";
import { IconArrowLeft, IconChevronRight, IconFile, IconFolder, IconSend } from "@tabler/icons-react";
import { useEffect, useState, useSyncExternalStore } from "react";
import { api, messageOf } from "../api";
import { ServerMark, StatusText } from "../common";
import { navigate } from "../router";
import { serverPath, useServers, type ServerInfo } from "../servers";
import { Seg } from "../setup/ui";
import { canOn, useAccess } from "../team";

type Entry = { name: string; dir: boolean; size: number };
type Listing = { path: string; entries: Entry[]; online: boolean };
type Check = { conflicts: string[]; bytes: number; files: number };
type Job = { done: boolean; error?: string; result?: Record<string, unknown>; stages?: { detail?: string; progress?: number }[] };
type Effect = { text: string };
type Conflict = "replace" | "keep" | "skip";

const join = (dir: string, name: string) => (dir ? `${dir}/${name}` : name);

function bytes(b: number) {
  if (b >= 1 << 30) return `${(b / (1 << 30)).toLocaleString(undefined, { maximumFractionDigits: 1 })} GB`;
  if (b >= 1 << 20) return `${(b / (1 << 20)).toLocaleString(undefined, { maximumFractionDigits: 1 })} MB`;
  if (b >= 1024) return `${Math.round(b / 1024)} KB`;
  return `${b} B`;
}

/* Progreso de cada transferencia en curso, para la notificación de carga (sigue aunque se cierre el diálogo). */
const prog = new Map<string, { detail: string; p: number }>();
const psubs = new Set<() => void>();
const setProg = (k: string, v: { detail: string; p: number }) => (prog.set(k, v), psubs.forEach((f) => f()));

function Progress({ k }: { k: string }) {
  const v = useSyncExternalStore(
    (f) => (psubs.add(f), () => psubs.delete(f)),
    () => prog.get(k),
  );
  const pct = Math.round((v?.p ?? 0) * 100);
  return (
    <span className="flex min-w-[240px] flex-col gap-1.5">
      <span className="num">{v?.detail || "Preparando"}</span>
      <span className="block h-1 w-full overflow-hidden rounded-full bg-[#262626]">
        <span className="block h-full rounded-full bg-accent transition-[width] duration-300" style={{ width: `${pct}%` }} />
      </span>
    </span>
  );
}

async function pollJob(id: string, onTick: (j: Job) => void): Promise<Job> {
  for (;;) {
    try {
      const j = await api.get<Job>(`/api/jobs/${encodeURIComponent(id)}`);
      onTick(j);
      if (j.done) return j;
    } catch {
      /* se reintenta */
    }
    await new Promise((r) => setTimeout(r, 600));
  }
}

/** Transferir elementos de esta carpeta a la de otro servidor de la máquina. */
export function TransferModal({ from, dir, names, online, open, onClose, onDone }: { from: ServerInfo; dir: string; names: string[]; online: boolean; open: boolean; onClose: () => void; onDone: (moved: boolean) => void }) {
  const all = useServers();
  const access = useAccess();
  // Solo a servidores donde también puede editar archivos (el servidor lo exige igual).
  const targets = all.filter((s) => s.id !== from.id && s.control !== "observe" && (s.status ?? "ready") === "ready" && (!s.node || s.node.online) && canOn(access, s.id, "archivos.edit"));
  // Con máquinas vinculadas se dice en cuál está cada uno.
  const multi = all.some((s) => s.node);
  const where = (s: ServerInfo) => (s.node ? s.node.name : "Este panel");
  const canMove = canOn(access, from.id, "archivos.delete");
  const [to, setTo] = useState<ServerInfo | null>(null);
  const [path, setPath] = useState("");
  const [list, setList] = useState<Listing | null>(null);
  const [listErr, setListErr] = useState("");
  const [move, setMove] = useState(false);
  const [check, setCheck] = useState<Check | null>(null);
  const [conflict, setConflict] = useState<Conflict>("keep");
  const [phase, setPhase] = useState<"pick" | "checking" | "conflicts" | "running">("pick");
  const [detail, setDetail] = useState("");
  const [progress, setProgress] = useState(0);

  useEffect(() => {
    if (!open) return;
    setTo(null);
    setPath("");
    setList(null);
    setMove(false);
    setCheck(null);
    setConflict("keep");
    setPhase("pick");
  }, [open]);

  useEffect(() => {
    if (!to) return;
    let live = true;
    setList(null);
    setListErr("");
    api
      .get<Listing>(`/api/servers/${encodeURIComponent(to.id)}/files?path=${encodeURIComponent(path)}`)
      .then((l) => live && setList(l))
      .catch((e) => live && setListErr(messageOf(e)));
    return () => {
      live = false;
    };
  }, [to, path]);

  const what = names.length === 1 ? names[0] : `${names.length} elementos`;
  const body = (extra: Record<string, unknown> = {}) => ({ paths: names.map((n) => join(dir, n)), to: to!.id, dest: path, move, ...extra });
  const base = `/api/servers/${encodeURIComponent(from.id)}/files/transfer`;
  const busy = phase === "checking" || phase === "running";

  const start = async (c: Conflict | "") => {
    if (!to) return;
    setPhase("running");
    setDetail("");
    setProgress(0);
    try {
      const { job } = await api.post<{ job: string }>(base, body({ conflict: c }));
      // Ya empezó: el diálogo se cierra y el avance queda en una notificación.
      setProg(job, { detail: "", p: 0 });
      const key = toast(`${move ? "Moviendo" : "Copiando"} ${what} a ${to.name}`, { description: <Progress k={job} />, isLoading: true, timeout: 0 });
      onClose();
      const j = await pollJob(job, (j) => {
        setDetail(j.stages?.[0]?.detail ?? "");
        setProgress(j.stages?.[0]?.progress ?? 0);
        setProg(job, { detail: j.stages?.[0]?.detail ?? "", p: j.stages?.[0]?.progress ?? 0 });
      });
      toast.close(key);
      prog.delete(job);
      if (j.error) {
        toast.danger(move ? "No se movió" : "No se transfirió", { description: j.error });
        setPhase("pick");
        return;
      }
      const done = (j.result?.names as string[] | undefined) ?? [];
      const skipped = (j.result?.skipped as string[] | undefined) ?? [];
      const fx = (j.result?.effects as Effect[] | undefined) ?? [];
      const dest = to;
      const title = done.length ? `${done.length === 1 ? done[0] : `${done.length} elementos`} ${move ? "movido" : "copiado"} a ${dest.name}` : "No se transfirió nada";
      const desc = [skipped.length ? `Se omitió ${skipped.join(", ")}.` : "", ...fx.map((f) => f.text)].filter(Boolean).join(" ");
      const action = { children: `Abrir en ${dest.name}`, onPress: () => navigate(serverPath(dest.id, `/archivos${path ? `?ruta=${encodeURIComponent(path)}` : ""}`)) };
      if (fx.length) toast.warning(title, { description: desc, actionProps: action });
      else toast.success(title, { description: desc || undefined, actionProps: action });
      onDone(move);
    } catch (e) {
      toast.danger(move ? "No se movió" : "No se transfirió", { description: messageOf(e) });
      setPhase("pick");
    }
  };

  const leave = async () => {
    if (!to) return;
    setPhase("checking");
    try {
      const c = await api.post<Check>(`${base}/check`, body());
      setCheck(c);
      if (c.conflicts.length) setPhase("conflicts");
      else void start("");
    } catch (e) {
      toast.danger("No se puede transferir ahí", { description: messageOf(e) });
      setPhase("pick");
    }
  };

  const crumbs = path ? path.split("/") : [];
  const dirs = (list?.entries ?? []).filter((e) => e.dir);
  const files = (list?.entries ?? []).filter((e) => !e.dir);

  return (
    <Modal.Backdrop isOpen={open} onOpenChange={(v) => !v && !busy && onClose()} isDismissable={!busy}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-[560px]">
          <Modal.Header>
            <Modal.Heading>{to ? `Transferir ${what} a ${to.name}` : `Transferir ${what}`}</Modal.Heading>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-4">
            {!to && (
              <>
                {targets.length === 0 ? (
                  <p className="rounded-lg border border-line px-4 py-8 text-center text-[13px] text-subtle">No hay otros servidores a los que transferir.</p>
                ) : (
                  <ul className="flex max-h-[360px] flex-col overflow-y-auto overscroll-contain rounded-lg border border-line">
                    {targets.map((s) => (
                      <li key={s.id} className="border-b border-line last:border-b-0">
                        <button type="button" onClick={() => setTo(s)} className="flex w-full items-center gap-3 px-3.5 py-2.5 text-left transition-colors hover:bg-white/[0.03]">
                          <ServerMark s={s} size={28} />
                          <span className="min-w-0 flex-1">
                            <span className="block truncate text-[13px] font-medium">{s.name}</span>
                            <span className="block truncate text-xs text-subtle">
                              {s.sw} {s.v}
                              {multi && ` · ${where(s)}`}
                            </span>
                          </span>
                          <StatusText state={s.state} />
                          <IconChevronRight className="size-4 text-subtle" />
                        </button>
                      </li>
                    ))}
                  </ul>
                )}
              </>
            )}

            {to && phase !== "conflicts" && (
              <>
                <div className="flex items-center gap-1 overflow-x-auto text-[13px]">
                  <button type="button" disabled={busy} onClick={() => (setTo(null), setPath(""))} className="me-1 grid size-6 place-items-center rounded text-subtle hover:bg-white/5 hover:text-foreground" aria-label="Elegir otro servidor">
                    <IconArrowLeft className="size-4" />
                  </button>
                  <button type="button" disabled={busy} onClick={() => setPath("")} className={`shrink-0 rounded px-1.5 py-0.5 hover:bg-white/5 ${path ? "text-subtle" : "text-foreground"}`}>
                    {to.name}
                  </button>
                  {crumbs.map((c, i) => (
                    <span key={i} className="flex shrink-0 items-center gap-1">
                      <IconChevronRight className="size-3.5 text-subtle" />
                      <button type="button" disabled={busy} onClick={() => setPath(crumbs.slice(0, i + 1).join("/"))} className={`rounded px-1.5 py-0.5 hover:bg-white/5 ${i === crumbs.length - 1 ? "text-foreground" : "text-subtle"}`}>
                        {c}
                      </button>
                    </span>
                  ))}
                </div>
                <div className="h-[300px] overflow-y-auto overscroll-contain rounded-lg border border-line">
                  {listErr ? (
                    <p className="px-4 py-10 text-center text-[13px] text-danger">{listErr}</p>
                  ) : !list ? (
                    <div className="grid h-full place-items-center">
                      <Spinner size="sm" />
                    </div>
                  ) : dirs.length + files.length === 0 ? (
                    <p className="px-4 py-10 text-center text-[13px] text-subtle">Carpeta vacía</p>
                  ) : (
                    <ul>
                      {dirs.map((e) => (
                        <li key={e.name}>
                          <button type="button" disabled={busy} onClick={() => setPath(join(path, e.name))} className="flex w-full items-center gap-2.5 px-3.5 py-2 text-left text-[13px] transition-colors hover:bg-white/[0.03]">
                            <IconFolder className="size-4 text-[#8eb8f2]" />
                            <span className="min-w-0 flex-1 truncate">{e.name}</span>
                            <IconChevronRight className="size-3.5 text-subtle" />
                          </button>
                        </li>
                      ))}
                      {files.map((e) => (
                        <li key={e.name} className={`flex items-center gap-2.5 px-3.5 py-2 text-[13px] text-subtle ${names.includes(e.name) ? "" : "opacity-60"}`}>
                          <IconFile className="size-4" />
                          <span className="min-w-0 flex-1 truncate">{e.name}</span>
                          {names.includes(e.name) && <span className="text-xs text-warning">mismo nombre</span>}
                        </li>
                      ))}
                    </ul>
                  )}
                </div>
                <div className="flex items-center justify-between gap-3">
                  <Seg
                    id="transfer-mode"
                    value={move ? "move" : "copy"}
                    onChange={(v) => setMove(v === "move")}
                    options={canMove ? [["copy", "Copiar"], ["move", "Mover"]] : [["copy", "Copiar"]]}
                  />
                  <span className="text-right text-xs text-subtle">{move ? (online ? <span className="text-warning">Apaga {from.name} para mover</span> : `Se borra de ${from.name} al terminar`) : `${from.name} conserva el original`}</span>
                </div>
                {phase === "running" && (
                  <div className="flex flex-col gap-1.5">
                    <div className="h-1.5 overflow-hidden rounded-full bg-[#1c1c1c]">
                      <div className="h-full rounded-full bg-[#3987e5] transition-[width] duration-300" style={{ width: `${Math.round(progress * 100)}%` }} />
                    </div>
                    <p className="text-xs text-subtle">{detail || "Preparando"}</p>
                  </div>
                )}
              </>
            )}

            {to && phase === "conflicts" && check && (
              <>
                <p className="text-[13px] text-muted">
                  Son {bytes(check.bytes)} en {check.files} {check.files === 1 ? "archivo" : "archivos"}. En <span className="font-mono text-foreground">/{path}</span> de {to.name} ya {check.conflicts.length === 1 ? "existe" : "existen"}:
                </p>
                <ul className="max-h-[160px] overflow-y-auto rounded-lg border border-line px-3.5 py-2 font-mono text-[13px]">
                  {check.conflicts.map((n) => (
                    <li key={n} className="truncate py-0.5">
                      {n}
                    </li>
                  ))}
                </ul>
                <div role="radiogroup" className="flex flex-col gap-2">
                  {(
                    [
                      ["replace", "Reemplazar", "Lo que hay en el destino se borra cuando la copia termina."],
                      ["keep", "Conservar ambos", "Lo transferido entra como “nombre (2)”."],
                      ["skip", "Omitir", "Solo se transfiere lo que no choca."],
                    ] as [Conflict, string, string][]
                  ).map(([id, label, hint]) => (
                    <button
                      key={id}
                      type="button"
                      role="radio"
                      aria-checked={conflict === id}
                      onClick={() => setConflict(id)}
                      className={`flex items-start gap-3 rounded-lg border px-3.5 py-2.5 text-left transition-colors ${conflict === id ? "border-[#3987e5] bg-[#3987e5]/[0.06]" : "border-line hover:border-line-strong"}`}
                    >
                      <span className={`mt-0.5 grid size-4 shrink-0 place-items-center rounded-full border ${conflict === id ? "border-[#3987e5]" : "border-[#4a4a47]"}`}>{conflict === id && <span className="size-2 rounded-full bg-[#3987e5]" />}</span>
                      <span>
                        <span className={`block text-[13px] font-medium ${id === "replace" ? "text-danger" : ""}`}>{label}</span>
                        <span className="block text-xs text-subtle">{hint}</span>
                      </span>
                    </button>
                  ))}
                </div>
              </>
            )}
          </Modal.Body>
          <Modal.Footer>
            {phase === "conflicts" ? (
              <>
                <Button variant="secondary" onPress={() => setPhase("pick")}>
                  Volver
                </Button>
                <Button variant={conflict === "replace" ? "danger" : "primary"} onPress={() => void start(conflict)}>
                  <IconSend />
                  {conflict === "replace" ? "Reemplazar y transferir" : "Transferir"}
                </Button>
              </>
            ) : (
              <>
                <Button variant="secondary" isDisabled={busy} onPress={onClose}>
                  Cancelar
                </Button>
                {to && (
                  <Button isDisabled={!list || (move && online)} isPending={busy} onPress={() => void leave()}>
                    {({ isPending }) => (
                      <>
                        {isPending ? <Spinner color="current" size="sm" /> : <IconSend />}
                        {phase === "running" ? (move ? "Moviendo" : "Copiando") : phase === "checking" ? "Revisando" : `Dejar en /${path}`}
                      </>
                    )}
                  </Button>
                )}
              </>
            )}
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
