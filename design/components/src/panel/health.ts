import { useEffect, useMemo, useSyncExternalStore } from "react";
import { toast } from "@heroui/react";
import { duration, last, onlineTargets, useServer } from "./server";
import { MACHINE, fmtGB, freeRam, getServer, updateServer, type ServerInfo } from "./servers";
import { FORWARDING, PLACE, exposure, placeOf, publicAddress, signed, worstExposure } from "./network";
import { api } from "./api";
import { getMe, hasTwofa, useMe } from "./auth";
import { fillGaps, useGC, type GCStats } from "./gc";

/* Comprobaciones de salud del servidor. Las vivas salen del estado del servidor; el resto, de lo que el panel
   lee de su carpeta, de systemd y del equipo (GET /api/servers/{id}/health). */

export type HStatus = "ok" | "warn" | "error" | "na";
export type Cat = "rendimiento" | "red" | "memoria" | "estabilidad" | "host" | "plugins" | "respaldos" | "config" | "panel";
export type Source = "Proceso" | "Archivos" | "Consola" | "spark" | "Internet" | "Panel";
export type Every = "30 s" | "5 min" | "Diario";

export const CATS: Record<Cat, string> = {
  rendimiento: "Rendimiento",
  red: "Red",
  memoria: "Memoria y Java",
  estabilidad: "Estabilidad",
  host: "Equipo",
  plugins: "Plugins",
  respaldos: "Respaldos",
  config: "Seguridad",
  panel: "Panel",
};

export type Series = { data: number[]; fmt: (v: number) => string; lo: number; hi: number; threshold?: { value: number; label: string }; span?: string; step?: number };
export type Action = { label: string; to?: string; toast?: string };
export type Check = {
  id: string;
  cat: Cat;
  title: string;
  status: HStatus;
  value: string;
  detail?: string;
  why: string;
  source: Source;
  every: Every;
  checkedAt: number;
  series?: Series;
  action?: Action;
};

/* ---- Umbrales (se editan en Ajustes) ---- */
export type Thresholds = { tps: number; mspt: number; heap: number; disk: number; backupH: number };
export const DEFAULT_THRESHOLDS: Thresholds = { tps: 18, mspt: 45, heap: 85, disk: 85, backupH: 24 };

/* ---- Datos del servidor ---- */
export type HealthFacts = {
  at: number;
  diskTotal: number;
  diskFree: number;
  swapTotalMB: number;
  swapUsedMB: number;
  iowait?: number;
  load: number;
  cores: number;
  java?: string;
  javaMajor: number;
  javaNeed: number;
  aikar: boolean;
  restarts: number;
  crashes: { name: string; at: number; reason?: string }[];
  keepUp: number;
  keepUpAt?: number;
  keepUpMs?: number;
  logErrors: number;
  pluginErrors: { name: string; count: number }[];
  pluginErrorSample?: string;
  pluginsSupported: boolean;
  failed: { name: string; detail?: string }[];
  disabled: string[];
  warned: { name: string; detail?: string }[];
  updates: { name: string; detail?: string }[];
  updatesChecked?: number;
  via: boolean;
  spark: boolean;
  listening: boolean;
  props: boolean;
  whitelist: boolean;
  whiteCount: number;
  ops: number;
  view: number;
  sim: number;
  onlineMode: boolean;
  rcon: boolean;
  rconPassLen: number;
  rconPort: number;
  serverIp: string;
  backups: number;
  backupAt?: number;
  backupSize?: number;
  backupWhat?: string;
  backupFree: number;
  backupAvg: number;
  backupOk: number;
  backupFail: number;
  backupError?: string;
  wfFailed?: string;
  wfFailedAt?: number;
  wfFailedStep?: string;
  twofaWith: number;
  twofaTotal: number;
  prefs: { ignored: string[]; th?: Partial<Thresholds> };
};

/* ---- Estado compartido: datos por servidor y diagnóstico en curso ---- */
type Store = { facts: Record<string, HealthFacts>; errors: Record<string, string>; scanIdx: number | null; scanAt: number | null };
let store: Store = { facts: {}, errors: {}, scanIdx: null, scanAt: null };
const subs = new Set<() => void>();
const set = (fn: (s: Store) => Store) => {
  store = fn(store);
  subs.forEach((s) => s());
};
const useStore = () =>
  useSyncExternalStore(
    (cb) => (subs.add(cb), () => subs.delete(cb)),
    () => store,
  );

const loading = new Map<string, Promise<void>>();
/** Listas siempre presentes aunque el backend mande null (Go con listas vacías). */
function normFacts(f: HealthFacts): HealthFacts {
  return { ...f, crashes: f.crashes ?? [], pluginErrors: f.pluginErrors ?? [], failed: f.failed ?? [], disabled: f.disabled ?? [], warned: f.warned ?? [], updates: f.updates ?? [] };
}

/** Vuelve a leer los datos de salud de un servidor. Con `fresh`, el panel no usa lo que tenía guardado. */
export function loadFacts(id: string, fresh = false) {
  if (!id) return Promise.resolve();
  const cur = loading.get(id);
  if (cur && !fresh) return cur;
  const p = api
    .get<HealthFacts>(`/api/servers/${encodeURIComponent(id)}/health${fresh ? "?fresh=1" : ""}`)
    .then((f) => set((s) => ({ ...s, facts: { ...s.facts, [id]: normFacts(f) }, errors: { ...s.errors, [id]: "" } })))
    .catch((e) => set((s) => ({ ...s, errors: { ...s.errors, [id]: e instanceof Error ? e.message : "No se pudo leer" } })))
    .finally(() => loading.delete(id));
  loading.set(id, p);
  return p;
}
function useFacts(id: string) {
  useEffect(() => {
    void loadFacts(id);
    const t = window.setInterval(() => void loadFacts(id), 30_000);
    return () => clearInterval(t);
  }, [id]);
}

const thOf = (id: string): Thresholds => ({ ...DEFAULT_THRESHOLDS, ...(store.facts[id]?.prefs.th ?? {}) });
let currentId = "";
export const getThresholds = () => thOf(currentId);

async function savePrefs(id: string, body: { ignored?: string[]; th?: Thresholds }) {
  const prev = store.facts[id];
  if (prev) set((s) => ({ ...s, facts: { ...s.facts, [id]: { ...prev, prefs: { ignored: body.ignored ?? prev.prefs.ignored, th: body.th ?? prev.prefs.th } } } }));
  try {
    const prefs = await api.post<HealthFacts["prefs"]>(`/api/servers/${encodeURIComponent(id)}/health/prefs`, body);
    const now = store.facts[id];
    if (now) set((s) => ({ ...s, facts: { ...s.facts, [id]: { ...now, prefs } } }));
  } catch (e) {
    if (prev) set((s) => ({ ...s, facts: { ...s.facts, [id]: prev } }));
    throw e;
  }
}
/** Umbrales de aviso del servidor abierto (se editan en Ajustes). */
export const setThresholds = (th: Thresholds) => savePrefs(currentId, { th });
const fail = (e: unknown) => toast.danger("No se guardó", { description: e instanceof Error ? e.message : undefined });
/* Lo ignorado es de cada servidor y queda guardado en él. */
export const ignoreCheck = (id: string) => void savePrefs(currentId, { ignored: [...(store.facts[currentId]?.prefs.ignored ?? []), id] }).catch(fail);
export const unignoreCheck = (id: string) => void savePrefs(currentId, { ignored: (store.facts[currentId]?.prefs.ignored ?? []).filter((x) => x !== id) }).catch(fail);

