import { Button, Modal, Spinner, toast } from "@heroui/react";
import { AjustesPanel, fmtGB } from "../pages/Ajustes";
import { IconAdjustments, IconAlertTriangle, IconArrowLeft, IconArrowRight, IconCheck, IconCopy, IconPlugConnected, IconPlus, IconRouteAltLeft } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { EASE } from "../../ui";
import { api, messageOf } from "../api";
import { logout } from "../auth";
import { goBack, navigate, parseServerPath, previousPath } from "../router";
import { humanBytes, javaGuess, javaLine, randomName, suggestedPort, useInspect, useJob, useNameCheck, useVersions, useViaPlan, type Job, type JobStage } from "./data";
import { freeRam, getServer, getTarget, lastServerId, nodeQS, onTarget, refreshServers, removeServer, serverPath, setLastServer, setTarget, slug, SW_NAME, useMachine, useServers } from "../servers";
import { AddModal, fetchNodes, type MachineNode } from "../pages/Maquinas";
import {
  connectBlockers,
  connectRam,
  nameProblem,
  suggestedRam,
  CompatStep,
  JavaStep,
  runJava,
  ControlStep,
  createServerV,
  DetectStep,
  FolderStep,
  ResourcesStep,
  SoftwareStep,
  Summary,
  swName,
  VersionStep,
  TYPES,
  WorldStep,
  type ConnectState,
  type CreateState,
} from "./steps";
import { Seg, StateIcon, StepHead, defaultVia, type Via } from "./ui";
import { ConnectionStep, MatchStep, MembersStep, ProxySoftwareStep, initProxy, membersOf, portPlan, proxyReady, proxySummaryRows, type ProxyState } from "./proxy";
import { FORWARDING, publicAddress } from "../network";

type Mode = "create" | "connect" | "proxy";
type Screen = { kind: "choose" } | { kind: "wizard"; mode: Mode } | { kind: "job"; job: string };

/** Valores iniciales calculados según los servidores que ya existen (puerto, memoria y nombre libres). */
const initCreate = (): CreateState => ({
  sw: "paper",
  custom: null,
  customV: "",
  v: "",
  source: "buildtools",
  experimental: false,
  java: 0,
  name: freeName(),
  port: suggestedPort(),
  ram: suggestedRam(),
  aikar: true,
  autostart: true,
  eula: false,
  online: true,
  world: { mode: "new", seed: "", type: "normal", diff: "normal", gm: "survival", hardcore: false, file: null },
  via: { on: false, lo: "", hi: "" },
});
const freeName = () => randomName("server");
const initConnect = (): ConnectState => ({ dir: null, name: "", ram: null, fixes: [], port: 25565, control: "manage", backup: true, warn: true, via: { on: false, lo: "", hi: "" } });

