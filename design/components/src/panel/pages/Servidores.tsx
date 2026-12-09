import { AlertDialog, Button, Dropdown, Input, Label, Modal, Spinner, TextField, toast } from "@heroui/react";
import { IconArrowRight, IconDots, IconPlayerPlay, IconPlayerStop, IconPlus, IconRefresh, IconSitemap, IconTerminal2, IconTrash } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useRef, useState } from "react";
import { EASE } from "../../ui";
import { Dot, Page, PageHeader, Panel, STATE, ServerMark, StatusText, Toggle, stagger } from "../common";
import { navigate } from "../router";
import { canOn, hasGlobal, useAccess } from "../team";
import { MACHINE, assignedRam, destroyServer, fmtGB, freeRam, getServer, getServers, power, removeServer, serverColor, serverPath, useServers, type PowerAction, type ServerInfo } from "../servers";
import { ApiError, messageOf } from "../api";
import { hasTwofa, useMe } from "../auth";
import { CodeField } from "./Cuenta";
import { isProxy } from "../network";

/* ---------- Encendido ---------- */

const DONE: Record<PowerAction, string> = { start: "Encendiendo", stop: "Apagando", restart: "Reiniciando", kill: "Forzando el apagado de" };

/** Enciende, apaga o reinicia en la máquina. El estado nuevo llega con la lectura periódica. */
function usePower() {
  return (s: ServerInfo, action: PowerAction) => {
    if (s.control === "observe") {
      toast.danger(`${s.name} solo se observa`, { description: "Se enciende y apaga fuera de UltraConsole." });
      return;
    }
    power(s.id, action)
      .then(() => toast(`${DONE[action]} ${s.name}`))
      .catch((e) => toast.danger(`No se pudo con ${s.name}`, { description: messageOf(e) }));
  };
}

/* ---------- Máquina ---------- */

function Machine() {
  const servers = useServers();
  const used = assignedRam(servers);
  const free = freeRam(servers);
  const total = MACHINE.ramGB;
  const disk = MACHINE.diskGB - MACHINE.freeDiskGB;
  const cpu = servers.reduce((a, s) => a + (s.state === "online" ? s.cpu : 0), 0) / MACHINE.cores;

  const segs = [
    ...servers.map((s) => ({ id: s.id, label: s.name, gb: s.ram, color: serverColor(s.id) })),
    { id: "__sys", label: "Sistema", gb: MACHINE.reservedGB, color: "#3a3a3a" },
  ];

  return (
    <motion.div variants={stagger.item}>
      <Panel title="Máquina">
        <div className="grid gap-8 md:grid-cols-[minmax(0,2fr)_minmax(0,1fr)_minmax(0,1fr)]">
          <div>
            <div className="flex items-baseline justify-between text-[13px]">
              <span className="text-muted">Memoria asignada</span>
              <span>
                <span className="num font-medium">{used + MACHINE.reservedGB}</span>
                <span className="text-subtle"> / {total} GB</span>
              </span>
            </div>
            <div className="mt-2.5 flex h-2.5 gap-0.5 overflow-hidden rounded-full bg-[#161616]" role="img" aria-label={`${fmtGB(used)} GB asignados a servidores, ${fmtGB(free)} GB libres`}>
              <AnimatePresence initial={false}>
                {segs.map((g) => (
                  <motion.span
                    key={g.id}
                    layout
                    initial={{ flexGrow: 0, opacity: 0 }}
                    animate={{ flexGrow: g.gb, opacity: 1 }}
                    exit={{ flexGrow: 0, opacity: 0 }}
                    transition={{ duration: 0.4, ease: EASE }}
                    className="h-full basis-0"
                    style={{ background: g.color }}
                  />
                ))}
                <motion.span key="__free" layout animate={{ flexGrow: free }} transition={{ duration: 0.4, ease: EASE }} className="h-full basis-0" />
              </AnimatePresence>
            </div>
            <div className="mt-3 flex flex-wrap gap-x-4 gap-y-1.5 text-xs text-muted">
              {segs.map((g) => (
                <span key={g.id} className="flex items-center gap-1.5">
                  <span className="size-2 rounded-[2px]" style={{ background: g.color }} />
                  {g.label} <span className="num text-subtle">{g.gb} GB</span>
                </span>
              ))}
              <span className="flex items-center gap-1.5">
                <span className="size-2 rounded-[2px] border border-line-strong" />
                Libre <span className="num text-subtle">{fmtGB(free)} GB</span>
              </span>
            </div>
          </div>
          <Meter label="Disco" value={disk} max={MACHINE.diskGB} unit="GB" sub={`${MACHINE.freeDiskGB} GB libres`} />
          <Meter label="CPU" value={Math.round(cpu)} max={100} unit="%" sub={`${MACHINE.cores} núcleos · ${MACHINE.os}`} />
        </div>
      </Panel>
    </motion.div>
  );
}

