import { AlertDialog, Button, Dropdown, Input, Label, ListBox, Modal, Select, Spinner, TextField, toast } from "@heroui/react";
import { IconAlertTriangle, IconArrowRight, IconCheck, IconCopy, IconDots, IconGripVertical, IconLock, IconNetwork, IconPlugConnected, IconPlus, IconRefresh, IconTrash, IconWorldWww, IconX } from "@tabler/icons-react";
import { AnimatePresence, Reorder, motion } from "motion/react";
import { useEffect, useRef, useState } from "react";
import { EASE } from "../../ui";
import { Dot, Hint, Page, PageHeader, Panel, ServerMark, StatusText, UnderTabs, stagger } from "../common";
import { navigate } from "../router";
import { onlineTargets, useServer } from "../server";
import { MACHINE, getServer, serverPath, useServers, type Backend, type Forwarding, type ProxyNet } from "../servers";
import { nextFreePort } from "../setup/data";
import { Check, Choice, StateIcon } from "../setup/ui";
import { useCan } from "../team";
import {
  FORWARDING,
  PLACE,
  addExternal,
  backendConfig,
  bindLocal,
  candidatesFor,
  exposure,
  forwardingFor,
  forwardingPlan,
  isLoopback,
  joinChanges,
  joinNetwork,
  leaveNetwork,
  otherMachine,
  markPending,
  maskSecret,
  needsRestart,
  clearPending,
  newSecret,
  placeOf,
  setNet,
  signed,
  supportsModern,
  testAddress,
  testReach,
  worstExposure,
} from "../network";

const why = (e: unknown) => (e instanceof Error && e.message ? e.message : "El panel no respondió");

/* ---------- Aplicar cambios al proxy en marcha ---------- */

type Applying = "idle" | "applying" | "ok" | "error";

/**
 * Cómo llega un cambio de la red al proxy encendido.
 * Velocity: se escribe velocity.toml y se manda `velocity reload`; nadie se desconecta.
 * BungeeCord: se escribe config.yml y queda pendiente hasta reiniciar el proxy.
 */
function useNetApply(what: string) {
  const { info, state } = useServer();
  const [status, setStatus] = useState<Applying>("idle");
  const retry = useRef<(() => void) | null>(null);
  const timers = useRef<number[]>([]);
  useEffect(() => () => timers.current.forEach(clearTimeout), []);
  const later = (ms: number, f: () => void) => void timers.current.push(window.setTimeout(f, ms));
  const file = info.sw === "Velocity" ? "velocity.toml" : "config.yml";
  const pending = !!info.net?.pending?.includes(what);

  const apply = async (patch: Partial<ProxyNet>, done: string, onFail?: () => void) => {
    const live = getServer(info.id)!.net!.try;
    setStatus("applying");
    retry.current = null;
    try {
      await setNet(info.id, patch);
    } catch (e) {
      setStatus("error");
      retry.current = () => void apply(patch, done, onFail);
      onFail?.();
      toast.danger(`${what}: no se aplicó`, { description: `${why(e)} · ${file} quedó como estaba` });
      return;
    }
    if (state === "offline") {
      setStatus("idle");
      toast.success(done, { description: `Guardado en ${file} · se aplica al encender ${info.name}` });
      return;
    }
    if (needsRestart(info)) {
      setStatus("idle");
      markPending(info.id, what, live);
      toast.warning(done, { description: `Guardado en config.yml · se aplica al reiniciar ${info.name}` });
      return;
    }
    setStatus("ok");
    toast.success(done, { description: "velocity reload · nadie se desconectó" });
    later(2200, () => setStatus((x) => (x === "ok" ? "idle" : x)));
  };

  const badge = (
    <AnimatePresence mode="wait" initial={false}>
      {status === "applying" ? (
        <motion.span key="a" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }} className="flex items-center gap-1.5 text-xs text-muted">
          <Spinner size="sm" className="size-3.5" /> Recargando
        </motion.span>
      ) : status === "ok" ? (
        <motion.span key="o" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }} className="flex items-center gap-1 text-xs text-success">
          <IconCheck className="size-3.5" /> Aplicado
        </motion.span>
      ) : status === "error" ? (
        <motion.span key="e" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }} className="flex items-center gap-2 text-xs">
          <span className="text-danger">No se aplicó</span>
          {retry.current && (
            <button onClick={() => retry.current?.()} className="text-accent-text hover:underline">
              Reintentar
            </button>
          )}
        </motion.span>
      ) : pending ? (
        <motion.span key="p" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }} className="text-xs text-warning">
          Se aplica al reiniciar
        </motion.span>
      ) : null}
    </AnimatePresence>
  );
  return { apply, busy: status === "applying", badge };
}

/** BungeeCord: cambios escritos que el proxy todavía no usa. */
function PendingRestart() {
  const { info, players, restart, state } = useServer();
  const [ask, setAsk] = useState(false);
  const pend = info.net?.pending ?? [];
  const last = useRef(pend);
  if (pend.length) last.current = pend;
  const n = players.length;
  return (
    <>
      <AnimatePresence initial={false}>
        {pend.length > 0 && (
          <motion.div initial={{ opacity: 0, height: 0 }} animate={{ opacity: 1, height: "auto" }} exit={{ opacity: 0, height: 0 }} transition={{ duration: 0.22, ease: EASE }} className="overflow-hidden">
            <div className="flex items-center gap-3 rounded-lg border border-[#f2b72c]/25 bg-[#f2b72c]/[0.05] px-4 py-2.5 text-[13px]">
              <IconAlertTriangle className="size-4 shrink-0 text-warning" />
              <span className="min-w-0 flex-1">
                <span className="text-warning">Sin aplicar</span>
                <span className="text-muted"> · {pend.join(", ")} · {info.sw} los lee al arrancar</span>
              </span>
              <Button size="sm" variant="secondary" isDisabled={state !== "online"} onPress={() => setAsk(true)}>
                {state === "restarting" ? (
                  <>
                    <Spinner color="current" size="sm" /> Reiniciando
                  </>
                ) : (
                  "Reiniciar ahora"
                )}
              </Button>
            </div>
          </motion.div>
        )}
      </AnimatePresence>
      <AlertDialog.Backdrop isOpen={ask} onOpenChange={setAsk}>
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[440px]">
            <AlertDialog.Header>
              <AlertDialog.Icon status="warning" />
              <AlertDialog.Heading>¿Reiniciar {info.name}?</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="flex flex-col gap-2 text-sm text-muted">
              <p>Se aplica: {last.current.join(", ").toLowerCase()}.</p>
              <p className={n ? "text-warning" : ""}>{n ? `${n} ${n === 1 ? "jugador se desconecta" : "jugadores se desconectan"} unos segundos y ${n === 1 ? "tiene" : "tienen"} que volver a entrar.` : "No hay nadie conectado."}</p>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button variant="secondary" onPress={() => setAsk(false)}>
                Cancelar
              </Button>
              <Button
                variant="primary"
                onPress={() => {
                  restart();
                  clearPending(info.id);
                  setAsk(false);
                }}
              >
                Reiniciar
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </>
  );
}

