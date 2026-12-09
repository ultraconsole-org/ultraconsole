import { toast } from "@heroui/react";
import { api, messageOf } from "./api";
import { navigate } from "./router";
import { getServer, power, refreshServers, type PowerAction, type ProxyNet, type ServerInfo } from "./servers";
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { canOn, useAccess } from "./team";
import { chime } from "./sound";

/* Servidor abierto en el panel: estado, consola, jugadores y métricas que manda el backend. */

export type ServerState = "online" | "stopping" | "offline" | "starting" | "restarting";
export type Level = "info" | "warn" | "error" | "ok" | "chat" | "cmd";
export type Line = { id: number; t: string; level: Level; msg: string };
export type ActivityKind = "join" | "leave" | "restart" | "backup" | "warn" | "error" | "task" | "stop" | "start";
export type Activity = { id: number; at: number; kind: ActivityKind; text: string };
export type Player = { name: string; since: number; world: string };

export const MAX_PLAYERS = 20;
/** Tope de líneas en memoria para la consola (chat incluido). Lo más viejo se descarta. */
/** Líneas de consola que se guardan en memoria. Es un ajuste de este navegador (Ajustes del panel). */
export let MAX_LINES = Math.min(5000, Math.max(100, Number(localStorage.getItem("uc-console-lines")) || 500));
export function setMaxLines(n: number) {
  MAX_LINES = Math.min(5000, Math.max(100, Math.round(n)));
  localStorage.setItem("uc-console-lines", String(MAX_LINES));
}

export type NotifKind = "error" | "warn" | "ok" | "info";
export type Notif = { id: number; at: number; kind: NotifKind; title: string; body?: string; to?: string; read: boolean };
const clock = (d = new Date()) => d.toLocaleTimeString("es-MX", { hour12: false });
let lid = 0;
let aid = 0;
const min = 60_000;

type Ctx = {
  state: ServerState;
  players: Player[];
  lines: Line[];
  tps: number[];
  mspt: number[];
  /** "ok" con lecturas reales; "pending" esperando la primera; "unsupported" si el software no lo informa. */
  ticks: "ok" | "pending" | "unsupported";
  /** El servidor informa el MSPT (Paper y Purpur desde 1.15.2). */
  hasMspt: boolean;
  cpu: number[];
  ram: number[];
  activity: Activity[];
  startedAt: number;
  start: () => void;
  stop: () => void;
  restart: () => void;
  send: (cmd: string) => void;
  kick: (name: string) => void;
  clearView: () => void;
  notifs: Notif[];
  /** Guarda un aviso en el servidor. Con `key`, varias pestañas no lo repiten. */
  notify: (n: { kind: NotifKind; title: string; body?: string; to?: string; key?: string }) => void;
  markRead: (id?: number) => void;
  browserNotif: boolean;
  setBrowserNotif: (v: boolean) => void;
  whitelist: boolean;
  /** Enciende o apaga la whitelist (con el servidor apagado se escribe en server.properties). */
  setWhitelist: (on: boolean) => Promise<void>;
  info: ServerInfo;
};

const ServerCtx = createContext<Ctx | null>(null);

export function useServer() {
  const c = useContext(ServerCtx);
  if (!c) throw new Error("useServer fuera de ServerProvider");
  return c;
}

/** Para páginas que también se abren sin servidor (el asistente de creación). */
export const useServerMaybe = () => useContext(ServerCtx);

/** Servidores de atrás que están encendidos, en el orden en que se intenta meter a quien entra. */
export function onlineTargets(net?: ProxyNet): string[] {
  if (!net) return [];
  const up = (name: string) => {
    const b = net.backends.find((x) => x.name === name);
    if (!b) return false;
    return b.serverId ? getServer(b.serverId)?.state === "online" : b.reach?.ok !== false;
  };
  const order = net.live ?? net.try;
  return [...order, ...net.backends.map((b) => b.name).filter((n) => !order.includes(n))].filter(up);
}