/** A dónde lleva el botón de regreso: la página anterior del panel, o el servidor de siempre. */
function backLabel() {
  const from = previousPath()?.split(/[?#]/)[0];
  if (from === "/servidores") return "Volver a Servidores";
  const id = from ? parseServerPath(from)?.id : lastServerId();
  const name = id ? getServer(id)?.name : undefined;
  return name ? `Volver a ${name}` : "Volver al panel";
}

const jobInURL = () => new URLSearchParams(location.search).get("job");

/* ======================= Pantalla ======================= */

export function Setup() {
  const servers = useServers();
  const has = servers.length > 0;
  const [screen, setScreen] = useState<Screen>(() => {
    const j = jobInURL();
    return j ? { kind: "job", job: j } : { kind: "choose" };
  });
  const [c, setC] = useState(initCreate);
  const [k, setK] = useState(initConnect);
  const [p, setP] = useState(initProxy);
  const [lastMode, setLastMode] = useState<Mode>("create");
  const [panelOpen, setPanelOpen] = useState(false);
  const [nodes, setNodes] = useState<MachineNode[]>([]);
  const [node, setNode] = useState(getTarget);

  const [canLink, setCanLink] = useState(false);
  const loadNodes = async (pick = false) => {
    try {
      const v = await fetchNodes();
      const online = v.nodes.filter((n) => n.online);
      setCanLink(true);
      setNodes((prev) => {
        // Recién vinculada desde aquí: queda elegida.
        const fresh = pick ? online.find((n) => !prev.some((p) => p.id === n.id)) : undefined;
        if (fresh) {
          setNode(fresh.id);
          void setTarget(fresh.id);
        }
        return online;
      });
    } catch {
      setCanLink(false);
    }
  };
  useEffect(() => {
    document.title = "Nuevo servidor · UltraConsole";
    // Las máquinas con agente conectadas; sin permiso o sin máquinas, el asistente trabaja en la del panel.
    void loadNodes();
    return () => void setTarget("");
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  const startJob = (job: string, mode: Mode) => {
    setLastMode(mode);
    navigate(`/nuevo?job=${encodeURIComponent(job)}`, { replace: true });
    setScreen({ kind: "job", job });
  };

  return (
    <div className="flex min-h-dvh flex-col bg-background">
      <header className="flex h-14 shrink-0 items-center justify-between border-b border-line px-6">
        <Mark />
        <span className="ms-auto me-5">
          <button onClick={() => setPanelOpen(true)} className="flex items-center gap-1.5 text-[13px] text-subtle transition-colors hover:text-foreground">
            <IconAdjustments className="size-3.5" />
            Ajustes del panel
          </button>
        </span>
        {screen.kind === "job" ? null : has ? (
          <button onClick={() => goBack()} className="flex items-center gap-1.5 text-[13px] text-subtle transition-colors hover:text-foreground">
            <IconArrowLeft className="size-3.5" />
            {backLabel()}
          </button>
        ) : (
          <button
            onClick={() => {
              void logout();
              navigate("/login");
            }}
            className="text-[13px] text-subtle transition-colors hover:text-foreground"
          >
            Cerrar sesión
          </button>
        )}
      </header>
      <Modal.Backdrop isOpen={panelOpen} onOpenChange={setPanelOpen}>
        <Modal.Container>
          <Modal.Dialog className="max-h-[85dvh] overflow-y-auto sm:max-w-[760px]">
            <Modal.CloseTrigger />
            <Modal.Header>
              <Modal.Heading>Ajustes del panel</Modal.Heading>
            </Modal.Header>
            <Modal.Body>
              <AjustesPanel compact />
            </Modal.Body>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      <AnimatePresence mode="wait" initial={false}>
        {screen.kind === "choose" && (
          <motion.div key="choose" className="flex flex-1" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0, scale: 0.99 }} transition={{ duration: 0.2, ease: EASE }}>
            <Choose
              count={servers.filter(onTarget).length}
              onPick={(mode) => setScreen({ kind: "wizard", mode })}
              nodes={nodes}
              canLink={canLink}
              onLinked={() => void loadNodes(true)}
              node={node}
              onNode={(id) => {
                setNode(id);
                void setTarget(id);
              }}
            />
          </motion.div>
        )}
        {screen.kind === "wizard" && (
          <motion.div key={`wiz-${screen.mode}`} className="flex flex-1" initial={{ opacity: 0, scale: 0.99 }} animate={{ opacity: 1, scale: 1 }} exit={{ opacity: 0 }} transition={{ duration: 0.22, ease: EASE }}>
            <Wizard mode={screen.mode} c={c} setC={setC} k={k} setK={setK} p={p} setP={setP} onBack={() => setScreen({ kind: "choose" })} onStarted={(job) => startJob(job, screen.mode)} />
          </motion.div>
        )}
        {screen.kind === "job" && (
          <motion.div key={`job-${screen.job}`} className="flex flex-1" initial={{ opacity: 0 }} animate={{ opacity: 1 }} transition={{ duration: 0.25, ease: EASE }}>
            <JobScreen
              id={screen.job}
              onRetry={() => {
                navigate("/nuevo", { replace: true });
                setScreen({ kind: "wizard", mode: lastMode });
              }}
              onLost={() => {
                navigate("/nuevo", { replace: true });
                setScreen({ kind: "choose" });
              }}
            />
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  );
}

function Mark() {
  return (
    <div className="flex items-center gap-2.5">
      <svg viewBox="0 0 4 4" className="size-[18px]" shapeRendering="crispEdges" aria-hidden="true">
        <rect x="0" y="0" width="1" height="3" fill="#3987E5" />
        <rect x="3" y="0" width="1" height="3" fill="#3987E5" />
        <rect x="0" y="3" width="4" height="1" fill="#8EB8F2" />
      </svg>
      <span className="text-[14px] font-semibold tracking-tight">UltraConsole</span>
    </div>
  );
}

/* ======================= Elegir camino ======================= */

function Choose({
  count,
  onPick,
  nodes,
  node,
  onNode,
  canLink,
  onLinked,
}: {
  count: number;
  onPick: (m: Mode) => void;
  nodes: MachineNode[];
  node: string;
  onNode: (id: string) => void;
  canLink: boolean;
  onLinked: () => void;
}) {
  const [adding, setAdding] = useState(false);
  const where = nodes.find((n) => n.id === node);
  const opts: { mode: Mode; icon: ReactNode; title: string; desc: string; meta: string }[] = [
    {
      mode: "connect",
      icon: <IconPlugConnected className="size-5" />,
      title: "Conectar uno existente",
      desc: "Para el servidor que ya tienes en esta máquina. Eliges su carpeta y pasa al panel con sus mundos, plugins y configuración.",
      meta: "Servidores y proxies",
    },
    {
      mode: "create",
      icon: <IconPlus className="size-5" />,
      title: "Crear un servidor",
      desc: "Eliges el software, la versión y el mundo. El panel descarga lo que haga falta, Java incluido, y lo deja encendido.",
      meta: "Paper · Purpur · Folia · Spigot · jar propio",
    },
    {
      mode: "proxy",
      icon: <IconRouteAltLeft className="size-5" />,
      title: "Crear un proxy",
      desc: "Para tener varios servidores bajo una misma dirección. Los jugadores entran por el proxy y pasan de uno a otro sin salir del juego.",
      meta: "Velocity · BungeeCord",
    },
  ];
  return (
    <div className="mx-auto flex w-full max-w-[1040px] flex-col justify-center px-8 pb-24">
      <motion.h1 initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.3, ease: EASE }} className="text-[28px] font-semibold tracking-tight">
        {count ? "Nuevo servidor" : "Tu servidor"}
      </motion.h1>
      <motion.p initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} transition={{ delay: 0.04, duration: 0.3, ease: EASE }} className="mt-2 text-[14px] text-muted">
        {count ? `Se suma ${count === 1 ? "al servidor" : `a los ${count} servidores`} de ${where ? where.name : "esta máquina"}. Cada uno tiene su carpeta, su puerto y su memoria.` : `UltraConsole administra tus servidores de Minecraft en ${where ? where.name : "esta máquina"}.`}
      </motion.p>
      {(nodes.length > 0 || canLink) && (
        <motion.div initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} transition={{ delay: 0.06, duration: 0.3, ease: EASE }} className="mt-6 flex flex-wrap items-center gap-3 text-[13px] text-muted">
          <span>Máquina</span>
          <Seg id="node" value={node} onChange={onNode} options={[["", "Este panel"] as [string, string], ...nodes.map((n) => [n.id, n.name] as [string, string])]} />
          {canLink && (
            <Button size="sm" variant="ghost" onPress={() => setAdding(true)}>
              <IconPlus className="size-3.5" />
              Vincular otra máquina
            </Button>
          )}
          {where && <span className="text-xs text-subtle">{[where.info.os, where.info.ip].filter(Boolean).join(" · ")}</span>}
        </motion.div>
      )}
      {canLink && <AddModal open={adding} onClose={() => setAdding(false)} onChanged={onLinked} known={nodes.map((n) => n.id)} />}
      <div className="mt-9 grid grid-cols-3 gap-4">
        {opts.map((o, i) => (
          <motion.button
            key={o.mode}
            onClick={() => onPick(o.mode)}
            initial={{ opacity: 0, y: 10 }}
            animate={{ opacity: 1, y: 0 }}
            transition={{ delay: 0.08 + i * 0.06, duration: 0.35, ease: EASE }}
            whileTap={{ scale: 0.99 }}
            className="group flex min-h-[230px] flex-col rounded-xl border border-line bg-surface p-6 text-left transition-colors duration-150 hover:border-[#333] hover:bg-[#131313]"
          >
            <span className="grid size-10 place-items-center rounded-lg border border-line bg-[#161616] text-muted transition-colors group-hover:text-foreground">{o.icon}</span>
            <span className="mt-6 flex items-center gap-2 text-[17px] font-semibold tracking-tight">
              {o.title}
              <IconArrowRight className="size-4 -translate-x-1 text-subtle opacity-0 transition-all duration-200 group-hover:translate-x-0 group-hover:opacity-100" />
            </span>
            <span className="mt-2 text-[13px] leading-relaxed text-muted">{o.desc}</span>
            <span className="mt-auto pt-6 text-xs text-subtle">{o.meta}</span>
          </motion.button>
        ))}
      </div>
    </div>
  );
}