/* ---------- Servidores de la red ---------- */

function BackendRow({ b, onRemove, onBind }: { b: Backend; onRemove: () => void; onBind: () => void }) {
  const { info, players } = useServer();
  useServers();
  const net = info.net!;
  const s = b.serverId ? getServer(b.serverId) : undefined;
  const e = exposure(b, net, info);
  // En otra máquina (externo o del panel): se prueba la conexión y cuenta el firewall.
  const away = !s || otherMachine(info, s);
  const here = players.filter((p) => p.world === b.name).length;
  const [testing, setTesting] = useState(false);
  const first = net.try[0] === b.name;

  const test = async () => {
    setTesting(true);
    try {
      const r = await testReach(info.id, b.name);
      if (r.ok) toast.success(`${b.name} responde`, { description: `${b.host}:${b.port} · ${r.ms} ms desde ${MACHINE.host}` });
      else toast.danger(`${b.name} no responde`, { description: r.error });
    } catch (e) {
      toast.danger(`No se pudo probar ${b.name}`, { description: why(e) });
    } finally {
      setTesting(false);
    }
  };

  return (
    <motion.li layout initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} exit={{ opacity: 0, height: 0 }} transition={{ duration: 0.25, ease: EASE }} className="overflow-hidden border-b border-line last:border-b-0">
      <div className="grid grid-cols-[minmax(0,1.3fr)_110px_70px_minmax(0,1fr)_40px] items-center gap-4 px-5 py-3.5">
        <button onClick={() => (s ? navigate(serverPath(s.id)) : undefined)} disabled={!s} className="group flex min-w-0 items-center gap-3 text-left disabled:cursor-default">
          {s ? (
            <ServerMark s={s} size={32} />
          ) : (
            <span className="grid size-8 shrink-0 place-items-center rounded-md bg-[#161616] text-muted">
              <IconWorldWww className="size-4" />
            </span>
          )}
          <span className="min-w-0">
            <span className={`block truncate text-[14px] font-medium ${s ? "group-hover:text-accent-text" : ""}`}>
              {s?.name ?? b.name}
              {first && <span className="ms-2 text-xs font-normal text-subtle">entrada</span>}
            </span>
            <span className="block truncate text-xs text-subtle">
              <span className="font-mono">
                {b.host}:{b.port}
              </span>{" "}
              · {PLACE[placeOf(b)]}
              {s && s.name.toLowerCase() !== b.name && <> · se llama “{b.name}” en el proxy</>}
            </span>
          </span>
        </button>
        <span className="text-[13px]">
          {s ? (
            <StatusText state={s.state} />
          ) : b.reach ? (
            <span className={b.reach.ok ? "text-success" : "text-danger"}>{b.reach.ok ? `Responde · ${b.reach.ms} ms` : "No responde"}</span>
          ) : (
            <span className="text-subtle">Sin probar</span>
          )}
        </span>
        <span className="num text-[13px] text-muted">{here ? <span className="text-foreground">{here}</span> : <span className="text-subtle">0</span>}</span>
        <Hint content={<span className="block max-w-[300px] text-left leading-snug">{e.detail}</span>} align="end" className="min-w-0 max-w-full justify-self-start overflow-hidden">
          <span className="flex min-w-0 items-center gap-2 text-[13px]">
            <StateIcon state={e.level} />
            <span className={`truncate ${e.level === "error" ? "text-danger" : e.level === "warn" ? "text-warning" : "text-muted"}`}>{e.title}</span>
          </span>
        </Hint>
        <Dropdown>
          <Dropdown.Trigger aria-label={`Más acciones de ${b.name}`} className="grid size-8 place-items-center rounded-md text-muted transition-colors hover:bg-[#161616] hover:text-foreground">
            {testing ? <Spinner size="sm" className="size-4" /> : <IconDots className="size-4" />}
          </Dropdown.Trigger>
          <Dropdown.Popover placement="bottom end" className="min-w-60">
            <Dropdown.Menu
              onAction={(k) => {
                if (k === "open" && s) navigate(serverPath(s.id));
                if (k === "test") test();
                if (k === "bind") onBind();
                if (k === "fw") {
                  setNet(info.id, { backends: net.backends.map((x) => (x.name === b.name ? { ...x, firewall: !x.firewall } : x)) });
                  toast(b.firewall ? "Se quitó la confirmación del firewall" : "Firewall marcado como confirmado", { description: `${b.host} · el panel no puede comprobarlo` });
                }
                if (k === "remove") onRemove();
              }}
            >
              {s ? (
                <Dropdown.Item id="open" textValue="Abrir">
                  <IconArrowRight className="size-4 text-muted" />
                  <Label>Abrir {s.name}</Label>
                </Dropdown.Item>
              ) : null}
              {away ? (
                <Dropdown.Item id="test" textValue="Probar conexión">
                  <IconPlugConnected className="size-4 text-muted" />
                  <Label>Probar conexión</Label>
                </Dropdown.Item>
              ) : null}
              {e.fix === "bind" ? (
                <Dropdown.Item id="bind" textValue="Escuchar solo en 127.0.0.1">
                  <IconLock className="size-4 text-muted" />
                  <Label>Escuchar solo en 127.0.0.1</Label>
                </Dropdown.Item>
              ) : null}
              {away && !signed(net.forwarding) ? (
                <Dropdown.Item id="fw" textValue="Firewall">
                  <IconLock className="size-4 text-muted" />
                  <Label>{b.firewall ? "Quitar confirmación del firewall" : `Su firewall solo deja pasar a ${MACHINE.ip}`}</Label>
                </Dropdown.Item>
              ) : null}
              <Dropdown.Item id="remove" textValue="Quitar de la red" variant="danger">
                <IconTrash className="size-4 text-danger" />
                <Label>Quitar de la red</Label>
              </Dropdown.Item>
            </Dropdown.Menu>
          </Dropdown.Popover>
        </Dropdown>
      </div>
    </motion.li>
  );
}

