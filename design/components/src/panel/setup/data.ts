import { useEffect, useRef, useState } from "react";
import { ApiError, api, messageOf } from "../api";
import { MACHINE, getMachine, getServers, getTarget, nodeQS, onTarget, useMachine, useServers, type Machine } from "../servers";
export { MACHINE };

/* Datos del asistente de creación y conexión. Todo sale del backend. */

export const useHasServer = () => useServers().length > 0;

/* ---------- Software ---------- */
export type SoftwareId = "paper" | "purpur" | "folia" | "spigot";
export const SOFTWARE: { id: SoftwareId; name: string; desc: string; note?: string; color: string }[] = [
  { id: "paper", name: "Paper", desc: "Alto rendimiento y estable. Compatible con plugins de Bukkit y Spigot.", note: "Recomendado", color: "#8EB8F2" },
  { id: "purpur", name: "Purpur", desc: "Basado en Paper, con más opciones de configuración y jugabilidad.", color: "#B69CF2" },
  { id: "folia", name: "Folia", desc: "Procesa cada región en su propio hilo. Pensado para servidores muy grandes; muchos plugins no son compatibles.", color: "#5FD1A8" },
  { id: "spigot", name: "Spigot", desc: "Se compila con BuildTools en esta máquina o se descarga ya compilado.", color: "#F2B72C" },
];

/** Una versión instalable, como la da /api/catalog/{software}. */
export type Version = { id: string; java: number; build?: string; experimental?: boolean; supported?: boolean; sources?: ("buildtools" | "mirror")[] };

const versionCache = new Map<string, Version[]>();
const versionWaiters = new Map<string, Promise<Version[]>>();

export function fetchVersions(sw: string) {
  const hit = versionCache.get(sw);
  if (hit) return Promise.resolve(hit);
  let p = versionWaiters.get(sw);
  if (!p) {
    p = api.get<Version[]>(`/api/catalog/${sw}`).then((v) => {
      versionCache.set(sw, v);
      return v;
    });
    p.finally(() => versionWaiters.delete(sw));
    versionWaiters.set(sw, p);
  }
  return p;
}

/** Versiones de un software. `error` trae el mensaje si la fuente no respondió. */
export function useVersions(sw: string | null) {
  const [state, setState] = useState<{ sw: string | null; list: Version[] | null; error: string | null }>(() => ({ sw, list: sw ? (versionCache.get(sw) ?? null) : null, error: null }));
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!sw) return;
    let live = true;
    fetchVersions(sw)
      .then((list) => live && setState({ sw, list, error: null }))
      .catch((e) => live && setState({ sw, list: null, error: messageOf(e) }));
    return () => {
      live = false;
    };
  }, [sw, attempt]);
  const current = state.sw === sw ? state : { sw, list: sw ? (versionCache.get(sw) ?? null) : null, error: null };
  return { ...current, retry: () => setAttempt((n) => n + 1) };
}

/* ---------- Versiones de Minecraft ---------- */

const nums = (v: string) => v.split(/[-+ ]/)[0].split(".").map((x) => Number(x) || 0);
/** Compara 1.8 < 1.21.4 < 26.1 < 26.1.1. */
export function cmpVersion(a: string, b: string) {
  const x = nums(a);
  const y = nums(b);
  for (let i = 0; i < Math.max(x.length, y.length); i++) {
    const d = (x[i] ?? 0) - (y[i] ?? 0);
    if (d) return d;
  }
  return 0;
}
/** Línea de una versión: 1.21.4 → 1.21, 26.1.2 → 26.1. */
export const family = (v: string) => nums(v).slice(0, 2).join(".");

/** Regla de Mojang para cuando no hay datos de la fuente. */
export function javaGuess(v: string) {
  const [a, m = 0, p = 0] = nums(v);
  if (a >= 26) return 25;
  if (m > 20 || (m === 20 && p >= 5)) return 21;
  if (m >= 18) return 17;
  if (m === 17) return 16;
  return 8;
}

