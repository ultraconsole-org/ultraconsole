import { api } from "./api";
import { MACHINE, getServer, getServers, refreshServers, updateServer, type Backend, type Forwarding, type ProxyNet, type ServerInfo } from "./servers";

/*
 * Redes con proxy (Velocity y BungeeCord). Un proxy recibe a los jugadores y los reparte entre servidores de atrás.
 * Lo delicado es por dónde se puede llegar a cada servidor de atrás:
 * - En esta máquina, el proxy entra por 127.0.0.1 y el servidor puede escuchar solo ahí: desde fuera no hay forma de llegar.
 * - En otra máquina, el proxy llega por la red, así que el puerto del servidor está abierto; lo que lo protege es el
 *   reenvío con firma (moderno o BungeeGuard) o un firewall en ese equipo que solo deje pasar al proxy.
 */

export const isProxy = (s?: Pick<ServerInfo, "kind"> | null) => s?.kind === "proxy";
export const proxyOf = (s: ServerInfo) => (s.behind ? getServer(s.behind) : undefined);

/* ---------- Dónde está cada servidor de atrás ---------- */
export type Place = "local" | "lan" | "internet";
export const isPrivateHost = (h: string) => /^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|127\.)/.test(h) || h === "localhost" || /\.(local|lan|internal)$/.test(h);
export const isLoopback = (h: string) => h.startsWith("127.") || h === "localhost";
export const placeOf = (b: Pick<Backend, "serverId" | "host">): Place => (b.serverId || isLoopback(b.host) ? "local" : isPrivateHost(b.host) ? "lan" : "internet");
export const PLACE: Record<Place, string> = { local: "Esta máquina", lan: "Otra máquina · red privada", internet: "Otra máquina · por Internet" };

/* ---------- Reenvío ---------- */
export const FORWARDING: Record<Forwarding, { label: string; desc: string }> = {
  modern: { label: "Moderno", desc: "Cada entrada lleva una firma hecha con el secreto. Los servidores rechazan a quien no la traiga." },
  bungeeguard: { label: "BungeeGuard", desc: "El reenvío de BungeeCord con un token que revisa el plugin BungeeGuard en cada servidor." },
  legacy: { label: "BungeeCord", desc: "Pasa la IP y la cuenta sin comprobar nada. Solo es seguro si nadie más puede llegar al puerto de los servidores." },
  none: { label: "Sin reenvío", desc: "Los servidores ven a todos con la IP del proxy y no saben qué cuenta trae cada jugador." },
};
/** Modos que ofrece cada proxy. BungeeCord no tiene el moderno. */
export const forwardingFor = (sw: string): Forwarding[] => (sw === "Velocity" ? ["modern", "bungeeguard", "legacy", "none"] : ["bungeeguard", "legacy", "none"]);
export const signed = (f: Forwarding) => f === "modern" || f === "bungeeguard";

/** Parte menor de 1.x; las versiones nuevas (26.1…) cuentan como más recientes que cualquier 1.x. */
const minor = (v: string) => {
  const [a, b] = v.split(".").map((x) => Number(x) || 0);
  return a > 1 ? 1000 : b;
};
/** El reenvío moderno lo entienden Paper y sus derivados desde 1.13. */
export const supportsModern = (s: Pick<ServerInfo, "sw" | "v">) => ["Paper", "Purpur", "Folia"].includes(s.sw) && minor(s.v) >= 13;
/** El modo que conviene para una red: moderno si el proxy y todos los servidores lo aceptan. */
export function bestForwarding(sw: string, servers: Pick<ServerInfo, "sw" | "v">[]): Forwarding {
  if (sw === "Velocity" && servers.every(supportsModern)) return "modern";
  return "bungeeguard";
}
/** Archivo que se toca en el servidor de atrás según el modo. */
export const backendConfig = (f: Forwarding, s: Pick<ServerInfo, "sw">) =>
  f === "modern" ? "config/paper-global.yml → proxies.velocity" : f === "none" ? "server.properties" : s.sw === "Spigot" ? "spigot.yml → bungeecord: true" : "spigot.yml → bungeecord: true · BungeeGuard";

