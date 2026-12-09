import { useSyncExternalStore } from "react";
import { api } from "./api";
import type { ServerState } from "./server";

/* Registro de servidores del panel. Lo manda el backend (/api/servers); aquí se guarda lo último que respondió
   y se vuelve a pedir cada pocos segundos mientras haya sesión. */

export type ServerInfo = {
  id: string;
  name: string;
  /** Nombre del software para mostrar: Paper, Velocity… */
  sw: string;
  v: string;
  port: number;
  /** Memoria asignada en GB. */
  ram: number;
  dir: string;
  state: ServerState;
  players: number;
  maxPlayers: number;
  cpu: number;
  issues: number;
  addedAt: number;
  /** Cómo llegó al panel. */
  setup?: ServerSetup;
  /** "proxy" para Velocity y BungeeCord; sin valor es un servidor de juego. */
  kind?: "proxy";
  /** Interfaz en la que escucha: todas (0.0.0.0, se puede entrar desde fuera) o solo esta máquina. */
  bind?: "public" | "local";
  /** Proxy que tiene a este servidor detrás. */
  behind?: string;
  /** Solo proxies: la red que reparte. */
  net?: ProxyNet;
  /** Instalándose, listo o con la instalación fallida. */
  status?: "installing" | "ready" | "failed";
  error?: string;
  /** "observe": corre fuera de UltraConsole y solo se mira. */
  control?: "manage" | "observe";
  /** Trabajo en curso (instalación, conexión). */
  job?: string;
  software?: string;
  java?: number;
  build?: string;
  autostart?: boolean;
  /** Se cayó y systemd dejó de reintentar. */
  crashed?: boolean;
  /** Jugadores conectados según la lista del juego. */
  names?: string[];
  /** Proxy: en qué servidor de la red está cada jugador. */
  where?: Record<string, string>;
  whitelist?: boolean;
  memMB?: number;
  since?: number;
  /** TPS del backend: "unsupported" si el software no trae el comando tps (un jar propio). */
  ticks?: Ticks;
  tps?: number;
  mspt?: number;
  /** Máquina con agente donde vive; sin valor, la del panel. */
  node?: NodeRef;
};
export type NodeRef = { id: string; name: string; online: boolean; ip?: string };
export type Ticks = "ok" | "pending" | "unsupported";

/**
 * Modos de reenvío de la IP y la cuenta del jugador hacia los servidores de atrás.
 * modern: secreto de Velocity, el backend rechaza a quien no lo traiga (Paper 1.13+).
 * bungeeguard: el modo de BungeeCord más un token que revisa el plugin BungeeGuard.
 * legacy: el de BungeeCord, sin comprobación; cualquiera que llegue al puerto puede hacerse pasar por otro.
 */
export type Forwarding = "modern" | "bungeeguard" | "legacy" | "none";

export type Backend = {
  /** Nombre en velocity.toml / config.yml. */
  name: string;
  /** Servidor del panel en esta misma máquina. Sin valor: está en otra máquina. */
  serverId?: string;
  host: string;
  port: number;
  /** Otra máquina: quien administra ese equipo confirmó que su firewall solo deja pasar al proxy. */
  firewall?: boolean;
  /** Otra máquina: última prueba de conexión desde el proxy. */
  reach?: { ok: boolean; ms: number; at: number };
};

export type ProxyNet = {
  forwarding: Forwarding;
  /** Secreto de reenvío o token de BungeeGuard. */
  secret: string;
  backends: Backend[];
  /** Orden en que se intenta meter a quien entra (y a dónde cae si su servidor se apaga). */
  try: string[];
  hosts: { domain: string; to: string }[];
  onlineMode: boolean;
  motd: string;
  /** Jugadores máximos que se muestran en la lista del juego. */
  showMax: number;
  /** BungeeCord: cambios escritos en config.yml que esperan un reinicio del proxy. */
  pending?: string[];
  /** BungeeCord: orden de entrada que sigue usando el proxy en marcha mientras haya cambios pendientes. */
  live?: string[];
};