function Meter({ label, value, max, unit, sub }: { label: string; value: number; max: number; unit: string; sub: string }) {
  const pct = Math.min(100, (value / max) * 100);
  return (
    <div>
      <div className="flex items-baseline justify-between text-[13px]">
        <span className="text-muted">{label}</span>
        <span>
          <span className="num font-medium">{value}</span>
          <span className="text-subtle">{unit === "%" ? " %" : ` / ${max} ${unit}`}</span>
        </span>
      </div>
      <div className="mt-2.5 h-2.5 overflow-hidden rounded-full bg-[#161616]">
        <motion.div className="h-full rounded-full bg-[#8a8984]" animate={{ width: `${pct}%` }} transition={{ duration: 0.5, ease: EASE }} />
      </div>
      <p className="mt-3 text-xs text-subtle">{sub}</p>
    </div>
  );
}

/* ---------- Lista ---------- */

function Row({ s, onStop, onRemove, nested }: { s: ServerInfo; onStop: () => void; onRemove: () => void; nested?: boolean }) {
  const power = usePower();
  const busy = !!STATE[s.state].busy;
  const open = (section = "/") => navigate(serverPath(s.id, section));
  const access = useAccess();
  const can = (p: string) => canOn(access, s.id, p);
  const proxy = s.behind ? getServer(s.behind) : undefined;
  // Redes a las que se puede sumar: proxies que el usuario puede editar y donde todavía no está.
  const nets =
    isProxy(s) || s.control === "observe" || s.status !== "ready"
      ? []
      : getServers().filter((p) => isProxy(p) && p.net && canOn(access, p.id, "red.edit") && !p.net.backends.some((b) => b.serverId === s.id) && (!p.node || p.node.online));
  return (
    <motion.li
      layout
      initial={{ opacity: 0, y: 6 }}
      animate={{ opacity: 1, y: 0 }}
      exit={{ opacity: 0, height: 0, transition: { duration: 0.25, ease: EASE } }}
      transition={{ duration: 0.3, ease: EASE }}
      className="overflow-hidden border-b border-line last:border-b-0"
    >
      <div className="grid grid-cols-[minmax(0,1fr)_104px_84px_112px_148px] items-center gap-4 px-5 py-3.5">
        <button onClick={() => open()} className={`group flex min-w-0 items-center gap-3 text-left ${nested ? "relative pl-7" : ""}`}>
          {nested && <span aria-hidden="true" className="absolute top-1/2 left-[11px] h-px w-3 bg-line-strong" />}
          <ServerMark s={s} size={nested ? 28 : 34} />
          <span className="min-w-0">
            <span className="flex items-center gap-2 truncate text-[14px] font-medium group-hover:text-accent-text">
              {s.name}
              {isProxy(s) && <span className="text-xs font-normal text-subtle">proxy</span>}
            </span>
            <span className="block truncate text-xs text-subtle">
              {s.sw} {s.v} · <span className="font-mono">{s.behind && s.bind === "local" ? "127.0.0.1" : ""}:{s.port}</span> · {fmtGB(s.ram)} GB
              {isProxy(s) && ` · ${s.net?.backends.length ?? 0} detrás`}
              {proxy && !nested && ` · en la red de ${proxy.name}`}
              {s.node && <span className={s.node.online ? "" : "text-warning"}>{` · ${s.node.name}${s.node.online ? "" : " sin conexión"}`}</span>}
            </span>
          </span>
        </button>
        <span className="text-[13px]">
          {s.status === "installing" ? (
            s.job ? (
              <button onClick={() => navigate(`/nuevo?job=${encodeURIComponent(s.job!)}`)} className="flex items-center gap-1.5 text-accent-text hover:underline">
                <Spinner size="sm" className="size-3" /> Instalando
              </button>
            ) : (
              <span className="flex items-center gap-1.5 text-muted">
                <Spinner size="sm" className="size-3" /> Instalando
              </span>
            )
          ) : s.status === "failed" ? (
            <span className="text-danger" title={s.error}>
              Falló la instalación
            </span>
          ) : s.control === "observe" ? (
            <span className="flex flex-col leading-tight">
              <StatusText state={s.state} />
              <span className="text-xs text-subtle">solo se observa</span>
            </span>
          ) : (
            <StatusText state={s.state} />
          )}
        </span>
        <span className="num text-[13px] text-muted">
          {s.state === "online" ? (
            <>
              <span className="text-foreground">{s.players}</span> / {isProxy(s) ? s.net?.showMax : s.maxPlayers}
            </>
          ) : (
            <span className="text-subtle">—</span>
          )}
        </span>
        <span className="truncate text-[13px]">
          {s.issues > 0 ? (
            <button onClick={() => open("/salud")} className="text-warning hover:underline">
              {s.issues} {s.issues === 1 ? "problema" : "problemas"}
            </button>
          ) : (
            <span className="text-subtle">Sin problemas</span>
          )}
        </span>
        <div className="flex items-center justify-end gap-1.5">
          {s.status !== "ready" || s.control === "observe" || !can("resumen.power") ? null : s.state === "offline" || s.state === "starting" ? (
            <Button size="sm" variant="secondary" isPending={s.state === "starting"} onPress={() => power(s, "start")}>
              {({ isPending }) => (
                <>
                  {isPending ? <Spinner color="current" size="sm" /> : <IconPlayerPlay />}
                  {isPending ? "Iniciando" : "Iniciar"}
                </>
              )}
            </Button>
          ) : (
            <Button size="sm" variant="secondary" isDisabled={busy} isPending={s.state === "stopping"} onPress={onStop}>
              {({ isPending }) => (
                <>
                  {isPending ? <Spinner color="current" size="sm" /> : <IconPlayerStop />}
                  {isPending ? "Deteniendo" : "Detener"}
                </>
              )}
            </Button>
          )}
          <Dropdown>
            <Dropdown.Trigger aria-label={`Más acciones de ${s.name}`} className="grid size-8 place-items-center rounded-md text-muted transition-colors hover:bg-[#161616] hover:text-foreground">
              <IconDots className="size-4" />
            </Dropdown.Trigger>
            <Dropdown.Popover placement="bottom end" className="min-w-52">
              <Dropdown.Menu
                disabledKeys={busy || s.state !== "online" ? ["restart"] : []}
                onAction={(k) => {
                  if (k === "open") open();
                  if (k === "console") open("/consola");
                  if (k === "restart") power(s, "restart");
                  if (k === "remove") onRemove();
                  if (k === "net" && proxy) navigate(serverPath(proxy.id, "/red"));
                  if (String(k).startsWith("join:")) navigate(`${serverPath(String(k).slice(5), "/red")}?agregar=${encodeURIComponent(s.id)}`);
                }}
              >
                <Dropdown.Item id="open" textValue="Abrir">
                  <IconArrowRight className="size-4 text-muted" />
                  <Label>Abrir</Label>
                </Dropdown.Item>
                {can("consola.view") ? (
                  <Dropdown.Item id="console" textValue="Consola">
                    <IconTerminal2 className="size-4 text-muted" />
                    <Label>Consola</Label>
                  </Dropdown.Item>
                ) : null}
                {can("resumen.power") && s.control !== "observe" ? (
                  <Dropdown.Item id="restart" textValue="Reiniciar">
                    <IconRefresh className="size-4 text-muted" />
                    <Label>Reiniciar</Label>
                  </Dropdown.Item>
                ) : null}
                {proxy && canOn(access, proxy.id, "red.view") ? (
                  <Dropdown.Item id="net" textValue={`Red de ${proxy.name}`}>
                    <IconSitemap className="size-4 text-muted" />
                    <Label>Red de {proxy.name}</Label>
                  </Dropdown.Item>
                ) : null}
                {nets.map((p) => (
                  <Dropdown.Item key={p.id} id={`join:${p.id}`} textValue={`Agregar a la red de ${p.name}`}>
                    <IconPlus className="size-4 text-muted" />
                    <Label>Agregar a la red de {p.name}</Label>
                  </Dropdown.Item>
                ))}
                {hasGlobal(access, "servers.remove") ? (
                  <Dropdown.Item id="remove" textValue="Quitar del panel" variant="danger">
                    <IconTrash className="size-4 text-danger" />
                    <Label>Quitar del panel</Label>
                  </Dropdown.Item>
                ) : null}
              </Dropdown.Menu>
            </Dropdown.Popover>
          </Dropdown>
        </div>
      </div>
    </motion.li>
  );
}