export function newSecret() {
  const abc = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789";
  // Secreto de reenvío: aleatorio de verdad (crypto), 24 caracteres.
  const out: string[] = [];
  const buf = new Uint8Array(64);
  while (out.length < 24) {
    crypto.getRandomValues(buf);
    for (const b of buf) if (b < 256 - (256 % abc.length) && out.length < 24) out.push(abc[b % abc.length]);
  }
  return out.join("");
}
export const maskSecret = (s: string) => `${s.slice(0, 3)}${"•".repeat(Math.max(0, s.length - 3))}`;

/* ---------- Exposición ---------- */
export type Exposure = { level: "ok" | "warn" | "error"; title: string; detail: string; fix?: "bind" | "firewall" };

/** `proxy`: con él se sabe si el servidor del panel está en otra máquina; entonces se trata como uno externo. */
export function exposure(b: Backend, net: ProxyNet, proxy?: ServerInfo): Exposure {
  const f = FORWARDING[net.forwarding].label;
  const guard = net.forwarding === "modern" ? "El secreto" : "El token";
  const member = b.serverId ? getServer(b.serverId) : undefined;
  const away = !!member && !!proxy && otherMachine(proxy, member);
  if (b.serverId && !away) {
    const s = member;
    if (s?.bind === "local") return { level: "ok", title: "Solo por el proxy", detail: "No acepta conexiones directas." };
    if (signed(net.forwarding))
      return { level: "warn", title: "Abierto sin necesidad", detail: `Escucha en todas las interfaces. ${guard} rechaza entradas directas, pero el proxy está en la misma máquina y le basta 127.0.0.1.`, fix: "bind" };
    return { level: "error", title: "Se puede entrar sin el proxy", detail: `:${b.port} escucha en todas las interfaces y con reenvío ${f} cualquiera puede entrar con el nombre de otro jugador.`, fix: "bind" };
  }
  const place = placeOf({ host: b.host });
  const where = place === "internet" ? "Internet" : "la red privada";
  if (signed(net.forwarding)) {
    return place === "internet"
      ? { level: "warn", title: "Protegido por firma, tráfico sin cifrar", detail: `${guard} rechaza entradas que no vengan del proxy. Lo que pasa entre el proxy y ${b.host} viaja sin cifrar por Internet.` }
      : { level: "ok", title: "Protegido por firma", detail: `${guard} rechaza entradas que no vengan del proxy.` };
  }
  if (b.firewall) return { level: "warn", title: "Firewall confirmado, sin verificar", detail: `Se indicó que ${b.host} solo acepta conexiones de ${MACHINE.ip}. El panel no puede comprobarlo desde aquí.` };
  return { level: "error", title: `Cualquiera en ${where} puede entrar directo`, detail: `Con reenvío ${f}, ${b.host}:${b.port} acepta a quien llegue. Limita su firewall a ${MACHINE.ip} o cambia a un reenvío con firma.`, fix: "firewall" };
}

/** Lo peor de toda la red. */
export function worstExposure(p: ServerInfo) {
  const list = (p.net?.backends ?? []).map((b) => ({ b, e: exposure(b, p.net!, p) }));
  return { list, errors: list.filter((x) => x.e.level === "error"), warns: list.filter((x) => x.e.level === "warn") };
}

/* ---------- Cambios en la red ---------- */
export const backendsOf = (p: ServerInfo) => p.net?.backends ?? [];
export const membersOf = (p: ServerInfo) => backendsOf(p).flatMap((b) => (b.serverId ? (getServer(b.serverId) ?? []) : []));
/** Servidores del panel que se pueden sumar a este proxy. */
/** Servidores del panel que pueden entrar a la red: de cualquier máquina conectada, incluso los que ya están en
    otra red (la interfaz avisa). Los independientes van primero. */
export const candidatesFor = (p: ServerInfo) =>
  getServers()
    .filter((s) => !isProxy(s) && s.id !== p.id && s.control !== "observe" && (s.status ?? "ready") === "ready" && (!s.node || s.node.online) && !p.net?.backends.some((b) => b.serverId === s.id))
    .sort((a, b) => Number(!!a.behind) - Number(!!b.behind));
/** El servidor está en otra máquina que el proxy. */
export const otherMachine = (p: ServerInfo, s: ServerInfo) => (s.node?.id ?? "") !== (p.node?.id ?? "");