export function ServerProvider({ server, children }: { server: ServerInfo; children: ReactNode }) {
  const isPx = server.kind === "proxy";
  const state = server.state;
  const id = server.id;
  const managed = server.control !== "observe" && server.status === "ready";

  // Jugadores: los nombres que da la lista del juego; la hora de entrada es la primera vez que se vieron.
  const seen = useRef(new Map<string, number>());
  const namesKey = (server.names ?? []).map((n) => `${n}@${server.where?.[n] ?? ""}`).join("\n");
  const players = useMemo<Player[]>(() => {
    const now = Date.now();
    const list = server.names ?? [];
    for (const n of [...seen.current.keys()]) if (!list.includes(n)) seen.current.delete(n);
    return list.map((name) => {
      if (!seen.current.has(name)) seen.current.set(name, now);
      return { name, since: seen.current.get(name)!, world: isPx ? (server.where?.[name] ?? "") : "Overworld" };
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [namesKey, isPx]);

  // Consola: se lee el registro del servidor desde el último punto leído.
  const [lines, setLines] = useState<Line[]>([]);
  const push = useCallback((level: Level, msg: string) => setLines((l) => [...l.slice(-(MAX_LINES - 1)), { id: lid++, t: clock(), level, msg }]), []);
  // La consola solo se lee con permiso para verla (en Consola o en Registros).
  const access = useAccess();
  const readsConsole = canOn(access, id, "consola.view") || canOn(access, id, "registros.view");
  useEffect(() => {
    setLines([]);
    if (server.control === "observe" || !readsConsole) return;
    let live = true;
    let t = 0;
    let from: number | undefined;
    const tick = async () => {
      let failed = false;
      try {
        // Con wait=1 el panel responde apenas el servidor escribe algo.
        const r = await api.get<{ lines: string[]; next: number }>(`/api/servers/${encodeURIComponent(id)}/console${from === undefined ? "" : `?from=${from}&wait=1`}`);
        if (!live) return;
        // El archivo se recortó o se rehízo: se vuelve a leer la cola.
        if (from !== undefined && r.next < from) from = undefined;
        else from = r.next;
        if (r.lines.length) setLines((l) => [...l, ...r.lines.map(parseLine)].slice(-MAX_LINES));
      } catch {
        failed = true; // se reintenta en la próxima vuelta
      }
      if (live) t = window.setTimeout(tick, failed || from === undefined ? 1200 : document.visibilityState === "visible" ? 0 : 3000);
    };
    void tick();
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [id, server.control, server.status, readsConsole]);

  // Métricas del backend: CPU y memoria del proceso, y TPS/MSPT leídos con los comandos tps y mspt.
  const zeros = (v = 0) => Array(60).fill(v) as number[];
  const [cpu, setCpu] = useState(() => zeros());
  const [ram, setRam] = useState(() => zeros());
  const [tps, setTps] = useState(() => zeros(20));
  const [mspt, setMspt] = useState(() => zeros());
  const ticks = server.ticks ?? "unsupported";
  const hasMspt = ticks === "ok" && server.mspt != null;
  const liveRef = useRef({ cpu: server.cpu, mem: server.memMB ?? 0, on: state === "online", tps: server.tps, mspt: server.mspt });
  liveRef.current = { cpu: server.cpu, mem: server.memMB ?? 0, on: state === "online", tps: server.tps, mspt: server.mspt };
  useEffect(() => {
    const roll = (arr: number[], v: number) => [...arr.slice(1), v];
    const tick = () => {
      const x = liveRef.current;
      setCpu((a) => roll(a, x.on ? x.cpu : 0));
      setRam((a) => roll(a, x.on ? x.mem / 1024 : 0));
      setTps((a) => roll(a, x.on && x.tps != null ? x.tps : a[a.length - 1]));
      setMspt((a) => roll(a, x.on && x.mspt != null ? x.mspt : a[a.length - 1]));
    };
    tick();
    const t = setInterval(tick, 3000);
    return () => clearInterval(t);
  }, [id]);

  // Actividad y avisos: lo que cambió entre una lectura y la siguiente.
  const [activity, setActivity] = useState<Activity[]>([]);
  const [notifs, setNotifs] = useState<Notif[]>([]);
  const [browserNotif, setBrowserNotifState] = useState(() => localStorage.getItem("uc-browser-notif") === "1");
  const browserRef = useRef(browserNotif);
  browserRef.current = browserNotif;
  const setBrowserNotif = useCallback((v: boolean) => {
    localStorage.setItem("uc-browser-notif", v ? "1" : "0");
    setBrowserNotifState(v);
  }, []);
  const nameRef = useRef(server.name);
  nameRef.current = server.name;

  // Los avisos viven en el servidor: se leen al abrir y cada pocos segundos. Los nuevos suenan una sola vez
  // por navegador (el último visto queda en localStorage, así otra pestaña no lo repite).
  const loadNotifs = useCallback(async () => {
    let list: Notif[];
    try {
      list = (await api.get<(Omit<Notif, "read"> & { read: boolean })[]>(`/api/servers/${encodeURIComponent(id)}/notifications`)).map((n) => ({ ...n, body: n.body || undefined, to: n.to || undefined }));
    } catch {
      return;
    }
    setNotifs(list);
    const seenKey = `uc-notif-seen:${id}`;
    const top = list[0]?.id ?? 0;
    const seen = Number(localStorage.getItem(seenKey) ?? -1);
    if (top <= seen) return;
    localStorage.setItem(seenKey, String(top));
    if (seen < 0) return; // primera vez en este navegador: lo anterior no suena
    const fresh = list.filter((n) => n.id > seen && !n.read);
    if (!fresh.length) return;
    // El sonido acompaña a los avisos de escritorio: si están apagados, nada suena.
    if (browserRef.current) chime(fresh.some((n) => n.kind === "error") ? "error" : fresh.some((n) => n.kind === "warn") ? "warn" : fresh[0].kind);
    if (browserRef.current && "Notification" in window && Notification.permission === "granted" && (document.hidden || !document.hasFocus())) {
      for (const n of fresh.slice(0, 3)) {
        const w = new Notification(`${nameRef.current} · ${n.title}`, { body: n.body, tag: `uc-${id}-${n.id}` });
        w.onclick = () => {
          window.focus();
          if (n.to) navigate(n.to);
        };
      }
    }
  }, [id]);
  useEffect(() => {
    setNotifs([]);
    void loadNotifs();
    const t = window.setInterval(() => void loadNotifs(), 8000);
    return () => clearInterval(t);
  }, [loadNotifs]);

  const notify = useCallback(
    (n: { kind: NotifKind; title: string; body?: string; to?: string; key?: string }) => {
      void api
        .post(`/api/servers/${encodeURIComponent(id)}/notifications`, n)
        .then(() => loadNotifs())
        .catch(() => undefined);
    },
    [id, loadNotifs],
  );
  const markRead = useCallback(
    (nid?: number) => {
      setNotifs((l) => l.map((x) => (nid === undefined || x.id === nid ? { ...x, read: true } : x)));
      void api.post(`/api/servers/${encodeURIComponent(id)}/notifications/read`, { ids: nid === undefined ? null : [nid] }).catch(() => void loadNotifs());
    },
    [id, loadNotifs],
  );
  const log = useCallback((kind: ActivityKind, text: string) => setActivity((a) => [{ id: aid++, at: Date.now(), kind, text }, ...a].slice(0, 30)), []);

  const prevState = useRef(state);
  useEffect(() => {
    const prev = prevState.current;
    prevState.current = state;
    if (prev === state) return;
    const what = isPx ? "Proxy" : "Servidor";
    if (state === "online" && prev !== "online") {
      log(prev === "restarting" ? "restart" : "start", prev === "restarting" ? "Reinicio completado" : `${what} en línea`);
      void loadNotifs();
    } else if (state === "offline" && prev !== "offline") {
      if (server.crashed) {
        log("error", "Se detuvo por un error");
        void loadNotifs();
      } else log("stop", `${what} detenido`);
    }
  }, [state, server.crashed, isPx, log, loadNotifs]);

  const prevNames = useRef<string[] | null>(null);
  useEffect(() => {
    const now = server.names ?? [];
    const before = prevNames.current;
    prevNames.current = now;
    if (!before) return;
    for (const n of now) if (!before.includes(n)) log("join", `${n} entró`);
    for (const n of before) if (!now.includes(n)) log("leave", `${n} salió`);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [namesKey]);

  const startedAt = server.since ?? server.addedAt;

  const act = useCallback(
    (action: PowerAction) => {
      if (!managed) {
        toast.danger(server.control === "observe" ? "Este servidor solo se observa" : "Todavía se está instalando", {
          description: server.control === "observe" ? "Se enciende y apaga fuera de UltraConsole." : "Espera a que termine.",
        });
        return;
      }
      power(id, action).catch((e) => {
        toast.danger("No se pudo completar", { description: messageOf(e) });
        push("error", messageOf(e));
      });
    },
    [id, managed, server.control, push],
  );
  const start = useCallback(() => act("start"), [act]);
  const stop = useCallback(() => act("stop"), [act]);
  const restart = useCallback(() => act("restart"), [act]);

  const send = useCallback(
    (raw: string) => {
      const cmd = raw.trim().replace(/^\//, "");
      if (!cmd) return;
      push("cmd", cmd);
      api.post(`/api/servers/${encodeURIComponent(id)}/command`, { command: cmd }).catch((e) => push("error", messageOf(e)));
    },
    [id, push],
  );
  const kick = useCallback((name: string) => send(`kick ${name}`), [send]);
  const clearView = useCallback(() => setLines([]), []);
  // Lo que dice server.properties; mientras se aplica un cambio manda lo que pidió el usuario.
  const [wlWant, setWlWant] = useState<boolean | null>(null);
  const whitelist = wlWant ?? !!server.whitelist;
  useEffect(() => {
    if (wlWant !== null && !!server.whitelist === wlWant) setWlWant(null);
  }, [server.whitelist, wlWant]);
  const setWhitelist = useCallback(
    async (on: boolean) => {
      setWlWant(on);
      try {
        await api.post(`/api/servers/${encodeURIComponent(id)}/whitelist`, { on });
        window.setTimeout(() => void refreshServers(), 1200);
        window.setTimeout(() => setWlWant(null), 6000);
      } catch (e) {
        setWlWant(null);
        throw e;
      }
    },
    [id],
  );

  const value = useMemo(
    () => ({ state, players, lines, tps, mspt, ticks, hasMspt, cpu, ram, activity, startedAt, start, stop, restart, send, kick, clearView, notifs, notify, markRead, browserNotif, setBrowserNotif, whitelist, setWhitelist, info: server }),
    [server, state, players, lines, tps, mspt, ticks, hasMspt, cpu, ram, activity, startedAt, start, stop, restart, send, kick, clearView, notifs, notify, markRead, browserNotif, setBrowserNotif, whitelist, setWhitelist],
  );
  return <ServerCtx.Provider value={value}>{children}</ServerCtx.Provider>;
}

/** Una línea del registro de Minecraft, Velocity o BungeeCord a nivel y hora. */
const ANSI = new RegExp(String.fromCharCode(27) + "\\[[0-9;]*[A-Za-z]", "g");
export function parseLine(raw: string): Line {
  const s = raw.replace(ANSI, "");
  // [12:41:03 INFO]: msg  ·  [12:41:03] [Server thread/INFO]: msg  ·  [12:41:03 INFO] [Velocity]: msg
  const m = s.match(/^\[(\d{2}:\d{2}:\d{2})(?:\s+(INFO|WARN|WARNING|ERROR|SEVERE|FATAL|DEBUG))?\]\s*(?:\[[^\]]*?\/(INFO|WARN|ERROR|FATAL|DEBUG)\]\s*)?:?\s?(.*)$/);
  const t = m?.[1] ?? clock();
  const lv = (m?.[2] ?? m?.[3] ?? "").toUpperCase();
  const msg = m ? m[4] : s;
  let level: Level = "info";
  if (lv === "ERROR" || lv === "FATAL" || lv === "SEVERE") level = "error";
  else if (lv === "WARN" || lv === "WARNING") level = "warn";
  else if (/^(\[Not Secure\] )?<[^>]+> /.test(msg) || /^\[Server\] /.test(msg)) level = "chat";
  else if (/^Done \(|^Listening on |^\[UltraConsole\]/.test(msg)) level = "ok";
  else if (!m && /Exception|^\s+at /.test(s)) level = "error";
  return { id: lid++, t, level, msg };
}

/* Utilidades de formato */
export const last = (a: number[]) => a[a.length - 1] ?? 0;
export function ago(ts: number) {
  const s = Math.max(0, Math.round((Date.now() - ts) / 1000));
  if (s < 60) return "ahora";
  const m = Math.round(s / 60);
  if (m < 60) return `hace ${m} min`;
  const h = Math.floor(m / 60);
  if (h < 24) return `hace ${h} h`;
  return `hace ${Math.floor(h / 24)} d`;
}
export function duration(ts: number) {
  const m = Math.max(0, Math.floor((Date.now() - ts) / min));
  const d = Math.floor(m / 1440);
  const h = Math.floor((m % 1440) / 60);
  if (d) return `${d} d ${h} h`;
  if (h) return `${h} h ${m % 60} min`;
  return `${m} min`;
}