export type ServerSetup = {
  origin: "created" | "connected";
  build: number | string;
  java: number;
  aikar: boolean;
  autostart: boolean;
  via: { name: string; version: string }[];
  /** Solo al crear. */
  world?: { mode: "new" | "import"; seed: string; type: string; difficulty?: string; gamemode?: string; diff?: string; gm?: string; hardcore: boolean; file?: string };
  /** Solo al conectar: lo que se encontró en la carpeta. */
  found?: { plugins: number; worlds: string[]; worldSize: string; backup: boolean; maxPlayers: number };
  /** Solo al conectar: dónde estaba la carpeta. */
  from?: string;
  source?: string;
};

export const SW_NAME: Record<string, string> = { paper: "Paper", purpur: "Purpur", folia: "Folia", spigot: "Spigot", velocity: "Velocity", bungeecord: "BungeeCord", fabric: "Fabric", vanilla: "Vanilla", custom: "Jar propio" };

/** Lo que responde /api/servers por cada servidor. */
type View = {
  id: string;
  name: string;
  kind: "server" | "proxy";
  software: string;
  version: string;
  build: string;
  dir: string;
  java: number;
  ramMB: number;
  port: number;
  autostart: boolean;
  control: "manage" | "observe";
  status: "installing" | "ready" | "failed";
  error?: string;
  origin: string;
  meta: { setup?: ServerSetup; net?: ProxyNet | null; bind?: "public" | "local"; behind?: string; maxPlayers?: number };
  createdAt: number;
  state: ServerState;
  crashed?: boolean;
  players: number;
  maxPlayers: number;
  names?: string[];
  where?: Record<string, string>;
  whitelist?: boolean;
  cpu: number;
  memMB: number;
  since?: number;
  job?: string;
  ticks?: Ticks;
  tps?: number;
  mspt?: number;
  node?: NodeRef;
};

const LAST = "uc-last-server";

/** Red de un proxy con todas sus listas presentes (las guardadas antes podían venir como null). */
function normNet(n?: ProxyNet | null): ProxyNet | undefined {
  if (!n) return undefined;
  return { ...n, backends: n.backends ?? [], try: n.try ?? [], hosts: n.hosts ?? [] };
}

function toInfo(v: View, prev?: ServerInfo): ServerInfo {
  const meta = v.meta ?? {};
  const setup = meta.setup ? { ...meta.setup, via: meta.setup.via ?? [], ...(meta.setup.found ? { found: { ...meta.setup.found, worlds: meta.setup.found.worlds ?? [] } } : {}) } : undefined;
  return {
    id: v.id,
    name: v.name,
    sw: SW_NAME[v.software] ?? v.software,
    software: v.software,
    v: v.version,
    build: v.build,
    port: v.port,
    ram: Math.round((v.ramMB / 1024) * 10) / 10,
    dir: v.dir,
    state: v.state,
    crashed: v.crashed,
    players: v.players,
    maxPlayers: v.maxPlayers || meta.maxPlayers || meta.setup?.found?.maxPlayers || 20,
    names: v.names ?? [],
    where: v.where ?? {},
    whitelist: !!v.whitelist,
    cpu: Math.round(v.cpu),
    memMB: v.memMB,
    ticks: v.ticks,
    tps: v.tps,
    mspt: v.mspt,
    since: v.since,
    issues: prev?.issues ?? 0,
    addedAt: v.createdAt,
    setup,
    kind: v.kind === "proxy" ? "proxy" : undefined,
    bind: meta.bind,
    behind: meta.behind,
    net: normNet(meta.net),
    status: v.status,
    error: v.error,
    control: v.control,
    job: v.job,
    java: v.java,
    autostart: v.autostart,
    node: v.node,
  };
}

let servers: ServerInfo[] = [];
let loaded = false;
const subs = new Set<() => void>();
const notify = () => subs.forEach((f) => f());
const sub = (f: () => void) => (subs.add(f), () => subs.delete(f));

export const useServers = () => useSyncExternalStore(sub, () => servers);
/** true cuando ya llegó la primera respuesta del backend. */
export const useServersLoaded = () => useSyncExternalStore(sub, () => loaded);
export const getServers = () => servers;
export const getServer = (id: string) => servers.find((s) => s.id === id);

/** Vuelve a pedir la lista al backend. */
export async function refreshServers() {
  try {
    const list = await api.get<View[]>("/api/servers");
    servers = list.map((v) => toInfo(v, servers.find((s) => s.id === v.id)));
    loaded = true;
    notify();
  } catch {
    /* sin sesión o sin conexión: se queda lo último */
  }
  return servers;
}