/** Quitar un servidor de la red, explicando qué se revierte. */
function LeaveDialog({ b, onClose }: { b: Backend | null; onClose: () => void }) {
  const { info, players, state } = useServer();
  const last = useRef(b);
  if (b) last.current = b;
  const x = last.current;
  const s = x?.serverId ? getServer(x.serverId) : undefined;
  const here = x ? players.filter((p) => p.world === x.name).length : 0;
  const [busy, setBusy] = useState(false);
  const go = async () => {
    if (!x) return;
    setBusy(true);
    const live = info.net!.try;
    try {
      await leaveNetwork(info.id, x.name);
    } catch (e) {
      setBusy(false);
      toast.danger(`${s?.name ?? x.name} sigue en la red`, { description: why(e) });
      return;
    }
    if (needsRestart(info) && state !== "offline") markPending(info.id, "Servidores", live.filter((t) => t !== x.name));
    setBusy(false);
    onClose();
    toast(`${s?.name ?? x.name} salió de la red`, { description: s ? `Vuelve a escuchar en todas las interfaces, en ${MACHINE.ip}:${s.port}` : "Se borró de la configuración del proxy" });
  };
  return (
    <AlertDialog.Backdrop isOpen={!!b} onOpenChange={(v) => !v && !busy && onClose()}>
      <AlertDialog.Container>
        <AlertDialog.Dialog className="sm:max-w-[460px]">
          <AlertDialog.Header>
            <AlertDialog.Icon status="warning" />
            <AlertDialog.Heading>¿Quitar {s?.name ?? x?.name} de la red?</AlertDialog.Heading>
          </AlertDialog.Header>
          <AlertDialog.Body>
            <ul className="flex flex-col gap-2 text-[13px] leading-relaxed text-muted">
              {here > 0 && (
                <li>
                  <span className="num text-foreground">{here}</span> {here === 1 ? "jugador pasa" : "jugadores pasan"} al siguiente servidor de la entrada.
                </li>
              )}
              {s ? (
                <>
                  <li>Vuelve a escuchar en todas las interfaces y a verificar cuentas (online-mode=true). Se reinicia.</li>
                  <li>
                    Se entra directo por <span className="font-mono text-foreground">{MACHINE.ip}:{s.port}</span>.
                  </li>
                </>
              ) : (
                <li>Solo se borra del proxy. La configuración de {x?.host} se queda como está.</li>
              )}
            </ul>
          </AlertDialog.Body>
          <AlertDialog.Footer>
            <Button variant="secondary" isDisabled={busy} onPress={onClose}>
              Cancelar
            </Button>
            <Button variant="danger" isPending={busy} onPress={go}>
              {({ isPending }) => (
                <>
                  {isPending && <Spinner color="current" size="sm" />}
                  {isPending ? "Quitando" : "Quitar de la red"}
                </>
              )}
            </Button>
          </AlertDialog.Footer>
        </AlertDialog.Dialog>
      </AlertDialog.Container>
    </AlertDialog.Backdrop>
  );
}

/** Un servidor de esta máquina pasa a escuchar solo en 127.0.0.1. */
function BindDialog({ b, onClose }: { b: Backend | null; onClose: () => void }) {
  const { info } = useServer();
  const last = useRef(b);
  if (b) last.current = b;
  const s = last.current?.serverId ? getServer(last.current.serverId) : undefined;
  const [busy, setBusy] = useState(false);
  const go = async () => {
    if (!s) return;
    setBusy(true);
    try {
      await bindLocal(s.id);
    } catch (e) {
      setBusy(false);
      toast.danger(`${s.name} sigue abierto`, { description: why(e) });
      return;
    }
    setBusy(false);
    onClose();
    toast.success(`${s.name} escucha solo en 127.0.0.1`, { description: `Para entrar hay que pasar por ${info.name}` });
  };
  return (
    <AlertDialog.Backdrop isOpen={!!b} onOpenChange={(v) => !v && !busy && onClose()}>
      <AlertDialog.Container>
        <AlertDialog.Dialog className="sm:max-w-[460px]">
          <AlertDialog.Header>
            <AlertDialog.Icon status="accent" />
            <AlertDialog.Heading>Cerrar {s?.name} al exterior</AlertDialog.Heading>
          </AlertDialog.Header>
          <AlertDialog.Body>
            <ul className="flex flex-col gap-2 text-[13px] leading-relaxed text-muted">
              <li>
                <span className="font-mono text-foreground">server-ip=127.0.0.1</span> en server.properties. El proxy sigue llegando porque está en la misma máquina.
              </li>
              <li>
                Quien entraba directo a <span className="font-mono text-foreground">{MACHINE.ip}:{s?.port}</span> tendrá que entrar por el proxy.
              </li>
              {s?.state === "online" && <li>Se reinicia {s.name}.</li>}
            </ul>
          </AlertDialog.Body>
          <AlertDialog.Footer>
            <Button variant="secondary" isDisabled={busy} onPress={onClose}>
              Cancelar
            </Button>
            <Button variant="primary" isPending={busy} onPress={go}>
              {({ isPending }) => (
                <>
                  {isPending && <Spinner color="current" size="sm" />}
                  {isPending ? "Aplicando" : "Escuchar solo en 127.0.0.1"}
                </>
              )}
            </Button>
          </AlertDialog.Footer>
        </AlertDialog.Dialog>
      </AlertDialog.Container>
    </AlertDialog.Backdrop>
  );
}