let scanTimer: number | undefined;
/** Vuelve a revisar todo ahora: el panel lee de nuevo la carpeta, systemd y el equipo. */
export function runDiagnostic(total: number, onDone?: () => void) {
  if (store.scanIdx !== null) return;
  set((s) => ({ ...s, scanIdx: 0 }));
  scanTimer = window.setInterval(() => set((s) => ({ ...s, scanIdx: Math.min(total - 1, (s.scanIdx ?? 0) + 1) })), 70);
  void loadFacts(currentId, true).finally(() => {
    window.clearInterval(scanTimer);
    set((s) => ({ ...s, scanIdx: null, scanAt: Date.now() }));
    onDone?.();
  });
}

const GiB = (b: number) => b / 1024 ** 3;
const size = (b: number) => (b >= 1024 ** 3 ? `${GiB(b).toFixed(2)} GB` : `${Math.max(1, Math.round(b / 1024 ** 2))} MB`);
function since(ts: number) {
  const m = Math.max(0, Math.round((Date.now() - ts) / 60_000));
  if (m < 1) return "ahora";
  if (m < 60) return `hace ${m} min`;
  const h = Math.floor(m / 60);
  if (h < 48) return `hace ${h} h`;
  return `hace ${Math.floor(h / 24)} d`;
}
const list = (a: string[], n = 3) => (a.length > n ? `${a.slice(0, n).join(", ")} y ${a.length - n} más` : a.join(", "));

/** Lo que cambia según lo que el panel leyó del servidor. Sin datos todavía, la comprobación queda en espera. */
function fromFacts(c: Check, f: HealthFacts | undefined, srv: ReturnType<typeof useServer>, th: Thresholds): Partial<Check> | null {
  const s = srv.info;
  const on = srv.state === "online";
  if (!f) return ["tps", "mspt", "heap", "rss", "gc", "leak", "uptime", "https", "twofa", "xmx"].includes(c.id) ? null : { status: "na", value: "Leyendo", detail: undefined, series: undefined, action: undefined };
  // Versión de Minecraft comparable: 1.18.1 → 18.01. Desde 2026 la numeración es por año (26.1, 26.2…),
  // siempre posterior a cualquier 1.x.
  const mc = (v: string) => {
    const p = v.split(".").map((x) => parseInt(x, 10) || 0);
    if ((p[0] ?? 0) > 1) return 1000 + p[0] + (p[1] ?? 0) / 100;
    return (p[1] ?? 0) + (p[2] ?? 0) / 100;
  };
  switch (c.id) {
    case "keepup":
      return f.keepUp
        ? { status: f.keepUp >= 5 ? "error" : "warn", value: `${f.keepUp} en la última hora`, detail: f.keepUpAt ? `${since(f.keepUpAt)} · ${f.keepUpMs} ms de retraso` : undefined }
        : { status: "ok", value: "Ninguno en la última hora", detail: f.keepUpAt ? `El último, ${since(f.keepUpAt)}` : undefined, action: undefined };
    case "hotchunks":
      return f.spark ? { status: "ok", value: "spark instalado", detail: "Escribe /spark profiler en la consola para medir", action: { label: "Abrir consola", to: "/consola" } } : null;
    case "swap": {
      if (!f.swapTotalMB) return { status: "ok", value: "Sin swap", detail: "El equipo no tiene swap configurada" };
      const pct = (f.swapUsedMB / f.swapTotalMB) * 100;
      return { status: pct > 50 ? "warn" : "ok", value: `${f.swapUsedMB} MB de ${f.swapTotalMB} MB`, detail: pct > 10 ? "El equipo está usando disco como memoria" : undefined };
    }
    case "java":
      return {
        status: f.javaMajor && f.javaMajor < f.javaNeed ? "error" : "ok",
        value: f.java ? `Java ${f.java}` : f.javaMajor ? `Java ${f.javaMajor}` : "Java del sistema",
        detail: `${s.sw} ${s.v} requiere Java ${f.javaNeed} o más`,
      };
    case "flags":
      return f.aikar ? { status: "ok", value: "Flags de Aikar activas" } : { status: "warn", value: "Sin flags de optimización", detail: "Se arranca solo con la memoria elegida", action: { label: "Activar en Ajustes", to: "/ajustes#rendimiento" } };
    case "crashes": {
      const k = f.crashes[0];
      return f.crashes.length
        ? { status: f.crashes.length >= 3 ? "error" : "warn", value: `${f.crashes.length} en 7 días`, detail: `${since(k.at)}${k.reason ? ` · ${k.reason}` : ""}`, action: { label: "Abrir informe", to: "/registros" } }
        : { status: "ok", value: "Ninguno en 7 días", detail: undefined, action: undefined };
    }
    case "unexpected":
      return f.restarts ? { status: f.restarts >= 3 ? "error" : "warn", value: `${f.restarts} desde que se encendió`, detail: "systemd lo volvió a arrancar tras una caída", action: { label: "Ver registros", to: "/registros" } } : { status: "ok", value: "Ninguno desde que se encendió" };
    case "disk": {
      const used = f.diskTotal - f.diskFree;
      const pct = f.diskTotal ? (used / f.diskTotal) * 100 : 0;
      return {
        status: !f.diskTotal ? "na" : pct > 95 ? "error" : pct > th.disk ? "warn" : "ok",
        value: f.diskTotal ? `${GiB(f.diskFree).toFixed(0)} GB libres de ${GiB(f.diskTotal).toFixed(0)} GB` : "No disponible",
        detail: f.diskTotal ? `${Math.round(pct)} % usado · aviso al ${th.disk} %` : undefined,
        series: undefined,
      };
    }
    case "hostcpu": {
      const pct = f.cores ? (f.load / f.cores) * 100 : 0;
      return { status: pct > 100 ? "warn" : "ok", value: `Carga ${f.load.toFixed(2)} · ${f.cores} núcleos`, detail: `${Math.round(pct)} % de la capacidad · incluye todo lo que corre en el equipo` };
    }
    case "io":
      return f.iowait === undefined ? { status: "na", value: "No disponible" } : { status: f.iowait > 20 ? "error" : f.iowait > 8 ? "warn" : "ok", value: `Espera de E/S ${f.iowait.toFixed(1)} %` };
    case "port":
      if (!on) return null;
      return f.listening
        ? { status: "ok", value: `${s.port} escuchando`, detail: s.kind === "proxy" ? `${publicAddress(s.port)} · es la entrada de toda la red` : `Se entra por ${publicAddress(s.port)}` }
        : { status: "error", value: `${s.port} sin escuchar`, detail: "El servidor está encendido pero no abrió su puerto", action: { label: "Ver consola", to: "/consola" } };
    case "loadfail":
      if (!f.pluginsSupported) return { status: "na", value: "Sin plugins", detail: undefined, action: undefined };
      return f.failed.length
        ? { status: "error", value: list(f.failed.map((p) => p.name)), detail: f.failed[0].detail }
        : { status: "ok", value: "Todos cargaron", detail: undefined, action: undefined };
    case "pluginerr": {
      const top = f.pluginErrors[0];
      return top
        ? { status: top.count >= 20 ? "warn" : "ok", value: f.pluginErrors.map((p) => `${p.name}: ${p.count}`).join(" · "), detail: f.pluginErrorSample, series: undefined }
        : { status: "ok", value: f.logErrors ? `${f.logErrors} errores, ninguno de un plugin` : "Sin errores en latest.log", detail: undefined, series: undefined, action: f.logErrors ? c.action : undefined };
    }
    case "disabled":
      return f.disabled.length ? { status: "ok", value: `${f.disabled.length} ${f.disabled.length === 1 ? "deshabilitado" : "deshabilitados"}`, detail: list(f.disabled) } : { status: "ok", value: "Ninguno", detail: undefined };
    case "compat":
      return f.warned.length ? { status: "warn", value: list(f.warned.map((p) => p.name)), detail: f.warned[0].detail, action: { label: "Ver en Plugins", to: "/plugins" } } : { status: "ok", value: f.pluginsSupported ? "Sin avisos" : "Sin plugins" };
    case "updates":
      if (!f.updatesChecked) return { status: "na", value: "Sin revisar", detail: undefined, action: { label: "Buscar en Plugins", to: "/plugins" } };
      return f.updates.length
        ? { status: "ok", value: `${f.updates.length} ${f.updates.length === 1 ? "disponible" : "disponibles"}`, detail: f.updates.map((p) => `${p.name} ${p.detail}`).join(" · ") }
        : { status: "ok", value: "Todo al día", detail: `Revisado ${since(f.updatesChecked)}`, action: undefined };
    case "lastbackup": {
      if (!f.backupAt) return { status: "warn", value: "Sin respaldos", detail: s.kind === "proxy" ? `Respalda ${s.sw === "Velocity" ? "velocity.toml" : "config.yml"} y la carpeta plugins` : undefined };
      const h = (Date.now() - f.backupAt) / 3_600_000;
      return { status: h > th.backupH ? "warn" : "ok", value: since(f.backupAt).replace(/^h/, "H"), detail: `${f.backupWhat || "Respaldo"} · ${size(f.backupSize ?? 0)} · aviso a las ${th.backupH} h` };
    }
    case "backupfail":
      return f.backupFail
        ? { status: "error", value: `${f.backupFail} ${f.backupFail === 1 ? "falló" : "fallaron"}`, detail: f.backupError, action: { label: "Ver respaldos", to: "/respaldos" } }
        : { status: "ok", value: f.backupOk ? `Los últimos ${f.backupOk} terminaron bien` : "Ninguno fallido", detail: undefined };
    case "backupspace": {
      if (!f.backupAvg) return { status: "na", value: "Sin respaldos para calcular", detail: `${GiB(f.backupFree).toFixed(0)} GB libres` };
      const n = Math.floor(f.backupFree / f.backupAvg);
      return { status: n < 3 ? "error" : n < 10 ? "warn" : "ok", value: `~${n} respaldos más`, detail: `${GiB(f.backupFree).toFixed(0)} GB libres · ${size(f.backupAvg)} cada uno` };
    }
    case "rcon":
      if (!f.props) return null;
      if (!f.rcon) return { status: "ok", value: "Apagado", detail: undefined, action: undefined };
      return f.rconPassLen < 12
        ? { status: "error", value: "Contraseña débil", detail: `${f.rconPassLen} caracteres · puerto ${f.rconPort}${f.serverIp ? ` en ${f.serverIp}` : " en todas las interfaces"}` }
        : { status: "ok", value: "Activo con contraseña larga", detail: `Puerto ${f.rconPort}`, action: undefined };
    case "onlinemode":
      if (!f.props) return null;
      return f.onlineMode ? { status: "ok", value: "online-mode activo" } : { status: "error", value: "online-mode apagado", detail: "Cualquiera puede entrar con el nombre de otro", action: { label: "Cambiar en Ajustes", to: "/ajustes" } };
    case "whitelist":
      if (!f.props) return null;
      return f.whitelist ? { status: "ok", value: `Activa · ${f.whiteCount} ${f.whiteCount === 1 ? "jugador" : "jugadores"}` } : { status: "warn", value: "Apagada", detail: "Puede entrar cualquiera que tenga la dirección", action: { label: "Activar en Jugadores", to: "/jugadores" } };
    case "ops":
      if (!f.props) return null;
      return { status: f.ops > 5 ? "warn" : "ok", value: `${f.ops} ${f.ops === 1 ? "operador" : "operadores"}` };
    case "distance":
      if (!f.props) return null;
      return { status: f.view > 16 ? "warn" : "ok", value: `view ${f.view} · simulation ${f.sim}`, detail: f.view > 16 ? "Una distancia alta multiplica los chunks cargados por jugador" : undefined };
    case "log4shell": {
      const safe = mc(s.v) >= 18.01;
      return safe ? { status: "ok", value: "No aplica", detail: `${s.v} ya incluye la corrección` } : { status: "warn", value: `${s.v} es anterior a 1.18.1`, detail: "Está corregido solo si el jar es de diciembre de 2021 o posterior" };
    }
    case "build": {
      const b = s.setup?.build;
      return { status: "ok", value: `${s.sw} ${s.v}${b ? ` build ${b}` : ""}`, detail: undefined, action: undefined };
    }
    case "workflows":
      return f.wfFailed
        ? { status: "warn", value: f.wfFailed, detail: `${since(f.wfFailedAt!)}${f.wfFailedStep ? ` · ${f.wfFailedStep}` : ""}` }
        : { status: "ok", value: "Ninguno en 7 días", detail: undefined, action: undefined };
    case "latency":
      return null;
  }
  return null;
}