let timer = 0;
/** Mantiene la lista al día mientras el panel esté abierto. */
export function watchServers() {
  if (timer) return;
  void refreshServers();
  void loadMachine();
  timer = window.setInterval(() => {
    if (document.visibilityState === "visible") void refreshServers();
  }, 3000);
}
export function stopWatching() {
  window.clearInterval(timer);
  timer = 0;
  servers = [];
  loaded = false;
  notify();
}

/** Cambios que solo vive la interfaz (estado mientras se espera al backend) más los que se guardan. */
export function updateServer(id: string, p: Partial<ServerInfo>): Promise<void> {
  const cur = servers.find((s) => s.id === id);
  if (!cur || Object.entries(p).every(([k, v]) => cur[k as keyof ServerInfo] === v)) return Promise.resolve();
  servers = servers.map((s) => (s.id === id ? { ...s, ...p } : s));
  notify();
  // Lo que se guarda en el backend: nombre, memoria, encendido automático y lo de la red.
  const body: Record<string, unknown> = {};
  if (p.name !== undefined && p.name !== cur.name) body.name = p.name;
  if (p.ram !== undefined && p.ram !== cur.ram) body.ramMB = Math.round(p.ram * 1024);
  if (p.autostart !== undefined) body.autostart = p.autostart;
  const meta: Record<string, unknown> = {};
  if ("net" in p) meta.net = p.net ?? null;
  if ("behind" in p) meta.behind = p.behind ?? null;
  if ("bind" in p) meta.bind = p.bind ?? null;
  if ("maxPlayers" in p) meta.maxPlayers = p.maxPlayers;
  if (Object.keys(meta).length) body.meta = meta;
  if (!Object.keys(body).length) return Promise.resolve();
  // Si el backend no acepta el cambio, la próxima lectura deja todo como estaba.
  const req = api.patch(`/api/servers/${encodeURIComponent(id)}`, body).then(() => undefined).finally(refreshServers);
  req.catch(() => undefined);
  return req;
}

/** Agrega al registro local mientras llega la respuesta del backend. */
export function addServer(s: Omit<ServerInfo, "addedAt" | "cpu" | "issues" | "players"> & Partial<ServerInfo>) {
  const full: ServerInfo = { cpu: 0, issues: 0, players: 0, addedAt: Date.now(), ...s };
  servers = [...servers.filter((x) => x.id !== s.id), full];
  notify();
  void refreshServers();
  return full;
}

/** Quita un servidor del panel. Con `files` borra también su carpeta. */
/** Borra el servidor y su carpeta. Pide el código de 2FA o la contraseña. */
export async function destroyServer(id: string, proof: { code?: string; password?: string }) {
  await api.post(`/api/servers/${encodeURIComponent(id)}/destroy`, proof);
  servers = servers.filter((s) => s.id !== id);
  if (localStorage.getItem(LAST) === id) localStorage.removeItem(LAST);
  notify();
  void refreshServers();
}

export async function removeServer(id: string, files = false) {
  await api.del(`/api/servers/${encodeURIComponent(id)}${files ? "?files=1" : ""}`);
  servers = servers.filter((s) => s.id !== id);
  if (localStorage.getItem(LAST) === id) localStorage.removeItem(LAST);
  notify();
  void refreshServers();
}

export type PowerAction = "start" | "stop" | "restart" | "kill";
/** Enciende, apaga o reinicia. El estado nuevo llega con la próxima lectura. */
export async function power(id: string, action: PowerAction) {
  const pending: Record<PowerAction, ServerState> = { start: "starting", stop: "stopping", restart: "restarting", kill: "stopping" };
  const cur = getServer(id);
  if (cur) updateServer(id, { state: pending[action] });
  try {
    const v = await api.post<View>(`/api/servers/${encodeURIComponent(id)}/power`, { action });
    servers = servers.map((s) => (s.id === id ? toInfo(v, s) : s));
    if (servers.find((s) => s.id === id)?.state === "offline" && action !== "stop" && action !== "kill") {
      servers = servers.map((s) => (s.id === id ? { ...s, state: pending[action] } : s));
    }
    notify();
  } catch (e) {
    if (cur) updateServer(id, { state: cur.state });
    throw e;
  }
}