/* ---------- Agregar servidor ---------- */

const NAME_RE = /^[a-z0-9_-]{1,32}$/;

function AddModal({ open, onClose, preset }: { open: boolean; onClose: () => void; preset?: string }) {
  const { info, state } = useServer();
  useServers();
  const net = info.net!;
  const [tab, setTab] = useState<"panel" | "ext">("panel");
  const cands = candidatesFor(info);
  const [pick, setPick] = useState<string | null>(null);
  const [name, setName] = useState("");
  const [host, setHost] = useState("");
  const [port, setPort] = useState("25565");
  const [fw, setFw] = useState(false);
  const [busy, setBusy] = useState(false);
  const [copied, setCopied] = useState(false);
  // Servidor del panel en otra máquina: cómo lo alcanza el proxy (su IP, editable).
  // null: todavía no se tocó, se muestra lo que sugiere el panel; "" es un campo vaciado a propósito.
  const [rhost, setRhost] = useState<string | null>(null);
  const [rport, setRport] = useState<string | null>(null);
  // La prueba de conexión falló: se muestra por qué y el botón pasa a "Agregar igual".
  const [reachErr, setReachErr] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setTab(candidatesFor(info).length ? "panel" : "ext");
    const list = candidatesFor(info);
    setPick((preset && list.find((c) => c.id === preset)?.id) || list[0]?.id || null);
    if (preset && list.some((c) => c.id === preset)) setTab("panel");
    setRhost(null);
    setRport(null);
    setReachErr(null);
    setName("");
    setHost("");
    setPort("25565");
    setFw(false);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  const sel = cands.find((c) => c.id === pick);
  const remote = !!sel && otherMachine(info, sel);
  const remoteHost = (rhost ?? sel?.node?.ip ?? "").trim();
  const remoteHostErr = remote && (!remoteHost || !/^[a-z0-9.-]+$/i.test(remoteHost)) ? "Escribe la dirección con la que este proxy llega a esa máquina" : null;
  const remotePort = Number(rport ?? sel?.port ?? 0);
  const remotePortErr = remote && (remotePort < 1 || remotePort > 65535) ? "Puerto no válido" : null;
  // Ya está en otra red: queda en las dos. Con reenvío moderno las dos redes tienen que usar el mismo secreto.
  const otherNet = sel?.behind ? getServer(sel.behind) : undefined;
  const adoptSecret = !!otherNet?.net && net.forwarding === "modern" && otherNet.net.forwarding === "modern" && otherNet.net.secret !== net.secret ? otherNet.net.secret : undefined;
  const fwMismatch = !!otherNet?.net && otherNet.net.forwarding !== net.forwarding;
  // El proxy y el servidor están en la misma máquina: no pueden compartir puerto.
  const newPort = sel && !remote && !sel.behind && sel.port === info.port ? nextFreePort(25566) : sel?.port;
  const modernBlocked = !!sel && net.forwarding === "modern" && !supportsModern(sel);

  const p = Number(port);
  const nameErr = !name ? null : !NAME_RE.test(name) ? "Minúsculas, números, - y _" : net.backends.some((b) => b.name === name) ? "Ya hay uno con ese nombre en la red" : null;
  const self = isLoopback(host) || host === MACHINE.ip;
  const hostErr = !host ? null : self ? "Es esta misma máquina: agrégalo desde “De este panel”" : !/^[a-z0-9.-]+$/i.test(host) ? "Dirección no válida" : null;
  const portErr = port && (p < 1 || p > 65535) ? "Puerto no válido" : null;
  const extPlace = host && !hostErr ? placeOf({ host }) : null;
  const extOk = !!name && !!host && !!port && !nameErr && !hostErr && !portErr;

  const add = async () => {
    setBusy(true);
    const live = net.try;
    const hot = !needsRestart(info) || state === "offline";
    const mark = () => !hot && markPending(info.id, "Servidores", live);
    try {
      if (tab === "panel" && sel && remote) {
        // Antes de tocar nada se prueba que el proxy llegue a esa dirección.
        if (!reachErr) {
          const r = await testAddress(info.id, remoteHost, remotePort);
          if (!r.ok) {
            setReachErr(`${info.name} no llega a ${remoteHost}:${remotePort}${r.error ? ` (${r.error})` : ""}. Si hay Docker o un NAT en medio, usa la dirección y el puerto que se ven desde ${info.node?.name ?? "la máquina del proxy"}.`);
            setBusy(false);
            return;
          }
        }
        await joinNetwork(info.id, sel.id, remotePort, { host: remoteHost, secret: adoptSecret, remote: true });
        mark();
        toast.success(`${sel.name} agregado a la red`, { description: hot ? `${remoteHost}:${remotePort} · se entra por ${info.name}` : `Reinicia ${info.name} para aplicar el cambio` });
      } else if (tab === "panel" && sel) {
        await joinNetwork(info.id, sel.id, newPort, { secret: adoptSecret });
        mark();
        toast.success(`${sel.name} agregado a la red`, { description: hot ? `Escucha en 127.0.0.1:${newPort} · se entra por ${info.name}` : `Reinicia ${info.name} para aplicar el cambio` });
      } else {
        const r = await testAddress(info.id, host, p);
        await addExternal(info.id, { name, host, port: p, firewall: signed(net.forwarding) ? undefined : fw, reach: { ok: r.ok, ms: r.ms, at: r.at } });
        mark();
        if (r.ok) toast.success(`${name} agregado a la red`, { description: hot ? `${host}:${p} responde en ${r.ms} ms` : `Reinicia ${info.name} para aplicar el cambio` });
        else toast.warning(`${name} agregado, pero no responde`, { description: `${r.error ?? `${host}:${p}`} · revisa que esté encendido y que el firewall deje pasar a ${MACHINE.ip || "este proxy"}` });
      }
    } catch (e) {
      setBusy(false);
      toast.danger("No se agregó", { description: why(e) });
      return;
    }
    setBusy(false);
    onClose();
  };

  return (
    <Modal.Backdrop isOpen={open} onOpenChange={(v) => !v && !busy && onClose()} isDismissable={!busy}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-[560px]">
          <Modal.Header>
            <Modal.Heading>Agregar servidor a la red</Modal.Heading>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-4">
            <UnderTabs
              id="add-backend"
              value={tab}
              onChange={setTab}
              tabs={[
                { id: "panel", label: "De este panel", count: cands.length },
                { id: "ext", label: "Otra máquina" },
              ]}
            />
            {tab === "panel" ? (
              cands.length ? (
                <>
                  <div role="radiogroup" className="flex flex-col gap-2">
                    {cands.map((c) => (
                      <Choice
                        key={c.id}
                        on={pick === c.id}
                        onSelect={() => (setPick(c.id), setRhost(null), setRport(null), setReachErr(null))}
                        lead={<ServerMark s={c} size={28} />}
                        title={c.name}
                        desc={
                          <>
                            {c.sw} {c.v} · <span className="font-mono">:{c.port}</span> · <StatusText state={c.state} />
                            {c.node && ` · ${c.node.name}`}
                            {c.behind && <span className="text-warning">{` · en ${getServer(c.behind)?.name ?? "otra red"}`}</span>}
                          </>
                        }
                      />
                    ))}
                  </div>
                  {sel && (
                    <div className="rounded-lg border border-line bg-[#0c0c0c] px-4 py-3">
                      <p className="text-xs text-subtle">Cambios en {sel.name}</p>
                      {remote && (
                        <div className="mt-2 mb-3 flex gap-2">
                          <TextField
                            value={rhost ?? sel.node?.ip ?? ""}
                            onChange={(v) => (setRhost(v.trim()), setReachErr(null))}
                            isInvalid={!!remoteHostErr}
                            className="min-w-0 flex-1"
                          >
                            <Label>Dirección de {sel.node?.name} vista desde {info.name}</Label>
                            <Input className="font-mono" autoComplete="off" spellCheck={false} />
                          </TextField>
                          <TextField
                            value={rport ?? String(sel.port)}
                            onChange={(v) => (setRport(v.replace(/\D/g, "").slice(0, 5)), setReachErr(null))}
                            isInvalid={!!remotePortErr}
                            className="w-24"
                          >
                            <Label>Puerto</Label>
                            <Input className="num" inputMode="numeric" autoComplete="off" />
                          </TextField>
                        </div>
                      )}
                      {reachErr && <p className="mb-2 text-[13px] text-danger">{reachErr}</p>}
                      <ul className="mt-2 flex flex-col gap-1.5 text-[13px] text-muted">
                        {joinChanges(sel, net, newPort, remote).map((c) => (
                          <li key={c} className="flex gap-2">
                            <span className="text-subtle">–</span>
                            {c}
                          </li>
                        ))}
                      </ul>
                      {needsRestart(info) && state !== "offline" && (
                        <p className="mt-3 text-[13px] text-warning">
                          BungeeCord carga la lista de servidores al arrancar. Reinicia {info.name} para aplicar el cambio.
                        </p>
                      )}
                      {remote && !signed(net.forwarding) && (
                        <p className="mt-3 text-[13px] text-warning">
                          Con reenvío {FORWARDING[net.forwarding].label}, {sel.name} queda abierto en su máquina sin verificar cuentas: cualquiera que llegue a su puerto entra con el nombre de otro. Usa reenvío moderno o BungeeGuard, o deja su puerto abierto solo para {info.node?.ip ?? MACHINE.ip}.
                        </p>
                      )}
                      {otherNet && (
                        <p className="mt-3 text-[13px] text-warning">
                          {sel.name} ya está en la red de {otherNet.name} y va a quedar en las dos.
                          {fwMismatch
                            ? ` Las redes usan reenvíos distintos (${FORWARDING[otherNet.net!.forwarding].label} y ${FORWARDING[net.forwarding].label}): solo una podrá entrar.`
                            : adoptSecret
                              ? ` Esta red pasa a usar el mismo secreto que ${otherNet.name}, y sus servidores se reinician para aplicarlo.`
                              : ""}
                        </p>
                      )}
                      {modernBlocked && <p className="mt-3 text-[13px] text-danger">{sel.sw} {sel.v} no acepta el reenvío moderno. Cambia la red a BungeeGuard en Reenvío de datos.</p>}
                    </div>
                  )}
                </>
              ) : (
                <p className="py-6 text-center text-[13px] text-subtle">No hay más servidores del panel para agregar.</p>
              )
            ) : (
              <>
                <div className="grid grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)_110px] gap-3">
                  <TextField value={name} onChange={(v) => setName(v.toLowerCase())} isInvalid={!!nameErr}>
                    <Label>Nombre en el proxy</Label>
                    <Input className="font-mono" placeholder="minijuegos" autoComplete="off" spellCheck={false} />
                  </TextField>
                  <TextField value={host} onChange={(v) => setHost(v.trim())} isInvalid={!!hostErr}>
                    <Label>Dirección</Label>
                    <Input className="font-mono" placeholder="10.0.0.12" autoComplete="off" spellCheck={false} />
                  </TextField>
                  <TextField value={port} onChange={(v) => setPort(v.replace(/\D/g, "").slice(0, 5))} isInvalid={!!portErr}>
                    <Label>Puerto</Label>
                    <Input className="num font-mono" />
                  </TextField>
                </div>
                <p className={`-mt-1 min-h-4 text-xs ${nameErr || hostErr || portErr ? "text-danger" : "text-subtle"}`}>
                  {nameErr || hostErr || portErr || (extPlace ? `${PLACE[extPlace]}${extPlace === "internet" ? ": el tráfico entre el proxy y ese servidor no va cifrado" : ""}` : "")}
                </p>
                <div className="rounded-lg border border-line bg-[#0c0c0c] px-4 py-3">
                  <p className="text-xs text-subtle">En ese servidor, a mano</p>
                  <ul className="mt-2 flex flex-col gap-1.5 text-[13px] text-muted">
                    <li className="flex gap-2">
                      <span className="text-subtle">–</span>
                      <span className="font-mono text-foreground">online-mode=false</span>
                    </li>
                    {net.forwarding !== "none" && (
                      <li className="flex gap-2">
                        <span className="text-subtle">–</span>
                        <span className="min-w-0 break-words">
                        {backendConfig(net.forwarding, { sw: "Paper" })} con el {net.forwarding === "modern" ? "secreto" : "token"}{" "}
                        <button
                          type="button"
                          onClick={() => {
                            navigator.clipboard?.writeText(net.secret);
                            setCopied(true);
                            setTimeout(() => setCopied(false), 1400);
                          }}
                          className="inline-flex items-center gap-1 align-middle text-accent-text hover:underline"
                        >
                          <IconCopy className="size-3.5" /> {copied ? "Copiado" : "Copiar"}
                        </button>
                        </span>
                      </li>
                    )}
                    <li className="flex gap-2">
                      <span className="text-subtle">–</span>
                      Su puerto {port || "25565"} abierto para {MACHINE.ip}
                    </li>
                  </ul>
                </div>
                {!signed(net.forwarding) && (
                  <div className="flex flex-col gap-1.5">
                    <Check on={fw} onChange={setFw}>
                      El firewall de ese equipo solo acepta conexiones de <span className="font-mono text-foreground">{MACHINE.ip}</span>
                    </Check>
                    {!fw && <p className="pl-6 text-xs text-danger">Con reenvío {FORWARDING[net.forwarding].label}, sin ese firewall cualquiera puede entrar directo con el nombre de otro.</p>}
                  </div>
                )}
              </>
            )}
          </Modal.Body>
          <Modal.Footer>
            <Button variant="secondary" isDisabled={busy} onPress={onClose}>
              Cancelar
            </Button>
            <Button variant="primary" isDisabled={tab === "panel" ? !sel || modernBlocked || !!remoteHostErr || !!remotePortErr || fwMismatch : !extOk} isPending={busy} onPress={add}>
              {({ isPending }) => (
                <>
                  {isPending && <Spinner color="current" size="sm" />}
                  {isPending
                    ? tab === "panel" && !remote
                      ? `Configurando ${sel?.name}`
                      : "Probando conexión"
                    : tab === "panel"
                      ? remote
                        ? reachErr
                          ? "Agregar igual"
                          : "Probar y agregar"
                        : "Agregar a la red"
                      : "Probar y agregar"}
                </>
              )}
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

/* ---------- Al entrar ---------- */

function TryOrder() {
  const { info } = useServer();
  useServers();
  const net = info.net!;
  const [order, setOrder] = useState(net.try);
  useEffect(() => setOrder(net.try), [net.try]);
  const up = onlineTargets(net);
  const rest = net.backends.map((b) => b.name).filter((n) => !order.includes(n));
  const label = (n: string) => {
    const b = net.backends.find((x) => x.name === n);
    const s = b?.serverId ? getServer(b.serverId) : undefined;
    return s?.name ?? n;
  };
  const { apply, busy, badge } = useNetApply("Orden de entrada");
  const commit = (next: string[]) => {
    setOrder(next);
    apply({ try: next }, "Orden de entrada guardado", () => setOrder(getServer(info.id)?.net?.try ?? []));
  };
  return (
    <Panel title="Al entrar" action={badge} bodyClass="p-2">
      {order.length === 0 ? (
        <p className="px-3 py-6 text-center text-[13px] text-subtle">Agrega un servidor a la red.</p>
      ) : (
        <Reorder.Group axis="y" values={order} onReorder={setOrder} className="flex flex-col gap-1">
          {order.map((n, i) => (
            <Reorder.Item
              key={n}
              value={n}
              dragListener={!busy}
              onDragEnd={() => order.join() !== net.try.join() && commit(order)}
              className="flex h-11 cursor-grab items-center gap-3 rounded-md bg-surface px-3 active:cursor-grabbing hover:bg-[#161616]"
              whileDrag={{ scale: 1.01, boxShadow: "0 10px 24px -12px rgb(0 0 0 / 0.9)" }}
            >
              <IconGripVertical className="size-4 text-subtle" />
              <span className="num w-4 text-xs text-subtle">{i + 1}</span>
              <span className="flex-1 truncate text-[13px]">{label(n)}</span>
              {!up.includes(n) && <span className="text-xs text-subtle">apagado</span>}
              {order.length > 1 && (
                <button aria-label={`Sacar ${label(n)} de la entrada`} onClick={() => commit(order.filter((x) => x !== n))} className="grid size-6 place-items-center rounded text-subtle hover:bg-white/5 hover:text-foreground">
                  <IconX className="size-3.5" />
                </button>
              )}
            </Reorder.Item>
          ))}
        </Reorder.Group>
      )}
      {rest.length > 0 && (
        <div className="mt-1 border-t border-line px-1 pt-2">
          {rest.map((n) => (
            <button key={n} onClick={() => commit([...order, n])} className="flex h-9 w-full items-center gap-2 rounded-md px-2 text-left text-[13px] text-muted hover:bg-[#161616] hover:text-foreground">
              <IconPlus className="size-3.5" /> {label(n)}
            </button>
          ))}
        </div>
      )}
    </Panel>
  );
}

/* ---------- Dominios ---------- */

function Hosts() {
  const { info } = useServer();
  useServers();
  const net = info.net!;
  const [domain, setDomain] = useState("");
  const [to, setTo] = useState<string>(net.backends[0]?.name ?? "");
  useEffect(() => {
    if (!net.backends.some((b) => b.name === to)) setTo(net.backends[0]?.name ?? "");
  }, [net.backends, to]);
  const label = (n: string) => {
    const b = net.backends.find((x) => x.name === n);
    return (b?.serverId && getServer(b.serverId)?.name) || n;
  };
  const { apply, busy, badge } = useNetApply("Dominios");
  const d = domain.trim().toLowerCase();
  const err = !d ? null : !/^([a-z0-9-]+\.)+[a-z]{2,}$/.test(d) ? "Dominio no válido" : net.hosts.some((h) => h.domain === d) ? "Ya está en la lista" : null;
  const add = () => {
    if (!d || err || !to) return;
    const typed = domain;
    setDomain("");
    apply({ hosts: [...net.hosts, { domain: d, to }] }, `${d} lleva a ${label(to)}`, () => setDomain(typed));
  };
  return (
    <Panel title="Dominios" action={badge} bodyClass="p-0">
      <ul>
        <AnimatePresence initial={false}>
          {net.hosts.map((h) => (
            <motion.li key={h.domain} layout initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0, height: 0 }} className="flex h-11 items-center gap-3 border-b border-line px-5 text-[13px]">
              <span className="min-w-0 flex-1 truncate font-mono">{h.domain}</span>
              <IconArrowRight className="size-3.5 text-subtle" />
              <span className="w-28 truncate text-muted">{label(h.to)}</span>
              <button
                aria-label={`Quitar ${h.domain}`}
                disabled={busy}
                onClick={() => {
                  apply({ hosts: net.hosts.filter((x) => x.domain !== h.domain) }, `${h.domain} quitado`);
                }}
                className="grid size-6 place-items-center rounded text-subtle hover:bg-white/5 hover:text-foreground"
              >
                <IconX className="size-3.5" />
              </button>
            </motion.li>
          ))}
        </AnimatePresence>
      </ul>
      {net.hosts.length === 0 && <p className="border-b border-line px-5 py-4 text-[13px] text-subtle">Todos entran por la misma dirección.</p>}
      <form
        onSubmit={(e) => {
          e.preventDefault();
          add();
        }}
        className="flex flex-wrap items-start gap-2 px-5 py-3"
      >
        <TextField aria-label="Dominio" value={domain} onChange={setDomain} isInvalid={!!err} className="min-w-[180px] flex-1">
          <Input className="font-mono" placeholder="skyblock.midominio.com" autoComplete="off" spellCheck={false} />
        </TextField>
        <Select aria-label="Servidor" value={to} onChange={(v) => setTo(String(v))} className="w-36" isDisabled={!net.backends.length}>
          <Select.Trigger>
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Select.Popover>
            <ListBox>
              {net.backends.map((b) => (
                <ListBox.Item key={b.name} id={b.name} textValue={label(b.name)}>
                  {label(b.name)}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              ))}
            </ListBox>
          </Select.Popover>
        </Select>
        <Button type="submit" variant="secondary" isDisabled={!d || !!err || !to || busy}>
          Agregar
        </Button>
      </form>
      {err && <p className="-mt-2 px-5 pb-3 text-xs text-danger">{err}</p>}
    </Panel>
  );
}