/** Todas las comprobaciones con su estado actual. */
function build(srv: ReturnType<typeof useServer>, th: Thresholds, facts: HealthFacts | undefined, gc: GCStats | null): Check[] {
  const now = Date.now();
  const on = srv.state === "online";
  const at = (e: Every) => (e === "30 s" || !facts ? now : facts.at);
  const off = (c: Omit<Check, "status" | "value"> & { status: HStatus; value: string }): Check => (on ? c : { ...c, status: "na", value: "Servidor detenido", detail: undefined });

  const tps = last(srv.tps);
  const avg = (a: number[]) => a.reduce((x, y) => x + y, 0) / (a.length || 1);
  const sorted = [...srv.mspt].sort((a, b) => a - b);
  const p95 = sorted[Math.floor(sorted.length * 0.95)] ?? 0;
  const ram = last(srv.ram);
  const heapPct = (ram / srv.info.ram) * 100;
  const list: Check[] = [
    /* Rendimiento */
    off({
      id: "tps",
      cat: "rendimiento",
      title: "TPS",
      ...(srv.ticks === "ok"
        ? {
            status: tps < 15 ? "error" : tps < th.tps ? "warn" : "ok",
            value: `${tps.toFixed(1)} TPS`,
            detail: `Promedio de 3 min: ${avg(srv.tps).toFixed(1)}`,
          }
        : { status: "na" as const, value: srv.ticks === "pending" ? "Midiendo" : "No disponible", detail: srv.ticks === "pending" ? undefined : "Este software no informa el TPS" }),
      why: "20 TPS es la velocidad normal del juego. Por debajo, todo va más lento: los mobs se congelan, los bloques tardan en romperse y los jugadores sienten lag aunque su conexión sea buena.",
      source: "Consola",
      every: "30 s",
      checkedAt: at("30 s"),
      series: srv.tps.length > 1 ? { data: srv.tps, fmt: (v) => v.toFixed(1), lo: 0, hi: 20, threshold: { value: th.tps, label: `Aviso < ${th.tps}` }, span: "Últimos 3 min", step: 3 } : undefined,
    }),
    off({
      id: "mspt",
      cat: "rendimiento",
      title: "MSPT",
      ...(srv.hasMspt
        ? { status: p95 > 50 ? "error" : p95 > th.mspt ? "warn" : "ok", value: `${Math.round(last(srv.mspt))} ms por tick`, detail: `p95 ${Math.round(p95)} ms · límite 50 ms` }
        : { status: "na" as const, value: srv.ticks === "pending" ? "Midiendo" : "No disponible", detail: srv.ticks === "pending" ? undefined : "Lo informan Paper y Purpur desde 1.15.2" }),
      why: "Cada tick tiene 50 ms. El MSPT dice cuánto de ese tiempo se usa; si se acerca a 50, el TPS va a caer pronto. Avisa antes que el TPS.",
      source: "Consola",
      every: "30 s",
      checkedAt: at("30 s"),
      series: srv.mspt.length > 1 ? { data: srv.mspt, fmt: (v) => `${Math.round(v)} ms`, lo: 0, hi: Math.max(60, ...srv.mspt), threshold: { value: th.mspt, label: `Aviso > ${th.mspt} ms` }, span: "Últimos 3 min", step: 3 } : undefined,
    }),
    off({
      id: "keepup",
      cat: "rendimiento",
      title: "Avisos “Can't keep up!”",
      status: "warn",
      value: "1 en la última hora",
      detail: "Hace 9 min · 1 240 ms de retraso",
      why: "El servidor escribe este aviso cuando se atrasa más de 2 segundos. Uno aislado puede ser un pico al cargar chunks; varios seguidos indican una sobrecarga.",
      source: "Archivos",
      every: "5 min",
      checkedAt: at("5 min"),
      action: { label: "Ver en registros", to: "/registros" },
    }),
    off({
      id: "entities",
      cat: "rendimiento",
      title: "Entidades y chunks cargados",
      status: "ok",
      value: "2 184 entidades · 1 412 chunks",
      why: "Muchas entidades juntas (granjas, ítems tirados) son la causa más común de lag. Se cuenta con los comandos de Paper.",
      source: "Consola",
      every: "5 min",
      checkedAt: at("5 min"),
    }),
    {
      id: "hotchunks",
      cat: "rendimiento",
      title: "Chunks con más carga",
      status: "na",
      value: "Requiere spark",
      why: "Con spark instalado se puede ver qué chunks y qué entidades consumen más tiempo de tick, para encontrar la granja que causa el lag.",
      source: "spark",
      every: "5 min",
      checkedAt: at("5 min"),
      action: { label: "Ver spark en Plugins", to: "/plugins" },
    },

    /* Memoria y Java */
    off({
      id: "heap",
      cat: "memoria",
      title: "Memoria de Java (heap)",
      ...gcHeap(gc, th),
      why: "Lo que sigue ocupado justo después de que Java limpia la memoria: los datos que el servidor necesita de verdad. Si se mantiene cerca del máximo, Java limpia cada vez más seguido y el servidor se traba.",
      source: "Proceso",
      every: "30 s",
      checkedAt: at("30 s"),
    }),
    off({
      id: "rss",
      cat: "memoria",
      title: "Memoria del proceso",
      // Es la memoria que el sistema le cuenta al proceso, no el heap: con los flags de Aikar Java reserva todo
      // el heap al arrancar y además usa memoria propia fuera de él, así que siempre ronda o pasa lo asignado.
      status: heapPct > 200 ? "warn" : "ok",
      value: `${fmtGB(ram)} GB en uso`,
      detail: `${fmtGB(srv.info.ram)} GB asignados a Java`,
      why:
        heapPct > 200
          ? "Usa más del doble de lo asignado. Suele venir de un plugin que guarda datos fuera de Java (mapas, imágenes, bases de datos embebidas). Revisa qué plugin se agregó hace poco antes de subir la memoria."
          : "Java reserva al arrancar toda la memoria asignada y usa algo más para sí mismo, así que este número siempre ronda o pasa lo asignado. No es falta de memoria. Si el servidor se queda corto, lo notarás en lag por pausas largas o en un crash con OutOfMemoryError; entonces conviene subirla.",
      source: "Proceso",
      every: "30 s",
      checkedAt: at("30 s"),
      action: { label: "Cambiar memoria", to: "/ajustes#rendimiento" },
      series: { data: srv.ram, fmt: (v) => `${fmtGB(v)} GB`, lo: 0, hi: Math.max(srv.info.ram * 1.6, ...srv.ram), threshold: { value: srv.info.ram, label: "Asignada" }, span: "Últimos 3 min", step: 3 },
    }),
    off({
      id: "gc",
      cat: "memoria",
      title: "Pausas del recolector (GC)",
      ...gcPauses(gc),
      why: "Mientras Java limpia la memoria, el servidor se detiene. Cada tick tiene 50 ms: pausas más largas se sienten como tirones, y una limpieza completa (Full GC) puede congelarlo varios segundos.",
      source: "Proceso",
      every: "30 s",
      checkedAt: at("30 s"),
    }),
    off({
      id: "leak",
      cat: "memoria",
      title: "Memoria después de cada GC",
      ...gcLeak(gc),
      why: "Si lo que queda después de limpiar crece hora tras hora y no baja, algo está guardando memoria sin soltarla, casi siempre un plugin. Termina en lag y en un crash por falta de memoria.",
      source: "Proceso",
      every: "5 min",
      checkedAt: at("5 min"),
    }),
    {
      id: "xmx",
      cat: "memoria",
      title: "-Xmx frente a la RAM del equipo",
      status: "ok",
      value: `${srv.info.ram} GB de ${MACHINE.ramGB} GB`,
      detail: `Quedan ${freeRam()} GB sin asignar en el equipo`,
      why: "Si Java pide más memoria de la que el equipo tiene libre, el sistema empieza a usar swap y todo se vuelve muy lento.",
      source: "Proceso",
      every: "5 min",
      checkedAt: at("5 min"),
    },
    {
      id: "swap",
      cat: "memoria",
      title: "Uso de swap",
      status: "ok",
      value: "0 MB",
      why: "Minecraft en swap es inusable: cada acceso a memoria va al disco.",
      source: "Proceso",
      every: "30 s",
      checkedAt: at("30 s"),
    },
    {
      id: "java",
      cat: "memoria",
      title: "Versión de Java",
      status: "ok",
      value: "Java 21.0.5",
      detail: `${srv.info.sw} ${srv.info.v} requiere Java 21`,
      why: "Cada versión de Minecraft pide un Java concreto: 1.8–1.16 usa Java 8 a 11, 1.17 usa 16, 1.18–1.20.4 usa 17 y desde 1.20.5 se necesita 21.",
      source: "Proceso",
      every: "Diario",
      checkedAt: at("Diario"),
      action: { label: "Cambiar en Ajustes", to: "/ajustes" },
    },
    {
      id: "flags",
      cat: "memoria",
      title: "Flags de arranque",
      status: "ok",
      value: "Flags de Aikar activas",
      why: "Son ajustes del recolector de basura probados para servidores de Minecraft. Sin ellos, las pausas de GC suelen ser más largas.",
      source: "Proceso",
      every: "Diario",
      checkedAt: at("Diario"),
    },

    /* Estabilidad */
    {
      id: "crashes",
      cat: "estabilidad",
      title: "Crashes",
      status: "warn",
      value: "1 en 7 días",
      detail: "Hace 5 días · OutOfMemoryError",
      why: "Datos de la carpeta crash-reports. Un crash por falta de memoria se repite mientras no cambien la memoria asignada o la carga.",
      source: "Archivos",
      every: "5 min",
      checkedAt: at("5 min"),
      action: { label: "Abrir crash report", to: "/archivos" },
    },
    {
      id: "unexpected",
      cat: "estabilidad",
      title: "Reinicios inesperados",
      status: "ok",
      value: "0 en 7 días",
      why: "Cuenta los reinicios que no lanzó un workflow ni una persona.",
      source: "Panel",
      every: "5 min",
      checkedAt: at("5 min"),
    },
    off({
      id: "uptime",
      cat: "estabilidad",
      title: "Tiempo encendido",
      status: "ok",
      value: duration(srv.startedAt),
      why: "Algunos plugins acumulan memoria con el tiempo. Un workflow de reinicio diario la libera.",
      source: "Proceso",
      every: "30 s",
      checkedAt: at("30 s"),
    }),

    /* Equipo */
    {
      id: "disk",
      cat: "host",
      title: "Espacio en disco",
      status: "na",
      value: "Leyendo",
      detail: "Crece ~0.4 GB al día · alcanza para ~190 días",
      why: "Los mundos y los respaldos crecen solos. Con el disco lleno el servidor no puede guardar y los chunks se corrompen.",
      source: "Proceso",
      every: "5 min",
      checkedAt: at("5 min"),
      action: { label: "Ver respaldos", to: "/respaldos" },
    },
    {
      id: "hostcpu",
      cat: "host",
      title: "Carga del equipo",
      status: "ok",
      value: `${Math.round(last(srv.cpu))} % · ${MACHINE.cores} núcleos`,
      detail: "Incluye todo lo que corre en el equipo, no solo Java",
      why: "Otros procesos de la máquina compiten por la CPU y pueden causar lag en el servidor.",
      source: "Proceso",
      every: "30 s",
      checkedAt: at("30 s"),
    },
    {
      id: "io",
      cat: "host",
      title: "Lectura y escritura de disco",
      status: "ok",
      value: "Espera de E/S 1.2 %",
      why: "Un disco saturado hace lento el guardado y la carga de chunks. Pasa mucho en discos mecánicos o VPS compartidos.",
      source: "Proceso",
      every: "30 s",
      checkedAt: at("30 s"),
    },
    {
      id: "port",
      cat: "host",
      title: "Puerto accesible desde Internet",
      status: "ok",
      value: `${srv.info.port} abierto`,
      detail: `Se entra por ${publicAddress(srv.info.port)}`,
      why: "Prueba la conexión al puerto desde fuera de la red. Falla si el router o el firewall lo bloquean.",
      source: "Internet",
      every: "Diario",
      checkedAt: at("Diario"),
    },

    /* Plugins */
    {
      id: "loadfail",
      cat: "plugins",
      title: "Plugins que no cargaron",
      status: "error",
      value: "EssentialsX",
      detail: "Requiere Paper 1.21.5 o superior",
      why: "Sus comandos (homes, warps, kits) dejan de funcionar, igual que los plugins que dependen de él.",
      source: "Archivos",
      every: "5 min",
      checkedAt: at("5 min"),
      action: { label: "Ver en Plugins", to: "/plugins" },
    },
    {
      id: "pluginerr",
      cat: "plugins",
      title: "Errores de plugins en 24 h",
      status: "warn",
      value: "CoreProtect: 212",
      detail: "SQLException: database is locked",
      why: "Muchos errores repetidos de un mismo plugin llenan los logs y suelen indicar un problema de configuración o de base de datos.",
      source: "Archivos",
      every: "5 min",
      checkedAt: at("5 min"),
      action: { label: "Ver en registros", to: "/registros" },
    },
    {
      id: "disabled",
      cat: "plugins",
      title: "Plugins deshabilitados",
      status: "ok",
      value: "1, a propósito",
      detail: "dynmap",
      why: "Distingue los que apagaste tú de los que el servidor deshabilitó por un error.",
      source: "Archivos",
      every: "5 min",
      checkedAt: at("5 min"),
    },
    {
      id: "compat",
      cat: "plugins",
      title: `Compatibilidad con ${srv.info.v}`,
      status: "ok",
      value: "Todos la declaran",
      why: "Se lee del plugin.yml de cada plugin (api-version).",
      source: "Archivos",
      every: "Diario",
      checkedAt: at("Diario"),
    },
    {
      id: "updates",
      cat: "plugins",
      title: "Actualizaciones",
      status: "ok",
      value: "2 disponibles",
      detail: "LuckPerms 5.4.145 · WorldEdit 7.3.10",
      why: "Consulta Modrinth, Hangar y SpigotMC una vez al día. Se desactiva en Ajustes › Salud.",
      source: "Internet",
      every: "Diario",
      checkedAt: at("Diario"),
      action: { label: "Ver en Plugins", to: "/plugins" },
    },

    /* Respaldos */
    {
      id: "lastbackup",
      cat: "respaldos",
      title: "Último respaldo",
      status: "ok",
      value: "Hace 26 min",
      detail: `Mundos y configuración · 1.84 GB · aviso a las ${th.backupH} h`,
      why: "Si el mundo se corrompe, se pierde todo lo jugado desde el último respaldo.",
      source: "Panel",
      every: "5 min",
      checkedAt: at("5 min"),
      action: { label: "Respaldar ahora", to: "/respaldos" },
    },
    {
      id: "backupfail",
      cat: "respaldos",
      title: "Respaldos fallidos",
      status: "ok",
      value: "Los últimos 12 terminaron bien",
      why: "Un respaldo que falla sin que nadie lo note es peor que no tener respaldos.",
      source: "Panel",
      every: "5 min",
      checkedAt: at("5 min"),
    },
    {
      id: "backupspace",
      cat: "respaldos",
      title: "Espacio para respaldos",
      status: "ok",
      value: "~40 respaldos más",
      why: "Calcula si el próximo respaldo cabe en el disco con el tamaño de los anteriores.",
      source: "Proceso",
      every: "5 min",
      checkedAt: at("5 min"),
    },
    {
      id: "backupverify",
      cat: "respaldos",
      title: "Verificación de respaldos",
      status: "ok",
      value: "El último se abrió sin errores",
      why: "Una vez al día se abre el último respaldo y se comprueba que todos los archivos se leen. Así sabes que se puede restaurar.",
      source: "Panel",
      every: "Diario",
      checkedAt: at("Diario"),
    },

    /* Configuración y seguridad */
    {
      id: "rcon",
      cat: "config",
      title: "RCON",
      status: "error",
      value: "Contraseña débil",
      detail: "6 caracteres · el puerto 25575 escucha en todas las interfaces",
      why: "Con RCON alguien puede ejecutar cualquier comando como consola. Una contraseña corta se adivina en minutos si el puerto está expuesto.",
      source: "Archivos",
      every: "5 min",
      checkedAt: at("5 min"),
      action: { label: "Abrir server.properties", to: "/archivos" },
    },
    {
      id: "onlinemode",
      cat: "config",
      title: "Verificación de cuentas",
      status: "ok",
      value: "online-mode activo",
      why: "Sin verificación y sin un proxy delante, cualquiera puede entrar con el nombre de otra persona, incluso de un operador.",
      source: "Archivos",
      every: "5 min",
      checkedAt: at("5 min"),
    },
    {
      id: "whitelist",
      cat: "config",
      title: "Whitelist",
      status: "ok",
      value: "Leyendo",
      why: "Sin whitelist, cualquiera que conozca la dirección puede entrar.",
      source: "Archivos",
      every: "5 min",
      checkedAt: at("5 min"),
    },
    {
      id: "ops",
      cat: "config",
      title: "Operadores",
      status: "ok",
      value: "Leyendo",
      why: "Cada operador puede usar cualquier comando. Conviene que sean pocos.",
      source: "Archivos",
      every: "5 min",
      checkedAt: at("5 min"),
    },
    {
      id: "distance",
      cat: "config",
      title: "Distancias de visión y simulación",
      status: "ok",
      value: "view 10 · simulation 8",
      detail: "Adecuado para 6 GB y 20 jugadores",
      why: "Cada punto de distancia multiplica los chunks cargados por jugador. Es lo primero que conviene bajar si hay lag.",
      source: "Archivos",
      every: "5 min",
      checkedAt: at("5 min"),
    },
    {
      id: "log4shell",
      cat: "config",
      title: "Log4Shell",
      status: "ok",
      value: "No aplica",
      detail: `${srv.info.v} ya incluye la corrección`,
      why: "Las versiones 1.8 a 1.18.0 sin parche permiten que alguien tome control del equipo escribiendo un mensaje en el chat.",
      source: "Proceso",
      every: "Diario",
      checkedAt: at("Diario"),
    },
    {
      id: "build",
      cat: "config",
      title: "Build del servidor",
      status: "warn",
      value: "Paper 1.21.4 build 232",
      detail: "Hay build 244 con 12 correcciones",
      why: "Las builds nuevas de la misma versión corrigen errores y fallos de seguridad sin cambiar el juego.",
      source: "Internet",
      every: "Diario",
      checkedAt: at("Diario"),
      action: { label: "Ver novedades", toast: "Paper 1.21.4 build 244: 12 correcciones" },
    },

    /* Panel */
    {
      id: "workflows",
      cat: "panel",
      title: "Workflows fallidos",
      status: "warn",
      value: "Pregenerar chunks",
      detail: "Hace 26 h · paso 2",
      why: "Si un workflow falla, dejan de ejecutarse los respaldos, reinicios o avisos que tenía a cargo.",
      source: "Panel",
      every: "30 s",
      checkedAt: at("30 s"),
      action: { label: "Ver workflow", to: "/tareas" },
    },
    {
      id: "https",
      cat: "panel",
      title: "Conexión al panel",
      // Lo que importa es cómo llega esta página, no cómo se eligió el acceso (IP o dominio).
      status: location.protocol === "https:" ? "ok" : "error",
      value: location.protocol === "https:" ? "HTTPS" : "HTTP sin cifrar",
      ...(location.protocol === "https:" ? {} : { detail: "Se activa con un dominio, desde Ajustes del panel" }),
      why: "Sin HTTPS, las contraseñas y las sesiones del panel viajan sin cifrar, también dentro de una red local.",
      action: location.protocol === "https:" ? undefined : { label: "Activar HTTPS", to: "/panel#https" },
      source: "Panel",
      every: "Diario",
      checkedAt: at("Diario"),
    },
    {
      id: "twofa",
      cat: "panel",
      title: "Cuentas con 2FA",
      status: "ok",
      value: "3 de 3",
      why: "Una cuenta del panel tiene control total sobre los servidores.",
      source: "Panel",
      every: "Diario",
      checkedAt: at("Diario"),
    },
  ];
  // Lo que se lee del servidor. Las comprobaciones en vivo siguen sin datos si está detenido.
  const patched = list
    .filter((c) => !DROPPED.has(c.id))
    .map((c) => {
      if (c.status === "na" && c.value === "Servidor detenido") return c;
      const p = fromFacts(c, facts, srv, th);
      return p ? { ...c, ...p } : c;
    });
  if (srv.info.kind === "proxy") return proxyChecks(srv, patched, at, off, facts);
  return srv.info.behind ? behindChecks(srv.info, patched, at) : patched;
}