/** Java que se pueden instalar (Eclipse Temurin). */
export const JAVA_CHOICES = [8, 11, 16, 17, 21, 25];
/** El que pide ViaVersion 5. */
export const VIA_JAVA = 17;
export const javaInstalled = (j: number) => !!getMachine()?.java.includes(j);
export const javaLine = (j: number) => (javaInstalled(j) ? `Java ${j} · ya instalado` : `Java ${j} · se descargará al crear el servidor (Eclipse Temurin)`);

/* ---------- Puertos ---------- */

/** Puertos ocupados: lo que escucha en la máquina más los servidores del panel. */
export function usedPorts(): Record<number, string> {
  const m: Record<number, string> = {};
  for (const [p, who] of Object.entries(getMachine()?.ports ?? {})) m[Number(p)] = who;
  for (const s of getServers().filter(onTarget)) m[s.port] = `${s.name} (UltraConsole)`;
  return m;
}
/** Primer puerto libre desde `from`. */
export function nextFreePort(from = 25565, skip: number[] = []) {
  const used = usedPorts();
  let p = from;
  while (used[p] || skip.includes(p)) p++;
  return p;
}
export const suggestedPort = () => nextFreePort();

/* ---------- Nombres ---------- */

/** Nombre al azar que no choca con nada: server-3fa9. */
export function randomName(prefix = "server") {
  for (;;) {
    const n = `${prefix}-${Math.floor(Math.random() * 0x10000).toString(16).padStart(4, "0")}`;
    if (!getServers().some((s) => s.id === n || s.name.toLowerCase() === n)) return n;
  }
}

/* Lo que dijo el backend de cada nombre en la máquina elegida (carpeta que ya existe, por ejemplo).
   undefined: no se preguntó todavía; null: sirve. */
const names = new Map<string, string | null>();
const nameKey = (n: string) => `${getTarget()}|${n.trim().toLowerCase()}`;
export const nameFromBackend = (n: string) => names.get(nameKey(n));