/* ======================= Asistente ======================= */

type StepDef = { id: string; label: string; value?: string; ok: boolean; body: ReactNode };

const GM: Record<string, string> = { survival: "Supervivencia", creative: "Creativo", adventure: "Aventura" };
const DIFF: Record<string, string> = { peaceful: "Pacífica", easy: "Fácil", normal: "Normal", hard: "Difícil" };
const viaText = (v: Via, plan: { name: string }[] | null) => (v.on ? `${v.lo} a ${v.hi}${plan ? ` · ${plan.map((x) => x.name).join(", ") || "sin plugins"}` : ""}` : "No");

function Wizard({
  mode,
  c,
  setC,
  k,
  setK,
  p,
  setP,
  onBack,
  onStarted,
}: {
  mode: Mode;
  c: CreateState;
  setC: (f: (c: CreateState) => CreateState) => void;
  k: ConnectState;
  setK: (f: (k: ConnectState) => ConnectState) => void;
  p: ProxyState;
  setP: (f: (p: ProxyState) => ProxyState) => void;
  onBack: () => void;
  onStarted: (job: string) => void;
}) {
  const machine = useMachine();
  const families = machine?.families ?? [];
  // Al crear, el backend dice si la carpeta del nombre ya existe: el paso no se da por bueno hasta cambiarlo.
  useNameCheck(mode === "proxy" ? p.name : c.name, mode !== "connect");
  const [i, setI] = useState(0);
  const [dir, setDir] = useState(1);
  const [cwd, setCwd] = useState(() => machine?.home || "/");
  const [sending, setSending] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const setCP = (x: Partial<CreateState>) => setC((s) => ({ ...s, ...x }));
  const setKP = (x: Partial<ConnectState>) => setK((s) => ({ ...s, ...x }));
  const setPP = (x: Partial<ProxyState>) => setP((s) => ({ ...s, ...x }));
  const go = (n: number) => {
    setDir(n > i ? 1 : -1);
    setI(n);
    setFailure(null);
  };

  const inspection = useInspect(mode === "connect" ? k.dir : null);
  const d = inspection.data;
  const isProxyDir = mode === "connect" && d?.kind === "proxy";

  // Al encontrar un proxy existente, se parte de lo que ya tiene configurado.
  useEffect(() => {
    const fp = d?.proxy;
    if (!fp) return;
    setP((x) => ({ ...x, forwarding: (fp.forwarding === "none" ? "legacy" : fp.forwarding) as ProxyState["forwarding"], online: fp.online, drop: [] }));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [d?.dir]);

  // Spigot y los jar propios no llevan los mismos datos; las versiones se cargan aquí para el resumen.
  const { list: versions } = useVersions(mode === "create" && c.sw !== "custom" ? c.sw : null);
  const createV = createServerV(c);
  const curVersion = versions?.find((v) => v.id === c.v);
  const createJava = c.sw === "custom" ? javaGuess(createV) : (curVersion?.java ?? javaGuess(createV));
  const createRun = runJava(c, createJava);

  // Al cambiar de versión de servidor, el rango de clientes vuelve a su valor por defecto.
  const sv = mode === "create" ? createV : mode === "connect" && d?.kind === "server" ? d.version : "";
  const prevSv = useRef("");
  useEffect(() => {
    if (!sv || !families.length || sv === prevSv.current) return;
    prevSv.current = sv;
    const fresh = defaultVia(sv, families);
    // Java vuelve a la recomendada de la versión nueva: la elegida para otra versión no aplica.
    if (mode === "create") setCP({ via: { ...fresh, on: c.via.on }, java: 0 });
    else setKP({ via: { ...fresh, on: !!d?.via } });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sv, families.length]);

  const createSoftware = c.sw === "custom" ? c.custom?.software || "paper" : c.sw;
  const via = mode === "create" ? c.via : k.via;
  const viaSw = mode === "create" ? createSoftware : (d?.software ?? "");
  const { plan: viaPlan } = useViaPlan(viaSw, sv, via.lo, via.hi, via.on && !!sv, mode === "create" ? createRun : 0);

  const steps: StepDef[] = useMemo(() => {
    if (mode === "proxy") {
      const members = membersOf(p);
      const plan = portPlan(members, p.takeover);
      return [
        { id: "psw", label: "Proxy", value: SW_NAME[p.sw], ok: true, body: <ProxySoftwareStep p={p} set={setPP} /> },
        { id: "members", label: "Servidores detrás", value: members.length ? members.map((s) => s.name).join(", ") : "Ninguno", ok: true, body: <MembersStep p={p} set={setPP} /> },
        { id: "conn", label: "Entrada", value: `:${plan.port}`, ok: !nameProblem(p.name), body: <ConnectionStep p={p} set={setPP} /> },
        {
          id: "sum",
          label: "Resumen",
          ok: proxyReady(p),
          body: (
            <>
              <StepHead title={`Crear ${p.name}`} sub="Revisa antes de empezar. Todo se puede cambiar después desde Red y Ajustes." />
              <Summary onEdit={go} rows={proxySummaryRows(p, setPP, undefined, { sw: 0, members: 1, conn: 2 })} />
            </>
          ),
        },
      ];
    }

    if (mode === "create") {
      const worldOk = c.world.mode === "new" || !!c.world.file;
      const resOk = !nameProblem(c.name) && c.port >= 1024 && c.port <= 65535 && c.eula && freeRam() >= 1 && c.ram <= freeRam();
      const swOk = c.sw !== "custom" || !!c.custom;
      const verOk = c.sw === "custom" ? !!c.customV : !!curVersion && (c.sw !== "spigot" || (!!curVersion.sources?.includes(c.source) && (c.source === "mirror" || !!machine?.git || !!machine?.helper)));
      const src = c.sw === "spigot" ? (c.source === "mirror" ? " · getbukkit.org" : " · BuildTools") : "";
      const disk = machine ? `${Math.round(machine.freeDiskMB / 1024)} GB libres en ${machine.serversDir}` : "";
      return [
        { id: "sw", label: "Software", value: c.sw === "custom" ? "Jar propio" : swName(c), ok: swOk, body: <SoftwareStep c={c} set={setCP} /> },
        { id: "ver", label: "Versión", value: createV || undefined, ok: verOk, body: <VersionStep c={c} set={setCP} /> },
        { id: "java", label: "Java", value: `Java ${createRun}`, ok: verOk, body: <JavaStep c={c} set={setCP} serverV={createV} recommended={createJava} /> },
        { id: "res", label: "Recursos", value: `${fmtGB(c.ram)} GB · :${c.port}`, ok: resOk, body: <ResourcesStep c={c} set={setCP} /> },
        { id: "world", label: "Mundo", value: c.world.mode === "new" ? "Nuevo" : (c.world.file?.name ?? "Importar"), ok: worldOk, body: <WorldStep c={c} set={setCP} /> },
        {
          id: "compat",
          label: "Otras versiones",
          value: c.via.on ? `${c.via.lo} a ${c.via.hi}` : "Solo " + (createV.split(".").slice(0, 2).join(".") || "la del servidor"),
          ok: true,
          body: (
            <CompatStep
              software={createSoftware}
              serverV={createV}
              via={c.via}
              setVia={(v) => setCP({ via: v })}
              java={createRun}
              recommended={createJava}
              onJava={(j) => {
                setCP({ java: j === createJava ? 0 : j });
                toast.success(`Ahora corre con Java ${j}`);
              }}
            />
          ),
        },
        {
          id: "sum",
          label: "Resumen",
          ok: swOk && verOk && resOk && worldOk,
          body: (
            <>
              <StepHead title={`Crear ${c.name}`} sub="Revisa antes de empezar. Todo se puede cambiar después desde Ajustes." />
              <Summary
                onEdit={go}
                rows={[
                  {
                    label: "Software",
                    value: c.sw === "custom" ? <span className="font-mono">{c.custom?.name}</span> : `${swName(c)} ${createV}${curVersion?.build ? ` · build ${curVersion.build}` : ""}${src}`,
                    step: 0,
                  },
                  { label: "Java", value: createRun === createJava ? javaLine(createRun) : <span className="text-warning">{javaLine(createRun)} · recomendada {createJava}</span>, step: 2 },
                  {
                    label: "Nombre y puerto",
                    value: (
                      <span>
                        {c.name} · <span className="num">{c.port}</span> · <span className="font-mono text-muted">{machine?.serversDir}/{slug(c.name)}</span>
                      </span>
                    ),
                    step: 3,
                  },
                  { label: "Memoria", value: `${fmtGB(c.ram)} GB${c.aikar ? " · flags de Aikar" : ""}${c.autostart ? " · enciende con la máquina" : ""}`, step: 3 },
                  { label: "Cuentas", value: c.online ? "Verificadas (online-mode)" : <span className="text-warning">Sin verificar (offline)</span>, step: 3 },
                  {
                    label: "Mundo",
                    value: c.world.mode === "new" ? `Nuevo${c.world.type !== "normal" ? ` · ${TYPES.find(([id]) => id === c.world.type)?.[1]}` : ""} · ${GM[c.world.gm]} · ${DIFF[c.world.diff]}${c.world.hardcore ? " · Extremo" : ""}${c.world.seed ? ` · semilla ${c.world.seed}` : ""}` : `Importado · ${c.world.file?.name}`,
                    step: 4,
                  },
                  { label: "Otras versiones", value: viaText(c.via, viaPlan), step: 5 },
                  ...(disk ? [{ label: "Disco", value: <span className="text-muted">{disk}</span> }] : []),
                ]}
              />
            </>
          ),
        },
      ];
    }

    // Conectar
    const blockers = connectBlockers(d, k);
    const observe = k.control === "observe" && !!d?.running;
    const needHelper = !observe && (!!d?.running || !!d?.move) && !machine?.helper;
    const ram = connectRam(d, k);
    const ramOk = observe || ram <= freeRam();
    const ctrlOk = !nameProblem(k.name) && ramOk && !needHelper;
    const head: StepDef[] = [
      { id: "dir", label: "Carpeta", value: k.dir?.split("/").pop(), ok: !!k.dir, body: <FolderStep k={k} set={setKP} cwd={cwd} setCwd={setCwd} /> },
      {
        id: "detect",
        label: "Detección",
        value: d?.kind ? `${SW_NAME[d.software] ?? d.software} ${d.version}`.trim() : undefined,
        ok: !!d && d.usable && !d.managed && (!!d.running || blockers.length === 0),
        body: <DetectStep k={k} set={setKP} inspection={inspection} />,
      },
      { id: "control", label: "Control", value: d?.running ? (k.control === "manage" ? "Administrar" : "Solo observar") : k.name || undefined, ok: ctrlOk && blockers.length === 0, body: d ? <ControlStep k={k} set={setKP} d={d} /> : null },
    ];
    const rows = d
      ? [
          { label: "Carpeta", value: <span className="font-mono">{d.dir}</span>, step: 0 },
          ...(d.move && !observe
            ? [
                {
                  label: "Se mueve a",
                  value: (
                    <span>
                      <span className="font-mono">
                        {machine?.serversDir}/{slug(k.name)}
                      </span>{" "}
                      <span className="text-muted">· queda un enlace en la ruta de antes</span>
                    </span>
                  ),
                  step: 0,
                },
              ]
            : []),
          { label: d.kind === "proxy" ? "Proxy" : "Servidor", value: `${SW_NAME[d.software] ?? d.software} ${d.version}`, step: 1 },
          { label: "Nombre", value: k.name, step: 2 },
          ...(!observe ? [{ label: "Java", value: javaLine(d.java) }] : []),
          ...(d.running ? [{ label: "Control", value: k.control === "manage" ? "UltraConsole lo administra · se reinicia una vez" : "Solo observar", step: 2 }] : []),
          ...(!observe
            ? [
                { label: "Memoria", value: ramOk ? `${fmtGB(ram)} GB · quedan ${fmtGB(freeRam() - ram)} GB libres` : <span className="text-danger">Usa {fmtGB(ram)} GB y solo quedan {fmtGB(freeRam())} GB sin asignar</span>, step: 2 },
                { label: "Respaldo previo", value: k.backup ? `Sí · ${humanBytes(d.size)}` : "No", step: 2 },
              ]
            : []),
          ...(k.fixes.length ? [{ label: "Cambios", value: k.fixes.map((f) => (f === "eula" ? "Aceptar EULA" : `Puerto ${k.port}`)).join(" · "), step: 1 }] : []),
        ]
      : [];

    if (isProxyDir && d) {
      const members = membersOf(p, d);
      return [
        ...head,
        ...(!observe ? [{ id: "match", label: "Servidores de la red", value: `${members.length} en esta máquina`, ok: true, body: <MatchStep p={p} set={setPP} d={d} /> }] : []),
        ...(!observe ? [{ id: "conn", label: "Entrada", value: `:${d.proxy?.port ?? d.port}`, ok: proxyReady(p, d), body: <ConnectionStep p={p} set={setPP} d={d} /> }] : []),
        {
          id: "sum",
          label: "Resumen",
          ok: ctrlOk && blockers.length === 0 && (observe || proxyReady(p, d)),
          body: (
            <>
              <StepHead title={`Conectar ${k.name}`} sub={observe ? "Queda en el panel tal como está." : "Los servidores de esta máquina se reinician para quedar detrás; los de otras máquinas siguen como están."} />
              <Summary onEdit={go} rows={[...rows, ...(!observe ? proxySummaryRows(p, setPP, d, { members: 3, conn: 4 }).filter((r) => r.label !== "Proxy") : [])]} />
            </>
          ),
        },
      ];
    }

    return [
      ...head,
      ...(!observe && d?.kind === "server"
        ? [
            {
              id: "compat",
              label: "Otras versiones",
              value: k.via.on ? `${k.via.lo} a ${k.via.hi}` : undefined,
              ok: true,
              body: <CompatStep software={d.software} serverV={d.version} via={k.via} setVia={(v) => setKP({ via: v })} installed={d.via} />,
            },
          ]
        : []),
      {
        id: "sum",
        label: "Resumen",
        ok: !!d && ctrlOk && blockers.length === 0,
        body: d ? (
          <>
            <StepHead title={`Conectar ${k.name}`} sub={observe ? "Queda en el panel tal como está; no se cambia nada de la carpeta." : "UltraConsole no cambia archivos del servidor salvo lo que marcaste."} />
            <Summary onEdit={go} rows={[...rows, ...(!observe && d.kind === "server" ? [{ label: "Otras versiones", value: viaText(k.via, viaPlan), step: 3 }] : [])]} />
          </>
        ) : null,
      },
    ];
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [mode, c, k, p, i, d, inspection.loading, inspection.error, machine, cwd, versions, viaPlan]);

  const step = steps[Math.min(i, steps.length - 1)];
  const last = i >= steps.length - 1;
  const canNext = step.ok && !sending;

  const submit = async () => {
    setSending(true);
    setFailure(null);
    try {
      let res: { job: string; server: string };
      if (mode === "create") {
        res = await api.post(nodeQS("/api/servers/create"), {
          software: c.sw,
          version: createV,
          source: c.sw === "spigot" ? c.source : "",
          jarUpload: c.sw === "custom" ? c.custom?.id : "",
          name: c.name.trim(),
          port: c.port,
          ramMB: Math.round(c.ram * 1024),
          aikar: c.aikar,
          autostart: c.autostart,
          eula: c.eula,
          online: c.online,
          world: { mode: c.world.mode, seed: c.world.seed.trim(), type: c.world.type, gamemode: c.world.gm, difficulty: c.world.diff, hardcore: c.world.hardcore, upload: c.world.file?.id ?? "" },
          via: c.via.on ? { lo: c.via.lo, hi: c.via.hi } : null,
          java: createRun === createJava ? 0 : createRun,
        });
      } else if (mode === "proxy") {
        res = await api.post(nodeQS("/api/servers/proxy"), {
          software: p.sw,
          name: p.name.trim(),
          members: p.members,
          takeover: p.takeover,
          forwarding: p.forwarding,
          ramMB: Math.round(p.ram * 1024),
          steal: p.steal ?? "",
          online: p.online,
          autostart: p.autostart,
        });
      } else {
        const observe = k.control === "observe" && !!d?.running;
        res = await api.post(nodeQS("/api/servers/connect"), {
          dir: d?.dir ?? k.dir,
          name: k.name.trim(),
          ramMB: Math.round(connectRam(d, k) * 1024),
          fixes: k.fixes,
          port: k.port,
          control: observe ? "observe" : "manage",
          backup: k.backup && !observe,
          warn: k.warn && !!d?.rcon,
          via: k.via.on && d?.kind === "server" ? { lo: k.via.lo, hi: k.via.hi } : null,
          network: isProxyDir && !observe ? { forwarding: p.forwarding, drop: p.drop, online: p.online, steal: "" } : null,
        });
      }
      void refreshServers();
      onStarted(res.job);
    } catch (e) {
      setFailure(messageOf(e));
      setSending(false);
    }
  };

  const next = () => {
    if (!canNext) return;
    if (last) void submit();
    else go(i + 1);
  };

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Enter" || e.shiftKey) return;
      const t = e.target as HTMLElement;
      if (t.closest("[role=listbox],[role=dialog],form") || t.tagName === "BUTTON") return;
      e.preventDefault();
      next();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });

  const finishLabel = mode === "create" ? "Crear servidor" : mode === "proxy" ? "Crear proxy" : isProxyDir ? "Conectar proxy" : "Conectar servidor";

  return (
    <div className="mx-auto grid w-full max-w-[1080px] flex-1 grid-cols-[220px_minmax(0,1fr)] gap-14 px-8 pt-10">
      <aside className="sticky top-10 self-start">
        <button onClick={onBack} className="mb-7 flex items-center gap-1.5 text-[13px] text-subtle transition-colors hover:text-foreground">
          <IconArrowLeft className="size-3.5" />
          {mode === "create" ? "Crear un servidor" : mode === "proxy" ? "Crear un proxy" : "Conectar existente"}
        </button>
        <ol className="relative flex flex-col">
          <span className="absolute top-3 bottom-3 left-[11px] w-px bg-line" />
          <motion.span
            className="absolute top-3 left-[11px] w-px origin-top bg-accent"
            initial={false}
            animate={{ height: `calc(${(i / Math.max(1, steps.length - 1)) * 100}% - ${(i / Math.max(1, steps.length - 1)) * 24}px)` }}
            transition={{ duration: 0.35, ease: EASE }}
          />
          {steps.map((s, n) => {
            const done = n < i;
            const cur = n === i;
            const reachable = n < i || steps.slice(0, n).every((x) => x.ok);
            return (
              <li key={s.id}>
                <button type="button" disabled={!reachable || sending} onClick={() => go(n)} className="group relative flex w-full items-start gap-3 py-2 text-left disabled:cursor-default">
                  <span
                    className={`relative z-10 grid size-[23px] shrink-0 place-items-center rounded-full border text-[11px] transition-colors duration-200 ${
                      cur ? "border-accent bg-background text-accent-text" : done ? "border-accent bg-accent text-white" : "border-line-strong bg-background text-subtle"
                    }`}
                  >
                    <AnimatePresence mode="wait" initial={false}>
                      {done ? (
                        <motion.span key="d" initial={{ scale: 0 }} animate={{ scale: 1 }} exit={{ scale: 0 }} transition={{ duration: 0.18, ease: EASE }}>
                          <IconCheck className="size-3" stroke={3} />
                        </motion.span>
                      ) : (
                        <motion.span key="n" className="num" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }}>
                          {n + 1}
                        </motion.span>
                      )}
                    </AnimatePresence>
                  </span>
                  <span className="min-w-0 pt-[3px]">
                    <span className={`block text-[13px] transition-colors ${cur ? "font-medium text-foreground" : done ? "text-muted group-hover:text-foreground" : "text-subtle"}`}>{s.label}</span>
                    <AnimatePresence initial={false}>
                      {s.value && (done || cur) && (
                        <motion.span initial={{ opacity: 0, height: 0 }} animate={{ opacity: 1, height: "auto" }} exit={{ opacity: 0, height: 0 }} transition={{ duration: 0.2, ease: EASE }} className="block truncate text-xs text-subtle">
                          {s.value}
                        </motion.span>
                      )}
                    </AnimatePresence>
                  </span>
                </button>
              </li>
            );
          })}
        </ol>
      </aside>

      <section className="flex min-w-0 flex-col pb-10">
        <div className="relative max-w-[680px] flex-1">
          <AnimatePresence mode="wait" initial={false} custom={dir}>
            <motion.div
              key={`${mode}-${step.id}`}
              custom={dir}
              variants={{
                enter: (x: number) => ({ opacity: 0, x: x * 18 }),
                center: { opacity: 1, x: 0 },
                exit: (x: number) => ({ opacity: 0, x: x * -18 }),
              }}
              initial="enter"
              animate="center"
              exit="exit"
              transition={{ duration: 0.2, ease: EASE }}
            >
              {step.body}
            </motion.div>
          </AnimatePresence>
        </div>
        <div className="sticky bottom-0 mt-8 max-w-[680px] border-t border-line bg-background py-5">
          <AnimatePresence initial={false}>
            {failure && (
              <motion.p initial={{ opacity: 0, height: 0 }} animate={{ opacity: 1, height: "auto" }} exit={{ opacity: 0, height: 0 }} className="mb-4 flex items-start gap-2 text-[13px] text-danger">
                <IconAlertTriangle className="mt-0.5 size-4 shrink-0" />
                {failure}
              </motion.p>
            )}
          </AnimatePresence>
          <div className="flex items-center justify-between">
            <Button variant="secondary" isDisabled={sending} onPress={() => (i === 0 ? onBack() : go(i - 1))}>
              Atrás
            </Button>
            <div className="flex items-center gap-4">
              <span className="num text-xs text-subtle">
                {i + 1} de {steps.length}
              </span>
              <Button variant="primary" isDisabled={!canNext} onPress={next} className="min-w-32">
                {sending ? (
                  <>
                    <Spinner size="sm" className="size-3.5" /> Empezando…
                  </>
                ) : last ? (
                  finishLabel
                ) : (
                  "Continuar"
                )}
              </Button>
            </div>
          </div>
        </div>
      </section>
    </div>
  );
}