/** Lo que el panel no puede medir sin un plugin: no se muestra. */
const DROPPED = new Set(["entities", "backupverify", "logins"]);

type At = (e: Every) => number;
type Off = (c: Omit<Check, "status" | "value"> & { status: HStatus; value: string }) => Check;

/** Servidor detrás de un proxy: quién verifica las cuentas y si se puede llegar sin pasar por el proxy. */
function behindChecks(s: ServerInfo, list: Check[], at: At): Check[] {
  const px = getServer(s.behind!);
  const b = px?.net?.backends.find((x) => x.serverId === s.id);
  if (!px?.net || !b) return list;
  const e = exposure(b, px.net, px);
  const to = `/s/${px.id}/red`;
  const extra: Check[] = [
    {
      id: "proxy",
      cat: "red",
      title: "Proxy",
      status: px.state === "online" ? "ok" : "error",
      value: px.state === "online" ? `Detrás de ${px.name}` : `${px.name} está detenido`,
      detail: px.state === "online" ? `Se entra por ${publicAddress(px.port)}` : "Nadie puede entrar a este servidor",
      why: "Con un proxy delante, los jugadores entran por él y él los manda a este servidor. Si el proxy se apaga, nadie puede entrar aunque este siga encendido.",
      source: "Panel",
      every: "30 s",
      checkedAt: at("30 s"),
      action: { label: `Abrir ${px.name}`, to: `/s/${px.id}` },
    },
    {
      id: "exposure",
      cat: "red",
      title: "Entrada sin pasar por el proxy",
      status: e.level,
      value: e.title,
      detail: e.detail,
      why: "Este servidor no verifica cuentas: confía en lo que dice el proxy. Si alguien llega directo a su puerto y nada lo detiene, puede entrar con el nombre de cualquiera, incluso de un operador.",
      source: "Archivos",
      every: "5 min",
      checkedAt: at("5 min"),
      action: e.fix ? { label: "Corregir en Red", to } : undefined,
    },
    {
      id: "forwarding",
      cat: "red",
      title: "Reenvío de datos",
      status: signed(px.net.forwarding) ? "ok" : px.net.forwarding === "none" ? "warn" : "warn",
      value: FORWARDING[px.net.forwarding].label,
      detail: signed(px.net.forwarding) ? `Mismo ${px.net.forwarding === "modern" ? "secreto" : "token"} que ${px.name}` : px.net.forwarding === "none" ? "Ve a todos con la IP del proxy" : "Sin firma: depende de que nadie más llegue al puerto",
      why: "El proxy le pasa a este servidor la IP y la cuenta de cada jugador. Con firma, el servidor rechaza lo que no venga del proxy.",
      source: "Archivos",
      every: "5 min",
      checkedAt: at("5 min"),
      action: { label: "Ver en Red", to },
    },
  ];
  return [
    ...extra,
    ...list.map((c): Check => {
      if (c.id === "onlinemode") return { ...c, status: "ok", value: "online-mode=false", detail: `Las cuentas las verifica ${px.name}` };
      if (c.id === "port")
        return s.bind === "local"
          ? { ...c, title: "Acceso desde Internet", status: "ok", value: "Cerrado al exterior", detail: `Escucha en 127.0.0.1:${s.port}; se entra por ${px.name}` }
          : { ...c, title: "Acceso desde Internet", status: e.level === "error" ? "error" : "warn", value: `${s.port} abierto`, detail: `Además de ${px.name}, se puede llegar directo a ${MACHINE.ip}:${s.port}`, action: { label: "Corregir en Red", to } };
      return c;
    }),
  ];
}

