import { AlertDialog, Button, Dropdown, Input, Label, Modal, Spinner, TextField, toast } from "@heroui/react";
import { IconCopy, IconDots, IconDownload, IconPencil, IconPlus, IconUnlink } from "@tabler/icons-react";
import { motion } from "motion/react";
import { useCallback, useEffect, useRef, useState } from "react";
import { api, messageOf } from "../api";
import { Page, PageHeader, Panel, stagger } from "../common";
import { refreshServers } from "../servers";
import { hasGlobal, useAccess } from "../team";
import { type Commands, InstallSteps } from "./Actualizaciones";

export type NodeInfo = {
  hostname: string;
  os: string;
  arch: string;
  version: string;
  build?: number;
  ip: string;
  cores: number;
  ramGB: number;
  diskGB: number;
  freeDiskGB: number;
};
export type MachineNode = {
  id: string;
  name: string;
  online: boolean;
  since?: number;
  lastSeen?: number;
  createdAt: number;
  by: string;
  servers: number;
  info: NodeInfo;
  fingerprint: string;
};
type Invite = { id: string; name: string; expires: number; by: string };
type Release = { info: { version: string; build: number }; commands: Record<string, Commands | null> };
type NodesView = { nodes: MachineNode[]; invites: Invite[]; arch: string; update?: Release | null };

/** La versión publicada es más nueva que la del agente de esa máquina. */
function behind(n: MachineNode, u?: Release | null) {
  if (!u || !n.info.version) return false;
  const a = u.info.version.split(".").map(Number);
  const b = n.info.version.split(".").map(Number);
  for (let i = 0; i < 3; i++) if ((a[i] ?? 0) !== (b[i] ?? 0)) return (a[i] ?? 0) > (b[i] ?? 0);
  return u.info.build > (n.info.build ?? 0);
}

const fmtVer = (v: string, b?: number) => (b ? v : `${v} (desarrollo)`);

export const fetchNodes = () => api.get<NodesView>("/api/nodes");

function ago(ms?: number) {
  if (!ms) return "nunca";
  const s = Math.max(0, (Date.now() - ms) / 1000);
  if (s < 60) return "hace un momento";
  if (s < 3600) return `hace ${Math.round(s / 60)} min`;
  if (s < 86400) return `hace ${Math.round(s / 3600)} h`;
  return `hace ${Math.round(s / 86400)} d`;
}

const gb = (n: number) => (n >= 10 ? Math.round(n) : Math.round(n * 10) / 10);

function installCommand(origin: string, token: string) {
  const o = origin.replace(/\/+$/, "");
  return `curl -fsSL "${o}/api/nodes/binary?t=${token}&arch=$(uname -m)" -o ultraconsole && chmod +x ultraconsole && sudo ./ultraconsole install --agent --panel ${o} --token ${token}`;
}

function CopyBlock({ text, label }: { text: string; label: string }) {
  return (
    <div className="group relative rounded-lg border border-line bg-[#0f0f0f]">
      <pre className="max-h-40 overflow-auto px-3.5 py-3 pr-11 font-mono text-[12px] leading-relaxed break-all whitespace-pre-wrap text-foreground">{text}</pre>
      <button
        aria-label={`Copiar ${label}`}
        onClick={() => (navigator.clipboard?.writeText(text), toast.success(`${label[0].toUpperCase()}${label.slice(1)} copiado`))}
        className="absolute top-2 right-2 rounded-md p-1.5 text-subtle transition-colors hover:bg-[#1c1c1c] hover:text-foreground"
      >
        <IconCopy className="size-4" />
      </button>
    </div>
  );
}