/* ======================= Trabajo en curso ======================= */

function StageRow({ s, n }: { s: JobStage; n: number }) {
  return (
    <motion.li
      initial={{ opacity: 0, x: -6 }}
      animate={{ opacity: s.state === "wait" || s.state === "skip" ? 0.45 : 1, x: 0 }}
      transition={{ delay: n * 0.03, duration: 0.25, ease: EASE }}
      className="flex min-h-10 items-center gap-3 py-1.5 text-[13px]"
    >
      <span className="grid size-4 shrink-0 place-items-center">
        {s.state === "wait" || s.state === "skip" ? <span className="size-1.5 rounded-full bg-[#333]" /> : s.state === "run" ? <Spinner size="sm" className="size-4" /> : <StateIcon state={s.state === "ok" ? "ok" : "error"} />}
      </span>
      <span className={`min-w-0 flex-1 ${s.state === "run" ? "text-foreground" : s.state === "ok" ? "text-muted" : s.state === "fail" ? "text-danger" : "text-subtle"}`}>
        {s.label}
        {s.state === "skip" && <span className="text-subtle"> · no hizo falta</span>}
      </span>
      {s.detail && s.state !== "skip" && <span className={`num max-w-[45%] truncate text-right text-xs ${s.state === "fail" ? "text-danger" : "text-subtle"}`}>{s.detail}</span>}
    </motion.li>
  );
}