/** Un proxy no tiene ticks ni mundo: lo que importa es si la red funciona y si es segura. */
function proxyChecks(srv: ReturnType<typeof useServer>, base: Check[], at: At, off: Off, facts: HealthFacts | undefined): Check[] {
  const s = srv.info;
  const net = s.net!;
  const up = onlineTargets(net);
  const total = net.backends.length;
  const name = (n: string) => {
    const b = net.backends.find((x) => x.name === n);
    return (b?.serverId && getServer(b.serverId)?.name) || n;
  };
  const down = net.backends.filter((b) => !up.includes(b.name)).map((b) => name(b.name));
  const { errors, warns } = worstExposure(s);
  const remote = net.backends.filter((b) => !b.serverId);
  const untested = remote.filter((b) => !b.reach);
  const far = remote.filter((b) => placeOf(b) === "internet");
  // Clientes nuevos entrando a servidores viejos sin ViaVersion.
  const old = net.backends.flatMap((b) => {
    const m = b.serverId ? getServer(b.serverId) : undefined;
    if (!m) return [];
    const minor = Number(m.v.split(".")[1]);
    const via = (m.setup?.via?.length ?? 0) > 0;
    return minor < 21 && !via ? [m] : [];
  });
  const pick = (id: string) => base.find((c) => c.id === id)!;
  const dropped = (c: Check | undefined): c is Check => !!c;
  const velocity = s.sw === "Velocity";
  const list: Check[] = [
    /* Red */
    {
      id: "backends",
      cat: "red",
      title: "Servidores encendidos",
      status: !total ? "error" : !up.length ? "error" : down.length ? "warn" : "ok",
      value: total ? `${up.length} de ${total}` : "Ninguno en la red",
      detail: !total ? "No hay a dónde mandar a quien entra" : down.length ? `Apagado${down.length === 1 ? "" : "s"}: ${down.join(", ")}` : undefined,
      why: "Si un servidor de la red está apagado, quien intente ir ahí cae al siguiente de la entrada. Si no queda ninguno, se le desconecta.",
      source: "Panel",
      every: "30 s",
      checkedAt: at("30 s"),
      action: { label: "Ver la red", to: "/red" },
    },
    {
      id: "fallback",
      cat: "red",
      title: "Servidor de respaldo",
      status: net.try.length >= 2 ? "ok" : total ? "warn" : "na",
      value: net.try.length >= 2 ? `${name(net.try[0])} → ${name(net.try[1])}` : net.try[0] ? `Solo ${name(net.try[0])}` : "Sin entrada",
      detail: net.try.length >= 2 ? `Si ${name(net.try[0])} se apaga, caen a ${name(net.try[1])}` : net.try[0] ? `Si ${name(net.try[0])} se apaga, los jugadores se desconectan` : undefined,
      why: "Define a qué servidor entra cada jugador y a cuál pasa si el suyo se cae. Con un solo servidor, cada reinicio desconecta a toda la red.",
      source: "Archivos",
      every: "5 min",
      checkedAt: at("5 min"),
      action: { label: "Ordenar la entrada", to: "/red" },
    },
    {
      id: "exposure",
      cat: "red",
      title: "Entrada sin pasar por el proxy",
      status: errors.length ? "error" : warns.length ? "warn" : total ? "ok" : "na",
      value: errors.length ? `${errors.map((x) => name(x.b.name)).join(", ")}` : warns.length ? `${warns.length} con aviso` : total ? "Solo se entra por el proxy" : "Sin servidores",
      detail: errors.length ? errors[0].e.title : warns.length ? warns.map((x) => `${name(x.b.name)}: ${x.e.title.toLowerCase()}`).join(" · ") : undefined,
      why: "Los servidores de la red confían en el proxy para verificar cuentas. Si su puerto es accesible directamente, sin reenvío firmado ni firewall, cualquiera puede entrar con el nombre de otro jugador.",
      source: "Archivos",
      every: "5 min",
      checkedAt: at("5 min"),
      action: { label: "Revisar en Red", to: "/red" },
    },
    {
      id: "remote",
      cat: "red",
      title: "Servidores en otras máquinas",
      status: !remote.length ? "na" : untested.length ? "warn" : far.length ? "warn" : "ok",
      value: !remote.length ? "Todos en esta máquina" : untested.length ? `${untested.map((b) => b.name).join(", ")} sin probar` : remote.map((b) => `${b.name} ${b.reach?.ms} ms`).join(" · "),
      detail: far.length ? `${far.map((b) => b.name).join(", ")}: ${PLACE.internet.split(" · ")[1]}, sin cifrar` : remote.length ? "Su configuración no se puede revisar desde aquí" : undefined,
      why: "Están en otras máquinas: el panel solo comprueba que respondan y mide su latencia.",
      source: "Internet",
      every: "5 min",
      checkedAt: at("5 min"),
      action: remote.length ? { label: "Probar en Red", to: "/red" } : undefined,
    },
    {
      id: "versions",
      cat: "red",
      title: "Versiones de los servidores",
      status: old.length ? "warn" : total ? "ok" : "na",
      value: old.length ? `${old.map((m) => `${m.name} ${m.v}`).join(", ")}` : total ? "Aceptan los clientes de la red" : "Sin servidores",
      detail: old.length ? "Sin ViaVersion, los clientes nuevos no pueden entrar ahí" : `${s.sw} acepta clientes hasta 1.21.4`,
      why: "El proxy acepta clientes de versiones recientes, pero cada servidor solo admite su propia versión salvo que tenga ViaVersion.",
      source: "Panel",
      every: "Diario",
      checkedAt: at("Diario"),
    },
    off({
      id: "latency",
      cat: "rendimiento",
      title: "Latencia hacia los servidores",
      status: far.some((b) => (b.reach?.ms ?? 0) > 60) ? "warn" : "ok",
      value: total ? net.backends.map((b) => `${b.name} ${b.serverId ? "<1" : b.reach ? (b.reach.ok ? b.reach.ms : "sin respuesta") : "sin probar"}${b.serverId || b.reach?.ok ? " ms" : ""}`).join(" · ") : "Sin servidores",
      why: "El tráfico de cada jugador pasa por el proxy antes de llegar al servidor. La latencia entre ambos se suma al ping de todos.",
      source: "Proceso",
      every: "30 s",
      checkedAt: at("30 s"),
    }),

    /* Memoria y Java */
    pick("heap"),
    pick("rss"),
    pick("gc"),
    {
      id: "java",
      cat: "memoria",
      title: "Versión de Java",
      status: facts ? (facts.javaMajor && facts.javaMajor < facts.javaNeed ? "error" : "ok") : "na",
      value: facts ? (facts.java ? `Java ${facts.java}` : `Java ${facts.javaMajor}`) : "Leyendo",
      detail: `${velocity ? "Velocity" : "BungeeCord"} ${s.v} requiere Java ${facts?.javaNeed ?? 17} o más`,
      why: "Las versiones actuales de Velocity y BungeeCord no arrancan con Java 8 u 11.",
      source: "Proceso",
      every: "Diario",
      checkedAt: at("Diario"),
      action: { label: "Cambiar en Ajustes", to: "/ajustes" },
    },
    pick("xmx"),

    /* Estabilidad */
    pick("crashes"),
    pick("unexpected"),
    pick("uptime"),

    /* Equipo */
    pick("disk"),
    pick("hostcpu"),
    pick("port"),

    /* Plugins */
    pick("loadfail"),
    pick("updates"),

    /* Respaldos */
    pick("lastbackup"),

    /* Seguridad */
    {
      id: "onlinemode",
      cat: "config",
      title: "Verificación de cuentas",
      status: net.onlineMode ? "ok" : "error",
      value: net.onlineMode ? "online-mode activo" : "online-mode apagado",
      detail: net.onlineMode ? "Vale para toda la red" : "Cualquiera entra a toda la red con el nombre de otro",
      why: "Los servidores de la red delegan en el proxy la verificación de cuentas. Si está apagada, ninguna cuenta se verifica.",
      source: "Archivos",
      every: "5 min",
      checkedAt: at("5 min"),
      action: net.onlineMode ? undefined : { label: "Activar en Ajustes", to: "/ajustes" },
    },
    {
      id: "fwdmode",
      cat: "config",
      title: "Modo de reenvío",
      status: signed(net.forwarding) ? "ok" : "warn",
      value: FORWARDING[net.forwarding].label,
      detail: signed(net.forwarding) ? `${net.forwarding === "modern" ? "Secreto" : "Token"} de ${net.secret.length} caracteres` : "Sin firma: la seguridad depende de que nadie llegue al puerto de los servidores",
      why: "Con firma, un servidor de atrás rechaza a quien intente entrar directo haciéndose pasar por el proxy.",
      source: "Archivos",
      every: "5 min",
      checkedAt: at("5 min"),
      action: { label: "Cambiar en Red", to: "/red" },
    },
    {
      id: "build",
      cat: "config",
      title: velocity ? "Versión de Velocity" : "Versión de BungeeCord",
      status: "ok",
      value: `${s.sw} ${s.v}`,
      why: "Las versiones nuevas del proxy corrigen fallos de seguridad y suman soporte para los clientes más recientes.",
      source: "Internet",
      every: "Diario",
      checkedAt: at("Diario"),
    },

    /* Panel */
    pick("workflows"),
    pick("https"),
    pick("twofa"),
  ];
  return list.filter(dropped);
}