/* ---------- Reenvío ---------- */

function ForwardingPanel() {
  const { info } = useServer();
  useServers();
  const net = info.net!;
  const [want, setWant] = useState<Forwarding | null>(null);
  const [regen, setRegen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [copied, setCopied] = useState(false);
  const local = net.backends.filter((b) => b.serverId).map((b) => getServer(b.serverId!)!).filter(Boolean);
  const remote = net.backends.filter((b) => !b.serverId);
  const blockers = (f: Forwarding) => (f === "modern" ? local.filter((s) => !supportsModern(s)) : []);

  const change = async (f: Forwarding, secret = net.secret) => {
    setBusy(true);
    try {
      await setNet(info.id, { forwarding: f, secret });
    } catch (e) {
      setBusy(false);
      toast.danger("El reenvío quedó como estaba", { description: why(e) });
      return;
    }
    setBusy(false);
    setWant(null);
    setRegen(false);
    toast.success(f === net.forwarding ? "Secreto nuevo aplicado" : `Reenvío ${FORWARDING[f].label}`, {
      description: `${local.length ? `${local.map((s) => s.name).join(", ")} ${local.length === 1 ? "se reinició" : "se reiniciaron"}` : "Proxy reiniciado"}${remote.length ? ` · falta en ${remote.map((b) => b.name).join(", ")}` : ""}`,
    });
  };

  const pending = want ?? (regen ? net.forwarding : null);
  return (
    <Panel
      title="Reenvío de datos"
      action={
        signed(net.forwarding) && (
          <span className="flex items-center gap-2 text-xs text-muted">
            {net.forwarding === "modern" ? "Secreto" : "Token"} <span className="font-mono text-foreground">{maskSecret(net.secret)}</span>
            <button
              onClick={() => {
                navigator.clipboard?.writeText(net.secret);
                setCopied(true);
                setTimeout(() => setCopied(false), 1400);
              }}
              className="flex items-center gap-1 text-accent-text hover:underline"
            >
              <IconCopy className="size-3.5" /> {copied ? "Copiado" : "Copiar"}
            </button>
            <button onClick={() => setRegen(true)} className="flex items-center gap-1 text-accent-text hover:underline">
              <IconRefresh className="size-3.5" /> Generar otro
            </button>
          </span>
        )
      }
    >
      <div role="radiogroup" className="grid grid-cols-2 gap-2">
        {forwardingFor(info.sw).map((f) => {
          const b = blockers(f);
          return (
            <Choice
              key={f}
              on={net.forwarding === f}
              onSelect={() => f !== net.forwarding && setWant(f)}
              disabled={b.length > 0}
              title={FORWARDING[f].label}
              note={f === "modern" || (f === "bungeeguard" && info.sw !== "Velocity") ? "Recomendado" : undefined}
              desc={b.length ? `${b.map((s) => `${s.name} (${s.sw} ${s.v})`).join(", ")} no lo acepta.` : FORWARDING[f].desc}
            />
          );
        })}
      </div>
      <AlertDialog.Backdrop isOpen={!!pending} onOpenChange={(v) => !v && !busy && (setWant(null), setRegen(false))}>
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[540px]">
            <AlertDialog.Header>
              <AlertDialog.Icon status="warning" />
              <AlertDialog.Heading>{regen ? `¿Generar otro ${net.forwarding === "modern" ? "secreto" : "token"}?` : `¿Cambiar a ${pending ? FORWARDING[pending].label : ""}?`}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body>
              <div className="flex max-h-[50vh] flex-col gap-3 overflow-y-auto pr-1">
                {pending &&
                  forwardingPlan(info, local, pending, regen).map(({ server, steps }) => (
                    <div key={server.id} className="flex flex-col gap-1">
                      <span className="text-[13px] font-medium text-foreground">
                        {server.name}{" "}
                        <span className="font-normal text-subtle">
                          {server.sw} {server.v}
                          {server.node ? ` · ${server.node.name}` : ""}
                        </span>
                      </span>
                      <ul className="flex flex-col gap-0.5 border-l border-border pl-3 text-[12.5px] leading-relaxed text-muted">
                        {steps.map((x) => (
                          <li key={x}>{x}</li>
                        ))}
                      </ul>
                    </div>
                  ))}
              </div>
              <ul className="mt-3 flex flex-col gap-2 text-[13px] leading-relaxed text-muted empty:hidden">
                {remote.length > 0 && (
                  <li className="text-warning">
                    En {remote.map((b) => `${b.name} (${b.host})`).join(", ")} hay que cambiarlo a mano; hasta entonces el proxy no podrá meter a nadie ahí.
                  </li>
                )}
                {pending === "legacy" && <li className="text-danger">Sin firma, los servidores de otras máquinas quedan abiertos a cualquiera que llegue a su puerto.</li>}
              </ul>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button variant="secondary" isDisabled={busy} onPress={() => (setWant(null), setRegen(false))}>
                Cancelar
              </Button>
              <Button variant="primary" isPending={busy} onPress={() => pending && change(pending, regen || pending !== net.forwarding ? newSecret() : net.secret)}>
                {({ isPending }) => (
                  <>
                    {isPending && <Spinner color="current" size="sm" />}
                    {isPending ? "Aplicando" : "Aplicar cambios"}
                  </>
                )}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </Panel>
  );
}

/* ---------- Página ---------- */

function Exposed({ onFix }: { onFix: (b: Backend) => void }) {
  const { info } = useServer();
  const { errors } = worstExposure(info);
  if (!errors.length) return null;
  const fixable = errors.find((x) => x.e.fix === "bind");
  return (
    <motion.div variants={stagger.item} className="flex items-center gap-3 rounded-lg border border-[#e5484d]/30 bg-[#e5484d]/[0.06] px-4 py-2.5 text-[13px]">
      <StateIcon state="error" />
      <span className="min-w-0 flex-1 truncate">
        <span className="font-medium">
          {errors.length === 1 ? "Se puede entrar sin pasar por el proxy" : `${errors.length} servidores se pueden saltar el proxy`}
        </span>
        <span className="text-muted"> · {errors.map((x) => getServer(x.b.serverId ?? "")?.name ?? x.b.name).join(", ")}</span>
      </span>
      {fixable && (
        <button onClick={() => onFix(fixable.b)} className="shrink-0 text-xs text-accent-text hover:underline">
          Cerrar {getServer(fixable.b.serverId!)?.name} al exterior
        </button>
      )}
    </motion.div>
  );
}

export function Red() {
  const { info, players } = useServer();
  useServers();
  const net = info.net!;
  const canEdit = useCan(info.id)("red.edit");
  const [adding, setAdding] = useState(false);
  const [preset, setPreset] = useState<string | undefined>();
  // Atajo desde la página de un servidor: /red?agregar=<id> abre el diálogo con ese servidor elegido.
  useEffect(() => {
    const id = new URLSearchParams(location.search).get("agregar");
    if (!id) return;
    history.replaceState(history.state, "", location.pathname);
    if (!canEdit) return;
    setPreset(id);
    setAdding(true);
  }, [canEdit]);
  const [leaving, setLeaving] = useState<Backend | null>(null);
  const [binding, setBinding] = useState<Backend | null>(null);
  const local = net.backends.filter((b) => b.serverId).length;
  return (
    <Page>
      <PageHeader
        title="Red"
        meta={
          <>
            <span>
              <span className="num text-foreground">{net.backends.length}</span> {net.backends.length === 1 ? "servidor" : "servidores"}
              {net.backends.length > local && <span className="text-subtle"> · {net.backends.length - local} en otra máquina</span>}
            </span>
            <Dot />
            <span>Reenvío {FORWARDING[net.forwarding].label}</span>
            <Dot />
            <span>
              <span className="num text-foreground">{players.length}</span> {players.length === 1 ? "jugador" : "jugadores"}
            </span>
          </>
        }
      >
        {canEdit && (
          <Button size="sm" variant="primary" onPress={() => setAdding(true)}>
            <IconPlus /> Agregar servidor
          </Button>
        )}
      </PageHeader>

      {canEdit && <Exposed onFix={setBinding} />}
      {canEdit && <PendingRestart />}

      <motion.div variants={stagger.item} inert={!canEdit}>
        <Panel bodyClass="p-0">
          <div className="grid grid-cols-[minmax(0,1.3fr)_110px_70px_minmax(0,1fr)_40px] gap-4 border-b border-line px-5 py-2.5 text-xs text-subtle">
            <span>Servidor</span>
            <span>Estado</span>
            <span>Jugadores</span>
            <span>Acceso</span>
            <span />
          </div>
          <ul>
            <AnimatePresence initial={false}>
              {net.backends.map((b) => (
                <BackendRow key={b.name} b={b} onRemove={() => setLeaving(b)} onBind={() => setBinding(b)} />
              ))}
            </AnimatePresence>
          </ul>
          {net.backends.length === 0 && (
            <button onClick={() => setAdding(true)} className="flex w-full flex-col items-center gap-2 py-12 text-[13px] text-muted transition-colors hover:text-foreground">
              <IconNetwork className="size-5 text-subtle" />
              La red no tiene servidores. Agrega uno para que los jugadores puedan entrar.
            </button>
          )}
        </Panel>
      </motion.div>

      <motion.div variants={stagger.item} inert={!canEdit} className="grid grid-cols-2 gap-5">
        <TryOrder />
        <Hosts />
      </motion.div>

      <motion.div variants={stagger.item} inert={!canEdit}>
        <ForwardingPanel />
      </motion.div>

      <AddModal open={adding} preset={preset} onClose={() => (setAdding(false), setPreset(undefined))} />
      <LeaveDialog b={leaving} onClose={() => setLeaving(null)} />
      <BindDialog b={binding} onClose={() => setBinding(null)} />
    </Page>
  );
}