function StopDialog({ s, onClose }: { s: ServerInfo | null; onClose: () => void }) {
  const power = usePower();
  const last = useRef(s);
  if (s) last.current = s;
  const x = last.current;
  return (
    <AlertDialog.Backdrop isOpen={!!s} onOpenChange={(v) => !v && onClose()}>
      <AlertDialog.Container>
        <AlertDialog.Dialog className="sm:max-w-[420px]">
          <AlertDialog.Header>
            <AlertDialog.Icon status="warning" />
            <AlertDialog.Heading>¿Detener {x?.name}?</AlertDialog.Heading>
          </AlertDialog.Header>
          <AlertDialog.Body>
            <p className="text-sm text-muted">
              {x && isProxy(x) ? (
                <>
                  Hay <span className="num text-foreground">{x.players}</span> {x.players === 1 ? "jugador" : "jugadores"} en la red. Se les desconecta de todos los servidores y nadie puede entrar hasta encenderlo.
                </>
              ) : x && x.players > 0 ? (
                <>
                  Hay <span className="num text-foreground">{x.players}</span> {x.players === 1 ? "jugador conectado" : "jugadores conectados"}.{" "}
                  {x.behind && getServer(x.behind)?.state === "online" ? `${getServer(x.behind)!.name} los pasa a otro servidor de la red si hay uno encendido.` : "Se guardará el mundo y se les desconectará."}
                </>
              ) : (
                "No hay nadie conectado. Se guardará el mundo antes de apagarlo."
              )}
            </p>
          </AlertDialog.Body>
          <AlertDialog.Footer>
            <Button slot="close" variant="secondary">
              Cancelar
            </Button>
            <Button slot="close" variant="danger" onPress={() => x && power(x, "stop")}>
              {x && isProxy(x) ? "Detener proxy" : "Detener servidor"}
            </Button>
          </AlertDialog.Footer>
        </AlertDialog.Dialog>
      </AlertDialog.Container>
    </AlertDialog.Backdrop>
  );
}