/** La verificación en dos pasos es opcional, pero sin ella la comprobación queda en aviso. */
function twofaCheck(c: Check, f?: HealthFacts): Check {
  const on = hasTwofa(getMe());
  return on
    ? { ...c, title: "Verificación en dos pasos", status: "ok", value: "Activa en tu cuenta", detail: f && f.twofaTotal > 1 ? `${f.twofaWith} de ${f.twofaTotal} cuentas del panel la usan` : undefined }
    : { ...c, title: "Verificación en dos pasos", status: "warn", value: "Desactivada en tu cuenta", detail: "Tu cuenta solo está protegida por tu contraseña", action: { label: "Activar", to: "/cuenta/seguridad" } };
}

export const STATUS_ORDER: HStatus[] = ["error", "warn", "ok", "na"];

export function useHealth() {
  const srv = useServer();
  const st = useStore();
  const me = useMe();
  const gc = useGC(srv.info.id, srv.state);
  const id = srv.info.id;
  currentId = id;
  useFacts(id);
  const facts = st.facts[id];
  const th = thOf(id);
  const all = useMemo(() => build(srv, th, facts, gc).map((c) => (c.id === "twofa" ? twofaCheck(c, facts) : c)), [srv, facts, me?.twofaSince, gc]); // eslint-disable-line react-hooks/exhaustive-deps
  const ignored = facts?.prefs.ignored ?? [];
  const isIgnored = (c: Check) => ignored.includes(c.id);
  const active = all.filter((c) => !isIgnored(c));
  const count = (s: HStatus) => active.filter((c) => c.status === s).length;
  return {
    all,
    active,
    ignored: all.filter(isIgnored),
    errors: count("error"),
    warns: count("warn"),
    oks: count("ok"),
    nas: count("na"),
    scanIdx: st.scanIdx,
    scanAt: facts?.at ?? null,
    error: st.errors[id] || null,
  };
}