const PAPERISH = ["Paper", "Purpur", "Folia"];
const below = (v: string, ref: string) => {
  const a = v.split(".").map((x) => Number(x) || 0);
  const b = ref.split(".").map((x) => Number(x) || 0);
  for (let i = 0; i < 3; i++) if ((a[i] ?? 0) !== (b[i] ?? 0)) return (a[i] ?? 0) < (b[i] ?? 0);
  return false;
};
/** BungeeGuard lee el saludo con Paper desde 1.9.4; en Spigot o antes necesita ProtocolLib (el panel lo instala). */
export const needsProtocolLib = (s: Pick<ServerInfo, "sw" | "v">) => !PAPERISH.includes(s.sw) || below(s.v, "1.9.4");
/** La misma elección que hace el panel: ProtocolLib 5 pide Java 17. */
const protocolLib = (s: Pick<ServerInfo, "java">) => ((s.java ?? 17) >= 17 ? "5.4.0" : "4.8.0");

/** Qué se le hace a un servidor de atrás para recibir ese reenvío (plugins y archivos). */
export function forwardingSteps(s: Pick<ServerInfo, "sw" | "v" | "java">, f: Forwarding, onlySecret = false): string[] {
  const paper = PAPERISH.includes(s.sw);
  const paperFile = below(s.v, "1.19") ? "paper.yml" : "config/paper-global.yml";
  if (onlySecret) return f === "modern" ? [`Secreto nuevo en ${paperFile}`] : ["Token nuevo en plugins/BungeeGuard/config.yml"];
  if (f === "modern") return [`Activa el reenvío moderno en ${paperFile}`, "spigot.yml → bungeecord: false"];
  return [
    ...(f === "bungeeguard" ? ["Instala el plugin BungeeGuard", ...(needsProtocolLib(s) ? [`Instala ProtocolLib ${protocolLib(s)} si no lo tiene: BungeeGuard lo necesita en ${s.sw} ${s.v}`] : [])] : []),
    "spigot.yml → bungeecord: true",
    ...(s.sw === "Paper" && below(s.v, "1.9") ? ["bukkit.yml → bungeecord: true (PaperSpigot 1.8 lo lee de ahí)"] : []),
    ...(paper ? [`Apaga el reenvío moderno en ${paperFile}`] : []),
    ...(f === "bungeeguard" ? ["Token en plugins/BungeeGuard/config.yml"] : []),
  ];
}

const restartLine = (s: ServerInfo) =>
  s.state === "online" ? `Reinicio${s.players ? ` · ${s.players} ${s.players === 1 ? "jugador pasa" : "jugadores pasan"} por el aviso` : ""}` : "Se aplica al encenderlo";

/** Qué cambia en un servidor del panel al ponerlo detrás de un proxy. */
export function joinChanges(s: ServerInfo, net: Pick<ProxyNet, "forwarding">, newPort?: number, remote = false): string[] {
  return [
    ...(newPort && newPort !== s.port ? [`Puerto ${s.port} → ${newPort}`] : []),
    remote ? "Escucha en todas sus interfaces: el proxy está en otra máquina" : "Escucha solo en 127.0.0.1",
    "online-mode=false: las cuentas las verifica el proxy",
    ...forwardingSteps(s, net.forwarding),
    restartLine(s),
  ];
}

/** Qué cambia en cada servidor de la red al pasar a otro reenvío (o al cambiar solo el secreto). */
export function forwardingPlan(proxy: ServerInfo, members: ServerInfo[], f: Forwarding, onlySecret: boolean): { server: ServerInfo; steps: string[] }[] {
  const proxySteps =
    proxy.sw === "Velocity"
      ? [onlySecret ? "Secreto nuevo en forwarding.secret" : `velocity.toml → player-info-forwarding-mode = "${f}"`, ...(!onlySecret && signed(f) ? ["Secreto nuevo en forwarding.secret"] : [])]
      : [...(!onlySecret && f === "bungeeguard" ? ["Instala el plugin BungeeGuard"] : []), onlySecret ? "Token nuevo" : `config.yml → ip_forward: ${f !== "none"}`];
  return [
    { server: proxy, steps: [...proxySteps, proxy.state === "online" ? "Reinicio: los jugadores de la red vuelven a entrar" : "Se aplica al encenderlo"] },
    ...members.map((s) => ({ server: s, steps: [...forwardingSteps(s, f, onlySecret), restartLine(s)] })),
  ];
}

function patchNet(proxyId: string, fn: (n: ProxyNet) => ProxyNet): Promise<void> {
  const p = getServer(proxyId);
  return p?.net ? updateServer(proxyId, { net: fn(p.net) }) : Promise.resolve();
}
export const setNet = (proxyId: string, patch: Partial<ProxyNet>) => patchNet(proxyId, (n) => ({ ...n, ...patch }));