/** Agregar máquina: se le pone nombre, se genera el código y se espera a que el agente se conecte. */
export function AddModal({ open, onClose, onChanged, known }: { open: boolean; onClose: () => void; onChanged: () => void; known: string[] }) {
  const [name, setName] = useState("");
  const [origin, setOrigin] = useState(location.origin);
  const [phase, setPhase] = useState<"form" | "creating" | "waiting" | "joined">("form");
  const [token, setToken] = useState("");
  const [joined, setJoined] = useState<MachineNode | null>(null);
  const [err, setErr] = useState("");
  const before = useRef<string[]>([]);

  useEffect(() => {
    if (!open) return;
    setName("");
    setPhase("form");
    setToken("");
    setJoined(null);
    setErr("");
  }, [open]);

  // Mientras se espera, se pregunta cada 3 s si apareció una máquina nueva conectada.
  useEffect(() => {
    if (phase !== "waiting") return;
    const t = setInterval(() => {
      fetchNodes()
        .then((v) => {
          const n = v.nodes.find((x) => !before.current.includes(x.id) && x.online);
          if (n) {
            setJoined(n);
            setPhase("joined");
            onChanged();
            void refreshServers();
          }
        })
        .catch(() => {});
    }, 3000);
    return () => clearInterval(t);
  }, [phase, onChanged]);

  const create = async () => {
    setPhase("creating");
    setErr("");
    try {
      before.current = known;
      const r = await api.post<{ token: string }>("/api/nodes/invites", { name: name.trim() });
      setToken(r.token);
      setPhase("waiting");
      onChanged();
    } catch (e) {
      setErr(messageOf(e));
      setPhase("form");
    }
  };

  const valid = name.trim().length > 0 && name.trim().length <= 40 && /^https?:\/\/[^\s/]+/.test(origin.trim());

  return (
    <Modal.Backdrop isOpen={open} onOpenChange={(v) => !v && onClose()}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-[600px]">
          <Modal.Header>
            <Modal.Heading>{phase === "joined" ? `${joined?.name} está conectada` : "Agregar máquina"}</Modal.Heading>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-4">
            {(phase === "form" || phase === "creating") && (
              <>
                <TextField value={name} onChange={setName} autoFocus isDisabled={phase === "creating"}>
                  <Label>Nombre</Label>
                  <Input placeholder="VPS Frankfurt" maxLength={40} />
                </TextField>
                <TextField value={origin} onChange={setOrigin} isDisabled={phase === "creating"}>
                  <Label>Dirección del panel vista desde esa máquina</Label>
                  <Input className="font-mono" spellCheck={false} />
                </TextField>
                <p className="-mt-2 text-xs text-subtle">El agente abre la conexión hacia esta dirección: en la otra máquina no se abre ningún puerto.</p>
                {err && <p className="text-[13px] text-danger">{err}</p>}
              </>
            )}
            {phase === "waiting" && (
              <>
                <p className="text-[13px] leading-relaxed text-muted">
                  En la otra máquina (Linux con systemd), como root:
                </p>
                <CopyBlock text={installCommand(origin.trim(), token)} label="comando" />
                <p className="text-[13px] leading-relaxed text-muted">Si prefieres el instalador con preguntas, usa este código. Sirve una vez y vence en una hora.</p>
                <CopyBlock text={token} label="código" />
                <p className="flex items-center gap-2 text-[13px] text-muted">
                  <Spinner size="sm" color="current" /> Esperando a que se conecte
                </p>
              </>
            )}
            {phase === "joined" && joined && (
              <div className="flex flex-col gap-1 text-[13px] text-muted">
                <p>
                  {joined.info.os || "Linux"} · {joined.info.ip}
                </p>
                <p>
                  {joined.info.cores} núcleos · {gb(joined.info.ramGB)} GB de RAM · {gb(joined.info.freeDiskGB)} GB libres
                </p>
                <p className="pt-2">Al crear o conectar un servidor ya puedes elegir esta máquina.</p>
              </div>
            )}
          </Modal.Body>
          <Modal.Footer>
            {phase === "form" || phase === "creating" ? (
              <>
                <Button variant="secondary" onPress={onClose}>
                  Cancelar
                </Button>
                <Button isDisabled={!valid} isPending={phase === "creating"} onPress={() => void create()}>
                  {({ isPending }) => (isPending ? <><Spinner color="current" size="sm" /> Generando</> : "Generar código")}
                </Button>
              </>
            ) : (
              <Button variant={phase === "joined" ? "primary" : "secondary"} onPress={onClose}>
                {phase === "joined" ? "Listo" : "Cerrar"}
              </Button>
            )}
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

function UpdateModal({ node, update, onClose }: { node: MachineNode | null; update?: Release | null; onClose: () => void }) {
  const c = node && update ? update.commands[node.info.arch] : null;
  return (
    <Modal.Backdrop isOpen={!!node} onOpenChange={(v) => !v && onClose()}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-[640px]">
          <Modal.Header>
            <Modal.Heading>Actualizar {node?.name}</Modal.Heading>
          </Modal.Header>
          <Modal.Body>
            {node && update && (
              <p className="mb-4 text-[13px] text-muted">
                Tiene {fmtVer(node.info.version, node.info.build)}. Ejecuta esto en esa máquina, con un usuario que tenga sudo, para instalar {fmtVer(update.info.version, update.info.build)}. Sus
                servidores siguen encendidos.
              </p>
            )}
            {c ? <InstallSteps c={c} /> : <p className="text-[13px] text-danger">Esta versión no trae binario para {node?.info.arch || "esa arquitectura"}.</p>}
          </Modal.Body>
          <Modal.Footer>
            <Button variant="secondary" onPress={onClose}>
              Cerrar
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

function RenameModal({ node, onClose, onChanged }: { node: MachineNode | null; onClose: () => void; onChanged: () => void }) {
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => setName(node?.name ?? ""), [node]);
  const save = async () => {
    if (!node) return;
    setBusy(true);
    try {
      await api.patch(`/api/nodes/${node.id}`, { name: name.trim() });
      toast.success("Nombre cambiado");
      onChanged();
      void refreshServers();
      onClose();
    } catch (e) {
      toast.danger("No se pudo cambiar el nombre", { description: messageOf(e) });
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal.Backdrop isOpen={!!node} onOpenChange={(v) => !v && !busy && onClose()}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-[420px]">
          <Modal.Header>
            <Modal.Heading>Renombrar máquina</Modal.Heading>
          </Modal.Header>
          <Modal.Body>
            <TextField value={name} onChange={setName} autoFocus isDisabled={busy}>
              <Label>Nombre</Label>
              <Input maxLength={40} />
            </TextField>
          </Modal.Body>
          <Modal.Footer>
            <Button variant="secondary" isDisabled={busy} onPress={onClose}>
              Cancelar
            </Button>
            <Button isDisabled={!name.trim() || name.trim() === node?.name} isPending={busy} onPress={() => void save()}>
              Guardar
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

function RemoveDialog({ node, onClose, onChanged }: { node: MachineNode | null; onClose: () => void; onChanged: () => void }) {
  const last = useRef(node);
  if (node) last.current = node;
  const x = last.current;
  const [busy, setBusy] = useState(false);
  const remove = async () => {
    if (!x) return;
    setBusy(true);
    try {
      await api.del(`/api/nodes/${x.id}`);
      toast(`${x.name} se desvinculó`, { description: "Sus servidores siguen encendidos allá." });
      onChanged();
      void refreshServers();
      onClose();
    } catch (e) {
      toast.danger(`No se pudo desvincular ${x.name}`, { description: messageOf(e) });
    } finally {
      setBusy(false);
    }
  };
  return (
    <AlertDialog.Backdrop isOpen={!!node} onOpenChange={(v) => !v && !busy && onClose()}>
      <AlertDialog.Container>
        <AlertDialog.Dialog className="sm:max-w-[440px]">
          <AlertDialog.Header>
            <AlertDialog.Icon status="danger" />
            <AlertDialog.Heading>¿Desvincular {x?.name}?</AlertDialog.Heading>
          </AlertDialog.Header>
          <AlertDialog.Body>
            <ul className="flex flex-col gap-2 text-[13px] leading-relaxed text-muted">
              <li>Se corta la conexión y la clave de esa máquina deja de valer.</li>
              <li>
                {x?.servers ? `Sus ${x.servers} ${x.servers === 1 ? "servidor sigue" : "servidores siguen"}` : "Lo que tenga sigue"} funcionando allá, con sus archivos y respaldos, pero dejan de verse aquí.
              </li>
              <li>Para volver a administrarla, genera un código nuevo y reinstala el agente.</li>
            </ul>
          </AlertDialog.Body>
          <AlertDialog.Footer>
            <Button variant="secondary" isDisabled={busy} onPress={onClose}>
              Cancelar
            </Button>
            <Button variant="danger" isPending={busy} onPress={() => void remove()}>
              {({ isPending }) => (
                <>
                  {isPending ? <Spinner color="current" size="sm" /> : <IconUnlink />}
                  Desvincular
                </>
              )}
            </Button>
          </AlertDialog.Footer>
        </AlertDialog.Dialog>
      </AlertDialog.Container>
    </AlertDialog.Backdrop>
  );
}

export function Maquinas() {
  const access = useAccess();
  const canRemove = hasGlobal(access, "servers.remove");
  const [v, setV] = useState<NodesView | null>(null);
  const [err, setErr] = useState("");
  const [adding, setAdding] = useState(false);
  const [renaming, setRenaming] = useState<MachineNode | null>(null);
  const [updating, setUpdating] = useState<MachineNode | null>(null);
  const [removing, setRemoving] = useState<MachineNode | null>(null);
  const [canceling, setCanceling] = useState("");

  const load = useCallback(() => {
    fetchNodes()
      .then((r) => (setV(r), setErr("")))
      .catch((e) => setErr(messageOf(e)));
  }, []);
  useEffect(() => {
    load();
    const t = setInterval(load, 10000);
    return () => clearInterval(t);
  }, [load]);

  const cancel = async (i: Invite) => {
    setCanceling(i.id);
    try {
      await api.del(`/api/nodes/invites/${i.id}`);
      toast(`Código de ${i.name} cancelado`);
      load();
    } catch (e) {
      toast.danger("No se pudo cancelar", { description: messageOf(e) });
    } finally {
      setCanceling("");
    }
  };

  const nodes = v?.nodes ?? [];
  const online = nodes.filter((n) => n.online).length;

  return (
    <Page>
      <PageHeader
        title="Máquinas"
        meta={
          v && (
            <>
              <span>
                <span className="num text-foreground">{online}</span> de {nodes.length} conectadas
              </span>
            </>
          )
        }
      >
        <Button size="sm" onPress={() => setAdding(true)}>
          <IconPlus /> Agregar máquina
        </Button>
      </PageHeader>

      {err && !v && <p className="text-[13px] text-danger">{err}</p>}
      {!v && !err && (
        <div className="flex items-center gap-2 py-10 text-[13px] text-muted">
          <Spinner size="sm" color="current" /> Cargando
        </div>
      )}

      {v && (
        <motion.div variants={stagger.item}>
          <Panel title="Vinculadas" bodyClass="">
            {nodes.length === 0 ? (
              <div className="flex flex-col items-start gap-3 px-5 py-8">
                <p className="text-[13.5px]">Todavía no hay otras máquinas.</p>
                <p className="max-w-lg text-[13px] text-muted">
                  Con el agente, otra VPS se administra desde aquí igual que esta: servidores, proxies, consola, archivos, respaldos y transferencias entre máquinas.
                </p>
                <Button size="sm" variant="secondary" onPress={() => setAdding(true)}>
                  <IconPlus /> Agregar máquina
                </Button>
              </div>
            ) : (
              <ul>
                {nodes.map((n) => (
                  <li key={n.id} className="flex items-center gap-4 border-b border-line px-5 py-3.5 last:border-b-0">
                    <div className="min-w-0 flex-1">
                      <p className="flex items-baseline gap-2.5 text-[13.5px]">
                        <span className="truncate font-medium">{n.name}</span>
                        <span className={`text-xs ${n.online ? "text-success" : "text-subtle"}`}>{n.online ? "Conectada" : `Sin conexión, vista ${ago(n.lastSeen)}`}</span>
                      </p>
                      <p className="mt-0.5 truncate text-xs text-subtle">
                        {[n.info.os, n.info.ip, n.info.arch, n.info.version && `UltraConsole ${fmtVer(n.info.version, n.info.build)}`].filter(Boolean).join(" · ")}
                      </p>
                      {behind(n, v?.update) && (
                        <button className="mt-1 text-xs text-accent hover:underline" onClick={() => setUpdating(n)}>
                          Actualizar a {fmtVer(v!.update!.info.version, v!.update!.info.build)}
                        </button>
                      )}
                    </div>
                    <div className="hidden w-56 shrink-0 text-xs text-muted md:block">
                      {n.info.cores > 0 ? (
                        <>
                          <p>
                            {n.info.cores} núcleos · {gb(n.info.ramGB)} GB RAM
                          </p>
                          <p className="text-subtle">
                            {gb(n.info.freeDiskGB)} de {gb(n.info.diskGB)} GB libres
                          </p>
                        </>
                      ) : (
                        <p className="text-subtle">Sin datos todavía</p>
                      )}
                    </div>
                    <p className="w-28 shrink-0 text-right text-xs text-muted">
                      <span className="num text-foreground">{n.servers}</span> {n.servers === 1 ? "servidor" : "servidores"}
                    </p>
                    <Dropdown>
                      <Dropdown.Trigger aria-label={`Opciones de ${n.name}`} className="rounded-md p-1.5 text-subtle transition-colors hover:bg-[#1c1c1c] hover:text-foreground">
                        <IconDots className="size-4" />
                      </Dropdown.Trigger>
                      <Dropdown.Popover placement="bottom end">
                        <Dropdown.Menu
                          onAction={(k) => {
                            if (k === "rename") setRenaming(n);
                            if (k === "update") setUpdating(n);
                            if (k === "remove") setRemoving(n);
                          }}
                        >
                          {behind(n, v?.update) && (
                            <Dropdown.Item id="update" textValue="Actualizar">
                              <IconDownload className="size-4" />
                              <Label>Actualizar</Label>
                            </Dropdown.Item>
                          )}
                          <Dropdown.Item id="rename" textValue="Renombrar">
                            <IconPencil className="size-4" />
                            <Label>Renombrar</Label>
                          </Dropdown.Item>
                          {canRemove && (
                            <Dropdown.Item id="remove" textValue="Desvincular" variant="danger">
                              <IconUnlink className="size-4" />
                              <Label>Desvincular</Label>
                            </Dropdown.Item>
                          )}
                        </Dropdown.Menu>
                      </Dropdown.Popover>
                    </Dropdown>
                  </li>
                ))}
              </ul>
            )}
          </Panel>
        </motion.div>
      )}

      {v && v.invites.length > 0 && (
        <motion.div variants={stagger.item}>
          <Panel title="Códigos sin usar" bodyClass="">
            <ul>
              {v.invites.map((i) => (
                <li key={i.id} className="flex items-center gap-4 border-b border-line px-5 py-3 last:border-b-0">
                  <div className="min-w-0 flex-1">
                    <p className="truncate text-[13.5px]">{i.name}</p>
                    <p className="text-xs text-subtle">Vence en {Math.max(1, Math.round((i.expires - Date.now()) / 60000))} min</p>
                  </div>
                  <Button size="sm" variant="secondary" isPending={canceling === i.id} onPress={() => void cancel(i)}>
                    Cancelar código
                  </Button>
                </li>
              ))}
            </ul>
          </Panel>
        </motion.div>
      )}

      <AddModal open={adding} onClose={() => setAdding(false)} onChanged={load} known={nodes.map((n) => n.id)} />
      <UpdateModal node={updating} update={v?.update} onClose={() => setUpdating(null)} />
      <RenameModal node={renaming} onClose={() => setRenaming(null)} onChanged={load} />
      <RemoveDialog node={removing} onClose={() => setRemoving(null)} onChanged={load} />
    </Page>
  );
}