/** Pregunta al backend por el nombre (con una pausa mientras se escribe). Re-renderiza al llegar la respuesta. */
export function useNameCheck(name: string, on = true) {
  const [, setTick] = useState(0);
  useEffect(() => {
    const n = name.trim();
    if (!on || !n || names.has(nameKey(n))) return;
    let live = true;
    const t = setTimeout(() => {
      api
        .get<{ ok: boolean; message?: string }>(nodeQS(`/api/names?name=${encodeURIComponent(n)}`))
        .then((r) => {
          names.set(nameKey(n), r.ok ? null : (r.message ?? "Ese nombre no se puede usar."));
          if (live) setTick((x) => x + 1);
        })
        .catch(() => {});
    }, 300);
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [name, on]);
  return nameFromBackend(name);
}

/** Comprueba un puerto en el backend (incluye lo que esté escuchando ahora mismo). */
export function usePortCheck(port: number) {
  const [res, setRes] = useState<{ port: number; ok: boolean; message?: string } | null>(null);
  useEffect(() => {
    let live = true;
    const t = setTimeout(() => {
      api
        .get<{ ok: boolean; message?: string }>(nodeQS(`/api/ports/${port}`))
        .then((r) => live && setRes({ port, ...r }))
        .catch(() => live && setRes({ port, ok: true }));
    }, 350);
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [port]);
  return res && res.port === port ? res : null;
}

/* ---------- Compatibilidad (Via) ---------- */

export type ViaPlugin = { id: string; name: string; version: string; why: string };

/** Con un Java menor que 17 se instalan las compilaciones de Via rebajadas a Java 8. */
export type ViaJava8 = { java: number; need: number };

/** Plugins de Via que hacen falta para el rango elegido, con su versión real (Modrinth). */
export function useViaPlan(software: string, version: string, lo: string, hi: string, on: boolean, java = 0) {
  const [state, setState] = useState<{ key: string; plan: ViaPlugin[] | null; error: string | null; java8?: ViaJava8; note?: string }>({ key: "", plan: null, error: null });
  const key = `${software}|${version}|${lo}|${hi}|${java}`;
  useEffect(() => {
    if (!on || !software || !version) return;
    let live = true;
    const t = setTimeout(() => {
      api
        .post<{ plugins: ViaPlugin[] | null; java: number; java8: boolean; need: number; note?: string }>("/api/catalog/via", { software, version, lo, hi, java })
        .then((r) => live && setState({ key, plan: r.plugins ?? [], error: null, java8: r.java8 ? { java: r.java, need: r.need } : undefined, note: r.note }))
        .catch((e) => live && setState({ key, plan: null, error: messageOf(e) }));
    }, 250);
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [key, on, software, version, lo, hi, java]);
  if (!on) return { plan: [] as ViaPlugin[], error: null, loading: false, java8: undefined, note: undefined };
  return state.key === key ? { ...state, loading: false } : { plan: null, error: null, loading: true, java8: undefined, note: undefined };
}

/* ---------- Carpetas de la máquina (conectar existente) ---------- */

export type Entry = { name: string; path: string; modified: number; server?: { kind: "server" | "proxy"; software: string; version?: string } };

export function useBrowse(path: string) {
  const [state, setState] = useState<{ path: string; list: Entry[] | null; error: string | null; code?: string }>({ path: "", list: null, error: null });
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    let live = true;
    api
      .get<Entry[]>(nodeQS(`/api/fs?path=${encodeURIComponent(path)}`))
      .then((list) => live && setState({ path, list, error: null }))
      .catch((e) => live && setState({ path, list: null, error: messageOf(e), code: e instanceof ApiError ? e.code : undefined }));
    return () => {
      live = false;
    };
  }, [path, attempt]);
  const cur = state.path === path ? state : { path, list: null, error: null };
  return { ...cur, loading: cur.list === null && !cur.error, retry: () => setAttempt((n) => n + 1) };
}

export type Finding = { k: string; label: string; value: string; state: "ok" | "warn" | "error" | "info"; detail?: string; fix?: "eula" | "port" };

/** Lo que se leyó de velocity.toml o config.yml. */
export type FoundProxy = {
  port: number;
  host: string;
  forwarding: "modern" | "bungeeguard" | "legacy" | "none";
  online: boolean;
  motd: string;
  showMax: number;
  servers: { name: string; host: string; port: number }[];
  try: string[];
  hosts: { domain: string; to: string }[];
};

export type Running = { pid: number; user: string; since: number; ramMB?: number; unit?: string; session?: string };

/** Respuesta de /api/inspect: la carpeta leída más lo que el panel opina. */
export type Inspection = {
  dir: string;
  kind: "server" | "proxy" | "";
  software: string;
  version: string;
  build?: string;
  jar?: string;
  port?: number;
  maxPlayers?: number;
  onlineMode: boolean;
  eula: boolean;
  worlds?: { name: string; size: number }[];
  plugins?: string[];
  via?: string;
  start?: { file: string; ramMB?: number; aikar: boolean };
  size: number;
  proxy?: FoundProxy;
  running?: Running;
  rcon?: { port: number };
  findings: Finding[];
  java: number;
  managed?: string;
  move?: string;
  freePort: number;
  portBusy?: string;
  usable: boolean;
  problem?: string;
};

/** Listas siempre presentes: el backend puede mandarlas vacías como null (carpeta que no es un servidor). */
function normInspection(d: Inspection): Inspection {
  return {
    ...d,
    findings: d.findings ?? [],
    worlds: d.worlds ?? [],
    plugins: d.plugins ?? [],
    proxy: d.proxy ? { ...d.proxy, servers: d.proxy.servers ?? [], try: d.proxy.try ?? [], hosts: d.proxy.hosts ?? [] } : undefined,
  };
}

export function useInspect(dir: string | null) {
  const [state, setState] = useState<{ dir: string | null; data: Inspection | null; error: string | null }>({ dir: null, data: null, error: null });
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!dir) return;
    let live = true;
    api
      .post<Inspection>(nodeQS("/api/inspect"), { dir })
      .then((data) => live && setState({ dir, data: normInspection(data), error: null }))
      .catch((e) => live && setState({ dir, data: null, error: messageOf(e) }));
    return () => {
      live = false;
    };
  }, [dir, attempt]);
  const cur = state.dir === dir ? state : { dir, data: null, error: null };
  return { ...cur, loading: !!dir && !cur.data && !cur.error, retry: () => setAttempt((n) => n + 1) };
}