export const lastServerId = () => {
  const l = localStorage.getItem(LAST);
  return l && getServer(l) ? l : servers[0]?.id;
};
export const setLastServer = (id: string) => localStorage.setItem(LAST, id);

/** Identificador para la URL a partir del nombre (el mismo que calcula el backend). */
export const slug = (name: string) =>
  name
    .toLowerCase()
    .normalize("NFD")
    .replace(/[̀-ͯ]/g, "")
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-|-$/g, "")
    .slice(0, 40)
    .replace(/-$/, "") || "servidor";

export const serverPath = (id: string, section = "/") => `/s/${id}${section === "/" ? "" : section}`;

/** Tono por servidor, estable según su id. */
export function serverColor(id: string) {
  const pal = ["#3987E5", "#199E70", "#B69CF2", "#F2B72C", "#D95926", "#5FD1A8"];
  let h = 0;
  for (const c of id) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  return pal[h % pal.length];
}

/* ---------- Máquina ---------- */

export type Machine = {
  host: string;
  ip: string;
  os: string;
  cores: number;
  ramMB: number;
  reservedMB: number;
  diskMB: number;
  freeDiskMB: number;
  serversDir: string;
  java: number[];
  git: boolean;
  helper: boolean;
  ports: Record<string, string>;
  families: string[];
  home: string;
};

/* Máquina donde trabaja el asistente de "Nuevo servidor": "" es la del panel, si no el id de una máquina con agente.
   Las llamadas de la máquina (puertos, carpetas, subidas, crear) llevan ?node= y el panel las reenvía allá. */
let target = "";
export const getTarget = () => target;
export const onTarget = (s: Pick<ServerInfo, "node">) => (s.node?.id ?? "") === target;
export function nodeQS(path: string) {
  return target ? `${path}${path.includes("?") ? "&" : "?"}node=${encodeURIComponent(target)}` : path;
}
export async function setTarget(id: string) {
  if (id === target) return machine;
  target = id;
  machine = null;
  msubs.forEach((f) => f());
  return loadMachine();
}

/** Datos de la máquina en GB, para lo que ya los usaba así. Se rellena con /api/machine. */
export const MACHINE = { ramGB: 0, reservedGB: 0, cores: 0, diskGB: 0, freeDiskGB: 0, os: "", host: "", ip: "" };
let machine: Machine | null = null;
const msubs = new Set<() => void>();

export async function loadMachine() {
  try {
    const m = await api.get<Machine>(nodeQS("/api/machine"));
    machine = { ...m, java: m.java ?? [], families: m.families ?? [], ports: m.ports ?? {} };
    Object.assign(MACHINE, {
      ramGB: Math.round(machine.ramMB / 1024),
      reservedGB: Math.round(machine.reservedMB / 1024),
      cores: machine.cores,
      diskGB: Math.round(machine.diskMB / 1024),
      freeDiskGB: Math.round(machine.freeDiskMB / 1024),
      os: machine.os,
      host: machine.host,
      ip: machine.ip,
    });
    msubs.forEach((f) => f());
    notify();
  } catch {
    /* se reintenta en la próxima carga */
  }
  return machine;
}
export const useMachine = () =>
  useSyncExternalStore(
    (f) => (msubs.add(f), () => msubs.delete(f)),
    () => machine,
  );
export const getMachine = () => machine;

export const assignedRam = (list = servers.filter(onTarget)) => list.filter((s) => s.control !== "observe").reduce((a, s) => a + s.ram, 0);
/** GB sin asignar (enteros): la memoria de la máquina menos la reservada al sistema y la de los servidores. */
export const freeRam = (list = servers.filter(onTarget)) => Math.max(0, Math.floor(MACHINE.ramGB - MACHINE.reservedGB - assignedRam(list)));

/** Cantidad en GB con el separador decimal del navegador, el mismo que usa el campo numérico. */
const gbFmt = new Intl.NumberFormat(undefined, { maximumFractionDigits: 2, useGrouping: false });
export const fmtGB = (n: number) => gbFmt.format(Math.round(n * 100) / 100);