/** Avisa en notificaciones cuando una comprobación pasa a error. Se monta una sola vez en el marco del panel. */
export function useHealthWatcher() {
  const { notify, info } = useServer();
  const { active, errors } = useHealth();
  const key = active.map((c) => `${c.id}:${c.status}`).join("|");
  // La lista de Servidores muestra los problemas del servidor abierto.
  useEffect(() => void updateServer(info.id, { issues: errors }), [info.id, errors]);
  useEffect(() => {
    // Al cambiar de servidor se empieza de cero: no es un cambio de estado.
    const prev = watchedFor === info.id ? watched : null;
    watchedFor = info.id;
    watched = new Map(active.map((c) => [c.id, c.status]));
    if (!prev) return;
    active.forEach((c) => {
      if (c.status === "error" && prev.get(c.id) !== "error") notify({ kind: "error", title: `Salud: ${c.title}`, body: [c.value, c.detail].filter(Boolean).join(" · "), to: "/salud", key: `health:${c.id}` });
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);
}
let watched: Map<string, HStatus> | null = null;
let watchedFor = "";

/** Para el disparador de workflows: id → nombre. */
export const HEALTH_CHECKS: [string, string][] = [
  ["any", "Cualquier comprobación"],
  ["tps", "TPS"],
  ["mspt", "MSPT"],
  ["heap", "Memoria de Java"],
  ["disk", "Espacio en disco"],
  ["crashes", "Crashes"],
  ["loadfail", "Plugins que no cargaron"],
  ["lastbackup", "Último respaldo"],
  ["backupfail", "Respaldos fallidos"],
  ["port", "Puerto accesible"],
];

/* ---- Recolector de memoria: lo que lee el backend del registro de Java ---- */

type GCPart = Pick<Check, "status" | "value" | "detail" | "series" | "action">;
const GB = (mb: number) => `${fmtGB(mb / 1024)} GB`;

function gcPending(gc: GCStats | null): GCPart | null {
  if (!gc) return { status: "na", value: "Leyendo" };
  if (gc.state === "unsupported") return { status: "na", value: "No disponible", detail: "No se sabe qué versión de Java usa este servidor" };
  if (gc.state === "restart") return { status: "na", value: "Disponible al reiniciar", detail: "Empieza a medirse desde el próximo arranque" };
  return null;
}

function gcHeap(gc: GCStats | null, th: Thresholds): GCPart {
  const p = gcPending(gc);
  if (p) return p;
  if (!gc!.maxMB) return { status: "na", value: "Esperando la primera limpieza" };
  const pct = (gc!.heapMB / gc!.maxMB) * 100;
  const data = fillGaps(gc!.heap24.map((v) => v / 1024));
  return {
    status: pct > 95 ? "error" : pct > th.heap ? "warn" : "ok",
    value: `${GB(gc!.heapMB)} de ${GB(gc!.maxMB)}`,
    detail: `${Math.round(pct)} % ocupado tras limpiar · ${GB(gc!.peakMB)} antes`,
    action: pct > th.heap ? { label: "Subir memoria", to: "/ajustes#rendimiento" } : undefined,
    series: data ? { data, fmt: (v) => `${fmtGB(v)} GB`, lo: 0, hi: gc!.maxMB / 1024, threshold: { value: ((th.heap / 100) * gc!.maxMB) / 1024, label: `Aviso ${th.heap} %` } } : undefined,
  };
}

function gcPauses(gc: GCStats | null): GCPart {
  const p = gcPending(gc);
  if (p) return p;
  const g = gc!;
  const data = fillGaps(g.pause24);
  const series = data ? { data, fmt: (v: number) => `${Math.round(v)} ms`, lo: 0, hi: Math.max(100, ...data), threshold: { value: 50, label: "50 ms" } } : undefined;
  if (!g.pauses) return { status: "ok", value: "Sin pausas en la última hora", series };
  const status: HStatus = g.full >= 3 || g.maxPause > 500 ? "error" : g.full > 0 || g.maxPause > 100 ? "warn" : "ok";
  return {
    status,
    value: `Máx. ${Math.round(g.maxPause)} ms`,
    detail: `${g.pauses} en la última hora · media ${Math.round(g.avgPause)} ms${g.full ? ` · ${g.full} completas` : ""}`,
    action: status !== "ok" ? { label: "Subir memoria", to: "/ajustes#rendimiento" } : undefined,
    series,
  };
}

function gcLeak(gc: GCStats | null): GCPart {
  const p = gcPending(gc);
  if (p) return p;
  const g = gc!;
  if (g.hours < 3) return { status: "na", value: "Midiendo", detail: `Necesita 3 h de datos desde el arranque; lleva ${g.since ? duration(g.since) : "0 min"}` };
  const up = Math.round(g.growthPct);
  const status: HStatus = up > 50 ? "error" : up > 25 ? "warn" : "ok";
  return {
    status,
    value: up > 5 ? `Sube ${up} % desde el arranque` : `Estable en ${GB(g.heapMB)}`,
    detail: `${Math.round(g.hours)} h de datos`,
    action: status !== "ok" ? { label: "Revisar plugins", to: "/plugins" } : undefined,
  };
}