function LogBox({ lines }: { lines: string[] }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    ref.current?.scrollTo({ top: ref.current.scrollHeight });
  }, [lines]);
  return (
    <motion.div initial={{ opacity: 0, height: 0 }} animate={{ opacity: 1, height: 260 }} transition={{ duration: 0.3, ease: EASE }} className="mt-4 overflow-hidden rounded-lg border border-line bg-[#0c0c0c]">
      <div ref={ref} className="h-full overflow-y-auto px-4 py-3 font-mono text-[12px] leading-[1.7] text-[#cfcfcf]">
        {lines.map((l, n) => (
          <div key={n} className={`whitespace-pre-wrap break-all ${/Done \(|Listening on/.test(l) ? "text-success" : /ERROR|Exception|FATAL/.test(l) ? "text-danger" : ""}`}>
            {l}
          </div>
        ))}
      </div>
    </motion.div>
  );
}

function JobScreen({ id, onRetry, onLost }: { id: string; onRetry: () => void; onLost: () => void }) {
  const { job, error } = useJob(id);
  const servers = useServers();
  const server = job ? servers.find((s) => s.id === job.serverId) : undefined;

  useEffect(() => {
    if (job?.done) void refreshServers();
  }, [job?.done]);

  if (!job)
    return (
      <div className="mx-auto flex w-full max-w-[680px] flex-col px-8 pt-16">
        {error ? (
          <>
            <h1 className="text-[22px] font-semibold tracking-tight">No se encontró ese proceso</h1>
            <p className="mt-2 text-[14px] text-muted">{error} Si el panel se reinició mientras corría, el servidor aparece en la lista con su estado.</p>
            <div className="mt-6 flex gap-2">
              <Button variant="primary" onPress={() => navigate("/servidores")}>
                Ver servidores
              </Button>
              <Button variant="secondary" onPress={onLost}>
                Empezar otro
              </Button>
            </div>
          </>
        ) : (
          <p className="flex items-center gap-2 text-[13px] text-subtle">
            <Spinner size="sm" className="size-3.5" /> Cargando…
          </p>
        )}
      </div>
    );

  const total = job.stages.filter((s) => s.state !== "skip").length || 1;
  const doneCount = job.stages.filter((s) => s.state === "ok").length;
  const running = job.stages.find((s) => s.state === "run");
  const overall = job.done ? 1 : Math.min(1, (doneCount + (running?.progress ?? 0)) / total);

  return (
    <div className="mx-auto flex w-full max-w-[680px] flex-col px-8 pt-16 pb-16">
      <AnimatePresence mode="wait" initial={false}>
        {job.done && !job.error ? (
          <Done key="done" job={job} />
        ) : job.done && job.error ? (
          <Failed key="fail" job={job} canDelete={!!server} onRetry={onRetry} />
        ) : (
          <motion.div key="run" exit={{ opacity: 0, y: -8 }} transition={{ duration: 0.2, ease: EASE }}>
            <h1 className="text-[26px] font-semibold tracking-tight">{job.title}</h1>
            <p className="mt-2 text-[13px] text-subtle">Puedes cerrar esta página: el proceso sigue en la máquina y el servidor aparece en la lista con su avance.</p>
            <div className="mt-5 h-[3px] overflow-hidden rounded-full bg-[#1a1a1a]">
              <motion.div className="h-full bg-accent" animate={{ width: `${overall * 100}%` }} transition={{ duration: 0.4, ease: "easeOut" }} />
            </div>
            <ol className="mt-7 flex flex-col">
              {job.stages.map((s, n) => (
                <StageRow key={s.key} s={s} n={n} />
              ))}
            </ol>
            {!!job.log?.length && <LogBox lines={job.log} />}
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  );
}

function Failed({ job, canDelete, onRetry }: { job: Job; canDelete: boolean; onRetry: () => void }) {
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const created = job.kind === "create" || job.kind === "proxy" || job.kind === "clone";
  const retry = async () => {
    setBusy(true);
    setErr(null);
    try {
      // Si quedó registrado a medias se quita, para poder volver a usar el nombre. Solo se borran archivos de lo que creó el panel.
      if (canDelete) await removeServer(job.serverId, created);
      onRetry();
    } catch (e) {
      setErr(messageOf(e));
      setBusy(false);
    }
  };
  return (
    <motion.div initial={{ opacity: 0, y: 8 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.3, ease: EASE }}>
      <span className="grid size-12 place-items-center rounded-xl border border-danger/40 bg-danger/10 text-danger">
        <IconAlertTriangle className="size-6" />
      </span>
      <h1 className="mt-6 text-[26px] font-semibold tracking-tight">No se pudo terminar</h1>
      <p className="mt-2 text-[14px] text-danger">{job.error}</p>
      <ol className="mt-6 flex flex-col">
        {job.stages.map((s, n) => (
          <StageRow key={s.key} s={s} n={n} />
        ))}
      </ol>
      {!!job.log?.length && <LogBox lines={job.log} />}
      {err && <p className="mt-4 text-[13px] text-danger">{err}</p>}
      <div className="mt-8 flex flex-wrap gap-2">
        <Button variant="primary" isDisabled={busy} onPress={() => void retry()}>
          {busy ? <Spinner size="sm" className="size-3.5" /> : null}
          {canDelete ? (created ? "Borrar y volver al asistente" : "Quitar del panel y volver al asistente") : "Volver al asistente"}
        </Button>
        {canDelete && (
          <Button
            variant="secondary"
            isDisabled={busy}
            onPress={() => {
              setLastServer(job.serverId);
              navigate(serverPath(job.serverId));
            }}
          >
            Abrir el servidor
          </Button>
        )}
      </div>
      {canDelete && !created && <p className="mt-3 text-xs text-subtle">Quitarlo del panel no borra la carpeta del servidor.</p>}
    </motion.div>
  );
}

function Done({ job }: { job: Job }) {
  const s = getServer(job.serverId);
  const port = job.result?.port ?? s?.port ?? 25565;
  const observe = s?.control === "observe";
  const isProxy = s?.kind === "proxy";
  const manual = job.result?.manual;
  const name = s?.name ?? job.title.replace(/^(Creando|Conectando)\s+/, "");
  const [copied, setCopied] = useState(false);
  return (
    <motion.div initial={{ opacity: 0, y: 8 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.35, ease: EASE }}>
      <DoneMark />
      <h1 className="mt-6 text-[26px] font-semibold tracking-tight">{observe ? `${name} conectado` : `${name} está en línea`}</h1>
      {s && (
        <p className="mt-2 text-[14px] text-muted">
          {s.sw} {s.v}
          {!observe && ` · ${fmtGB(s.ram)} GB`}
          {isProxy && s.net && ` · reenvío ${FORWARDING[s.net.forwarding].label}`}
        </p>
      )}
      <Address port={port} label={isProxy ? "Dirección de la red" : "Dirección para entrar"} />
      {job.result?.symlink && job.result.dir && (
        <p className="mt-3 text-xs leading-relaxed text-subtle">
          La carpeta quedó en <span className="font-mono text-muted">{job.result.dir}</span>. En la ruta de antes hay un enlace que apunta ahí.
        </p>
      )}
      {manual && manual.servers.length > 0 && (
        <div className="mt-3 rounded-lg border border-[#f2b72c]/25 bg-[#f2b72c]/[0.05] px-4 py-3 text-[13px]">
          <p className="text-warning">Falta en {manual.servers.join(", ")}</p>
          <p className="mt-1 break-all text-muted">
            {manual.forwarding === "modern" ? "config/paper-global.yml → proxies.velocity.secret" : "plugins/BungeeGuard/config.yml → allowed-tokens"}: <span className="font-mono text-foreground">{manual.secret}</span>
          </p>
        </div>
      )}
      <div className="mt-8 flex gap-2">
        <Button
          variant="primary"
          onPress={() => {
            setLastServer(job.serverId);
            navigate(serverPath(job.serverId));
          }}
        >
          Ir al panel
        </Button>
        <Button
          variant="secondary"
          onPress={() => {
            setLastServer(job.serverId);
            navigate(serverPath(job.serverId, isProxy ? "/red" : "/consola"));
          }}
        >
          {isProxy ? "Ver la red" : "Abrir consola"}
        </Button>
        {manual?.secret && (
          <Button
            variant="ghost"
            onPress={() => {
              void navigator.clipboard?.writeText(manual.secret);
              setCopied(true);
              setTimeout(() => setCopied(false), 1400);
            }}
          >
            {copied ? "Copiado" : `Copiar ${manual.forwarding === "modern" ? "secreto" : "token"}`}
          </Button>
        )}
      </div>
    </motion.div>
  );
}

function DoneMark() {
  return (
    <motion.svg viewBox="0 0 48 48" className="size-12" initial={{ scale: 0.8, opacity: 0 }} animate={{ scale: 1, opacity: 1 }} transition={{ duration: 0.35, ease: EASE }}>
      <rect x="1" y="1" width="46" height="46" rx="12" fill="#0f2a20" stroke="#199E70" strokeOpacity="0.4" />
      <motion.path d="M15 24.5l6 6 12-13" fill="none" stroke="#3DD68C" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round" initial={{ pathLength: 0 }} animate={{ pathLength: 1 }} transition={{ delay: 0.15, duration: 0.4, ease: EASE }} />
    </motion.svg>
  );
}

function Address({ port, label }: { port: number; label: string }) {
  const [copied, setCopied] = useState(false);
  const addr = publicAddress(port);
  return (
    <div className="mt-7 flex items-center justify-between rounded-lg border border-line bg-surface px-4 py-3">
      <span>
        <span className="block text-xs text-subtle">{label}</span>
        <span className="mt-0.5 block font-mono text-[14px]">{addr}</span>
      </span>
      <button
        type="button"
        onClick={() => {
          void navigator.clipboard?.writeText(addr);
          setCopied(true);
          setTimeout(() => setCopied(false), 1400);
        }}
        className="flex h-8 items-center gap-1.5 rounded-md px-2.5 text-[13px] text-muted transition-colors hover:bg-[#1a1a1a] hover:text-foreground"
      >
        <AnimatePresence mode="wait" initial={false}>
          <motion.span key={copied ? "y" : "n"} initial={{ opacity: 0, y: 4 }} animate={{ opacity: 1, y: 0 }} exit={{ opacity: 0, y: -4 }} transition={{ duration: 0.15 }} className="flex items-center gap-1.5">
            {copied ? <IconCheck className="size-4 text-success" /> : <IconCopy className="size-4" />}
            {copied ? "Copiada" : "Copiar"}
          </motion.span>
        </AnimatePresence>
      </button>
    </div>
  );
}