export function RemoveModal({ s, onClose, onRemoved }: { s: ServerInfo | null; onClose: () => void; onRemoved?: () => void }) {
  const [typed, setTyped] = useState("");
  const [phase, setPhase] = useState<"idle" | "stopping" | "removing">("idle");
  // Borrar también la carpeta: no se puede deshacer, se confirma con 2FA o contraseña.
  const [wipe, setWipe] = useState(false);
  const [code, setCode] = useState("");
  const [pw, setPw] = useState("");
  const [err, setErr] = useState("");
  const twofa = hasTwofa(useMe());
  const last = useRef(s);
  if (s) last.current = s;
  const x = last.current;
  const match = !!x && typed === x.name && (!wipe || (twofa ? code.length === 6 : pw.length > 0));
  const running = !!x && x.state !== "offline";

  const close = () => {
    if (phase !== "idle") return;
    setTyped("");
    setWipe(false);
    setCode("");
    setPw("");
    setErr("");
    onClose();
  };

  const confirm = async () => {
    if (!x) return;
    setPhase(running ? "stopping" : "removing");
    try {
      if (wipe) {
        await destroyServer(x.id, twofa ? { code } : { password: pw });
        toast(`${x.name} se borró`, { description: `Se eliminó la carpeta ${x.dir}` });
      } else {
        // El backend detiene el servicio, lo quita y deja la carpeta como está.
        await removeServer(x.id, false);
        toast(`${x.name} se quitó del panel`, { description: `Los archivos siguen en ${x.dir}` });
      }
      setPhase("idle");
      setTyped("");
      setWipe(false);
      setCode("");
      setPw("");
      onClose();
      onRemoved?.();
      return;
    } catch (e) {
      if (wipe && e instanceof ApiError && (e.status === 401 || e.status === 403 || e.code.includes("code") || e.code.includes("password"))) setErr(e.message);
      else toast.danger(`No se pudo ${wipe ? "borrar" : "quitar"} ${x.name}`, { description: messageOf(e) });
    } finally {
      setPhase("idle");
    }
  };

  return (
    <Modal.Backdrop isOpen={!!s} onOpenChange={(v) => !v && close()} isDismissable={phase === "idle"}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-[460px]">
          <Modal.Header>
            <Modal.Heading>{wipe ? `Borrar ${x?.name}` : `Quitar ${x?.name} del panel`}</Modal.Heading>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-4">
            <ul className="flex flex-col gap-2 text-[13px] leading-relaxed text-muted">
              {running && <li>Se detiene el servidor y se desconecta a quien esté jugando.</li>}
              {wipe ? (
                <li className="text-danger">
                  Se borra la carpeta <span className="font-mono">{x?.dir}</span> con mundos, plugins y configuración. No se puede deshacer.
                </li>
              ) : (
                <li>
                  La carpeta <span className="font-mono text-foreground">{x?.dir}</span> se queda en el disco, con mundos, plugins y respaldos.
                </li>
              )}
              <li>Se quita su servicio de la máquina: deja de encenderse solo.</li>
              <li>Su puerto y sus {fmtGB(x?.ram ?? 0)} GB de memoria quedan libres para otro servidor.</li>
              {x && isProxy(x) && (x.net?.backends.filter((b) => b.serverId).length ?? 0) > 0 && (
                <li className="text-warning">
                  {x.net!.backends.filter((b) => b.serverId).map((b) => getServer(b.serverId!)?.name).join(", ")} vuelven a ser independientes: escuchan en todas las interfaces y verifican cuentas.
                </li>
              )}
              {x?.behind && <li>Sale de la red de {getServer(x.behind)?.name}.</li>}
            </ul>
            <Toggle on={wipe} onChange={(v) => (setWipe(v), setErr(""))} disabled={phase !== "idle"} label="Borrar también los archivos">
              <span className="text-[13px]">Borrar también los archivos</span>
            </Toggle>
            {wipe && (
              <div className="flex flex-col gap-2">
                {twofa ? (
                  <>
                    <p className="text-[13px] text-muted">Código de tu app de autenticación</p>
                    <CodeField value={code} onChange={(v) => (setCode(v), setErr(""))} invalid={!!err} disabled={phase !== "idle"} />
                  </>
                ) : (
                  <TextField value={pw} onChange={(v) => (setPw(v), setErr(""))} type="password" isDisabled={phase !== "idle"}>
                    <Label>Tu contraseña</Label>
                    <Input autoComplete="current-password" />
                  </TextField>
                )}
                {err && <p className="text-xs text-danger">{err}</p>}
              </div>
            )}
            <TextField value={typed} onChange={setTyped} autoFocus isDisabled={phase !== "idle"}>
              <Label>
                Escribe <span className="font-mono text-foreground select-all">{x?.name}</span> para confirmar
              </Label>
              <Input className="font-mono" autoComplete="off" spellCheck={false} />
            </TextField>
            <p className={`-mt-2 h-4 text-xs transition-opacity ${typed && !match && phase === "idle" ? "text-danger opacity-100" : "opacity-0"}`}>
              {x && typed && x.name.toLowerCase() === typed.toLowerCase() ? "Respeta mayúsculas y minúsculas." : "No coincide con el nombre."}
            </p>
          </Modal.Body>
          <Modal.Footer>
            <Button variant="secondary" isDisabled={phase !== "idle"} onPress={close}>
              Cancelar
            </Button>
            <Button variant="danger" isDisabled={!match} isPending={phase !== "idle"} onPress={() => void confirm()}>
              {({ isPending }) => (
                <>
                  {isPending ? <Spinner color="current" size="sm" /> : <IconTrash />}
                  {phase === "stopping" ? "Deteniendo" : phase === "removing" ? (wipe ? "Borrando" : "Quitando") : wipe ? (running ? "Detener y borrar" : "Borrar para siempre") : running ? "Detener y quitar" : "Quitar del panel"}
                </>
              )}
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

export function Servidores() {
  const servers = useServers();
  const canCreate = hasGlobal(useAccess(), "servers.create");
  const [stopping, setStopping] = useState<ServerInfo | null>(null);
  const [removing, setRemoving] = useState<ServerInfo | null>(null);
  const online = servers.filter((s) => s.state === "online");
  // Quien está en una red cuenta en su servidor; el proxy no suma jugadores aparte.
  const players = online.filter((s) => !isProxy(s)).reduce((a, s) => a + s.players, 0);
  // Cada proxy con sus servidores debajo; luego los independientes.
  const ordered = [
    ...servers.filter((p) => isProxy(p)).flatMap((p) => [{ s: p, nested: false }, ...servers.filter((x) => x.behind === p.id).map((x) => ({ s: x, nested: true }))]),
    ...servers.filter((x) => !isProxy(x) && !(x.behind && servers.some((p) => p.id === x.behind))).map((x) => ({ s: x, nested: false })),
  ];
  const noRam = freeRam(servers) < 1;

  return (
    <Page>
      <PageHeader
        title="Servidores"
        meta={
          <>
            <span>
              <span className="num text-foreground">{online.length}</span> de {servers.length} en línea
            </span>
            <Dot />
            <span>
              <span className="num text-foreground">{players}</span> {players === 1 ? "jugador" : "jugadores"}
            </span>
          </>
        }
      >
        {canCreate && (
          <Button size="sm" variant="primary" onPress={() => navigate("/nuevo")}>
            <IconPlus /> Nuevo servidor
          </Button>
        )}
      </PageHeader>

      <Machine />

      <motion.div variants={stagger.item}>
        <Panel bodyClass="p-0">
          <div className="grid grid-cols-[minmax(0,1fr)_104px_84px_112px_148px] gap-4 border-b border-line px-5 py-2.5 text-xs text-subtle">
            <span>Servidor</span>
            <span>Estado</span>
            <span>Jugadores</span>
            <span>Salud</span>
            <span />
          </div>
          <ul>
            <AnimatePresence initial={false}>
              {ordered.map(({ s, nested }) => (
                <Row key={s.id} s={s} nested={nested} onStop={() => setStopping(s)} onRemove={() => setRemoving(s)} />
              ))}
            </AnimatePresence>
          </ul>
          {canCreate && (
          <button
            onClick={() => navigate("/nuevo")}
            className="flex w-full items-center gap-3 border-t border-line px-5 py-3.5 text-left text-[13px] text-muted transition-colors hover:bg-[#141414] hover:text-foreground"
          >
            <span className="grid size-[34px] place-items-center rounded-md border border-dashed border-line-strong">
              <IconPlus className="size-4" />
            </span>
            <span>
              Crear o conectar otro servidor
              <span className="block text-xs text-subtle">{noRam ? "No queda memoria libre: tendrás que quitarle a otro servidor." : `Quedan ${freeRam(servers)} GB libres`}</span>
            </span>
          </button>
          )}
        </Panel>
      </motion.div>

      <StopDialog s={stopping} onClose={() => setStopping(null)} />
      <RemoveModal s={removing} onClose={() => setRemoving(null)} />
    </Page>
  );
}