/** Velocity relee velocity.toml con `velocity reload`; BungeeCord no recarga config.yml de forma fiable y necesita reiniciar. */
export const needsRestart = (s?: Pick<ServerInfo, "sw">) => s?.sw === "BungeeCord";
/** Deja anotado un cambio escrito pero no aplicado; `live` conserva el orden con el que sigue funcionando el proxy. */
export function markPending(proxyId: string, what: string, live: string[]) {
  void patchNet(proxyId, (n) => ({ ...n, pending: [...new Set([...(n.pending ?? []), what])], live: n.live ?? live }));
}
/** Al arrancar o reiniciar, el proxy lee la configuración entera. */
export function clearPending(proxyId: string) {
  if (getServer(proxyId)?.net?.pending) void patchNet(proxyId, (n) => ({ ...n, pending: undefined, live: undefined }));
}

/** Pone un servidor del panel detrás del proxy: escucha en 127.0.0.1 y entra a la red. */
/** host: la dirección del servidor vista desde el proxy (otra máquina). secret: la red adopta ese secreto para que
    un servidor que ya está en otra red acepte a los dos proxies. */
/** `remote`: el servidor está en otra máquina; el proxy entra por host:port (puede ser un puerto publicado o un NAT)
 *  y el servidor conserva su propio puerto. */
export function joinNetwork(proxyId: string, serverId: string, port?: number, opts: { host?: string; secret?: string; remote?: boolean } = {}) {
  const s = getServer(serverId);
  if (!s) return Promise.resolve();
  const p = port ?? s.port;
  const remote = !!opts.remote;
  void updateServer(serverId, remote ? { behind: s.behind ?? proxyId, bind: "public" } : { behind: s.behind ?? proxyId, bind: s.bind === "public" && !!s.behind ? "public" : "local", port: p });
  return patchNet(proxyId, (n) => ({
    ...n,
    ...(opts.secret ? { secret: opts.secret } : {}),
    backends: [...n.backends.filter((b) => b.serverId !== serverId), { name: s.id, serverId, host: opts.host ?? "127.0.0.1", port: p }],
    try: n.try.length ? n.try : [s.id],
  }));
}
export function addExternal(proxyId: string, b: Backend) {
  return patchNet(proxyId, (n) => ({ ...n, backends: [...n.backends.filter((x) => x.name !== b.name), b], try: n.try.length ? n.try : [b.name] }));
}
/** Saca un servidor de la red. Si es del panel vuelve a escuchar en todas las interfaces y a verificar cuentas. */
export function leaveNetwork(proxyId: string, name: string) {
  const p = getServer(proxyId);
  const b = p?.net?.backends.find((x) => x.name === name);
  if (!p || !b) return Promise.resolve();
  if (b.serverId) void updateServer(b.serverId, { behind: undefined, bind: "public" });
  return patchNet(proxyId, (n) => ({ ...n, backends: n.backends.filter((x) => x.name !== name), try: n.try.filter((x) => x !== name), hosts: n.hosts.filter((h) => h.to !== name) }));
}
/** Un servidor del panel que escucha en todas las interfaces pasa a escuchar solo en 127.0.0.1. */
export const bindLocal = (serverId: string) => updateServer(serverId, { bind: "local" });
/** Al quitar un proxy del panel, sus servidores vuelven a ser independientes. */
export function dissolve(proxyId: string) {
  for (const s of getServers()) if (s.behind === proxyId) void updateServer(s.id, { behind: undefined, bind: "public" });
}

export type Reach = { ok: boolean; ms: number; at: number; error?: string };
/** Abre una conexión desde esta máquina hasta un servidor que ya está en la red (el resultado queda guardado). */
export async function testReach(proxyId: string, name: string) {
  const r = await api.post<Reach>(`/api/servers/${encodeURIComponent(proxyId)}/net/reach`, { name });
  await refreshServers();
  return r;
}
/** Igual, para una dirección que todavía no está en la red. */
export const testAddress = (proxyId: string, host: string, port: number) => api.post<Reach>(`/api/servers/${encodeURIComponent(proxyId)}/net/reach`, { host, port });

/** Dirección pública para entrar. */
export const publicAddress = (port: number) => `${MACHINE.ip}${port === 25565 ? "" : `:${port}`}`;