/** Caché de inspecciones para que los pasos del asistente compartan la misma lectura. */
const inspections = new Map<string, Inspection>();
export const rememberInspection = (i: Inspection) => inspections.set(i.dir, i);
export const inspectionOf = (dir: string | null) => (dir ? inspections.get(dir) : undefined);

/* ---------- Subidas ---------- */

export type Uploaded = { id: string; size: number; name: string; software?: string; version?: string };

/** Sube un archivo con progreso. El backend lo guarda aparte hasta que se use. */
export function upload(file: File, ext: ".zip" | ".jar", onProgress: (q: number) => void): { done: Promise<Uploaded>; cancel: () => void } {
  const xhr = new XMLHttpRequest();
  const done = new Promise<Uploaded>((resolve, reject) => {
    xhr.open("POST", nodeQS(`/api/uploads?ext=${ext}`));
    xhr.setRequestHeader("Content-Type", "application/octet-stream");
    xhr.upload.onprogress = (e) => e.lengthComputable && onProgress(e.loaded / e.total);
    xhr.onload = () => {
      let data: { id?: string; size?: number; software?: string; version?: string; message?: string } = {};
      try {
        data = JSON.parse(xhr.responseText);
      } catch {
        /* sin cuerpo */
      }
      if (xhr.status >= 200 && xhr.status < 300 && data.id) resolve({ id: data.id, size: data.size ?? file.size, name: file.name, software: data.software, version: data.version });
      else reject(new Error(data.message ?? "No se pudo subir el archivo."));
    };
    xhr.onerror = () => reject(new Error("Se cortó la conexión con el panel durante la subida."));
    xhr.onabort = () => reject(new Error("Subida cancelada."));
    xhr.send(file);
  });
  return { done, cancel: () => xhr.abort() };
}

export function humanBytes(b: number) {
  if (b >= 1 << 30) return `${(b / (1 << 30)).toFixed(1)} GB`;
  if (b >= 1 << 20) return `${Math.round(b / (1 << 20))} MB`;
  return `${Math.max(1, Math.round(b / 1024))} KB`;
}

/* ---------- Trabajos (instalación en curso) ---------- */

export type JobStage = { key: string; label: string; state: "wait" | "run" | "ok" | "fail" | "skip"; detail?: string; progress?: number };
export type Job = {
  id: string;
  kind: "create" | "connect" | "proxy" | "clone";
  serverId: string;
  title: string;
  stages: JobStage[];
  done: boolean;
  error?: string;
  log?: string[];
  result?: { port?: number; dir?: string; symlink?: boolean; manual?: { servers: string[]; secret: string; forwarding: string } };
};

/** Sigue un trabajo hasta que termina. */
export function useJob(id: string | null) {
  const [job, setJob] = useState<Job | null>(null);
  const [error, setError] = useState<string | null>(null);
  const doneRef = useRef(false);
  useEffect(() => {
    if (!id) return;
    doneRef.current = false;
    let live = true;
    let t = 0;
    const tick = async () => {
      try {
        const j = await api.get<Job>(`/api/jobs/${id}`);
        if (!live) return;
        setJob(j);
        setError(null);
        if (j.done) return;
      } catch (e) {
        if (!live) return;
        setError(messageOf(e));
        if (e instanceof ApiError && e.status === 404) return;
      }
      t = window.setTimeout(tick, 700);
    };
    void tick();
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [id]);
  return { job, error };
}

/** La máquina, pidiéndola si todavía no llegó. */
export function useMachineData(): Machine | null {
  const m = useMachine();
  return m;
}
