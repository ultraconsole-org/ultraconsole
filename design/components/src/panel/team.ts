import { useEffect, useSyncExternalStore } from "react";
import { api } from "./api";
import { getMe, useMe, type Access } from "./auth";

/* Usuarios, roles y permisos del panel. El servidor decide y exige todo: aquí solo se lee y se pide. */

/* ======================= Catálogo de permisos ======================= */

export type Action = { id: string; label: string };
export type PageDef = { id: string; label: string; actions: Action[]; proxy?: boolean; server?: boolean };

/** Páginas de cada servidor. "Ver" es entrar a la página; las acciones son lo que se puede hacer dentro. Igual que en account/access.go. */
export const PAGES: PageDef[] = [
  { id: "resumen", label: "Resumen", actions: [{ id: "power", label: "Encender, detener y reiniciar" }] },
  { id: "consola", label: "Consola", actions: [{ id: "cmd", label: "Enviar comandos" }] },
  {
    id: "jugadores",
    label: "Jugadores",
    actions: [
      { id: "mod", label: "Expulsar, banear y enviar mensajes" },
      { id: "admin", label: "Operadores y whitelist" },
    ],
  },
  { id: "red", label: "Red", proxy: true, actions: [{ id: "edit", label: "Servidores, entrada, dominios y reenvío" }] },
  { id: "mundos", label: "Mundos", server: true, actions: [{ id: "edit", label: "Subir, regenerar, borrar y cambiar distancia o dificultad" }] },
  { id: "plugins", label: "Plugins", actions: [{ id: "edit", label: "Instalar, actualizar y quitar" }] },
  {
    id: "archivos",
    label: "Archivos",
    actions: [
      { id: "edit", label: "Editar, subir y transferir" },
      { id: "delete", label: "Borrar y mover a otro servidor" },
    ],
  },
  {
    id: "respaldos",
    label: "Respaldos",
    actions: [
      { id: "create", label: "Crear" },
      { id: "restore", label: "Restaurar y borrar" },
    ],
  },
  { id: "datapacks", label: "Datapacks", server: true, actions: [{ id: "edit", label: "Instalar y quitar" }] },
  { id: "salud", label: "Salud", actions: [{ id: "edit", label: "Ignorar avisos y cambiar umbrales" }] },
  {
    id: "tareas",
    label: "Workflows",
    actions: [
      { id: "run", label: "Ejecutar y cancelar" },
      { id: "edit", label: "Crear y editar (solo con pasos que también pueda hacer)" },
    ],
  },
  { id: "registros", label: "Registros", actions: [] },
  {
    id: "ajustes",
    label: "Ajustes",
    actions: [
      { id: "edit", label: "Cambiar ajustes" },
      { id: "clone", label: "Clonar (además necesita crear servidores)" },
      { id: "archive", label: "Comprimir el servidor entero" },
      { id: "migrate", label: "Migrar a otra máquina (además necesita crear servidores)" },
      { id: "remove", label: "Quitar del panel y borrar" },
    ],
  },
];

/** Permisos del panel entero, no de un servidor. */
export const GLOBAL_PERMS: { id: string; label: string; desc: string }[] = [
  { id: "servers.create", label: "Crear y conectar servidores", desc: "Agregar servidores y proxies al panel, y explorar las carpetas de la máquina para conectarlos" },
  { id: "servers.remove", label: "Quitar servidores del panel", desc: "Los archivos se quedan en la máquina" },
  { id: "users.manage", label: "Usuarios y roles", desc: "Invitar, asignar roles y restablecer accesos de quien tenga menos permisos. Solo puede dar los permisos que tiene." },
];

/** Lo que solo hace el propietario: no se puede dar con ningún rol. */
export const OWNER_ONLY = ["Transferir la propiedad del panel", "Eliminar o cambiar al propietario", "Ajustes globales del panel (dominio y HTTPS)"];

export const view = (page: string) => `${page}.view`;
export const act = (page: string, a: string) => `${page}.${a}`;
export const ALL_PERMS = [...PAGES.flatMap((p) => [view(p.id), ...p.actions.map((a) => act(p.id, a.id))]), ...GLOBAL_PERMS.map((g) => g.id)];
const GLOBAL_IDS = new Set(GLOBAL_PERMS.map((g) => g.id));

/* ======================= Lo que puede quien usa el panel ======================= */

const NONE: Access = { owner: false, global: [], all: [], servers: {} };
const accessOf = (me: { access?: Access } | null) => me?.access ?? NONE;

/** ¿Puede hacer `perm` en el servidor? */
export function canOn(a: Access, server: string, perm: string) {
  return a.owner || a.all.includes(perm) || !!a.servers[server]?.includes(perm);
}
/** ¿Tiene el permiso del panel? */
export const hasGlobal = (a: Access, perm: string) => a.owner || a.global.includes(perm);
/** ¿Ve algo del servidor? */
export const seesServer = (a: Access, server: string) => a.owner || a.all.length > 0 || (a.servers[server]?.length ?? 0) > 0;
/** ¿Puede dar `perm` en esos servidores? (Para armar un rol: no se da lo que no se tiene.) */
export function canGive(a: Access, perm: string, servers: "all" | string[]) {
  if (a.owner) return true;
  if (GLOBAL_IDS.has(perm)) return a.global.includes(perm);
  if (servers === "all") return a.all.includes(perm);
  return servers.every((s) => canOn(a, s, perm));
}

export const useAccess = () => accessOf(useMe());
export const getAccess = () => accessOf(getMe());
/** Atajo para páginas de un servidor: `can("archivos.edit")`. */
export function useCan(server: string) {
  const a = useAccess();
  return (perm: string) => canOn(a, server, perm);
}

/* ======================= Modelo ======================= */

export type Role = {
  id: string;
  name: string;
  perms: string[];
  /** "all" incluye los servidores que se agreguen después. */
  servers: "all" | string[];
  /** El rol del propietario: tiene todo y no se edita. */
  owner?: boolean;
  createdAt: number;
  /** Quien pregunta puede darlo. */
  grantable: boolean;
  /** Quien pregunta puede cambiarlo o borrarlo. */
  editable: boolean;
};
export type Grant = { roleId: string; until: number | null; by: string; at: number };
export type LinkState = { expires: number; sentAt: number };
export type Member = {
  id: string;
  name: string;
  email: string;
  grants: Grant[];
  status: "active" | "invited" | "suspended";
  twofa: boolean;
  lastSeen: number | null;
  /** Invitación pendiente: enlace de un solo uso, ligado a este email. El token no vuelve a mostrarse. */
  invite?: LinkState;
  /** Restablecimiento de contraseña pendiente. */
  reset?: LinkState;
  owner?: boolean;
  createdAt: number;
  /** Quien pregunta la puede administrar. */
  manageable: boolean;
};
type Team = { roles: Role[]; members: Member[]; loaded: boolean; error: string | null };

export const INVITE_HOURS = 48;

let team: Team = { roles: [], members: [], loaded: false, error: null };
const subs = new Set<() => void>();
function set(next: Partial<Team>) {
  team = { ...team, ...next };
  subs.forEach((f) => f());
}

let inflight: Promise<void> | null = null;
/** Vuelve a leer usuarios y roles del servidor. */
export function loadTeam() {
  inflight ??= api
    .get<{ roles: Role[]; members: Member[] }>("/api/team")
    .then((t) => set({ roles: t.roles, members: t.members, loaded: true, error: null }))
    .catch((e) => set({ loaded: true, error: e instanceof Error ? e.message : "No se pudo leer el equipo." }))
    .finally(() => (inflight = null));
  return inflight;
}

export function useTeam() {
  useEffect(() => {
    void loadTeam();
  }, []);
  return useSyncExternalStore(
    (f) => (subs.add(f), () => subs.delete(f)),
    () => team,
  );
}
export const getTeam = () => team;

/* ======================= Lectura ======================= */

/** Roles vigentes: los temporales vencidos no cuentan. */
export const liveGrants = (m: Member, now = Date.now()) => m.grants.filter((g) => g.until === null || g.until > now);
export const roleOf = (id: string) => team.roles.find((r) => r.id === id);
export const membersWith = (roleId: string) => team.members.filter((m) => liveGrants(m).some((g) => g.roleId === roleId));
export const meId = () => getMe()?.id ?? "";

/* ======================= Cambios (los comprueba el servidor) ======================= */

export type Proof = { code: string } | { password: string };
/** Enlace recién creado: el token solo se ve en esta respuesta. */
export type NewLink = { id: string; token: string; expires: number };

async function after<T>(p: Promise<T>) {
  try {
    return await p;
  } finally {
    await loadTeam();
  }
}
const mem = (id: string) => `/api/team/members/${encodeURIComponent(id)}`;

export const invite = (email: string, name: string, roleId: string, until: number | null) => after(api.post<NewLink>("/api/team/invites", { email, name, roleId, until }));
/** Un enlace nuevo invalida el anterior. */
export const resendInvite = (id: string) => after(api.post<NewLink>(`${mem(id)}/invite`));
export const requestReset = (id: string, proof: Proof) => after(api.post<NewLink>(`${mem(id)}/reset`, proof));
export const clearTwofa = (id: string, proof: Proof) => after(api.post(`${mem(id)}/twofa`, proof));
export const setSuspended = (id: string, on: boolean, proof?: Proof) => after(api.post(`${mem(id)}/suspend`, { on, ...proof }));
export const removeMember = (id: string, proof?: Proof) => after(api.post(`${mem(id)}/remove`, proof ?? {}));
export const addGrant = (id: string, roleId: string, until: number | null) => after(api.post(`${mem(id)}/grants`, { roleId, until }));
export const removeGrant = (id: string, roleId: string) => after(api.del(`${mem(id)}/grants/${encodeURIComponent(roleId)}`));

/** Crea (id vacío) o guarda un rol. */
export const saveRole = (r: Pick<Role, "id" | "name" | "perms" | "servers">) => after(api.post<Role>("/api/team/roles", { id: r.id, name: r.name, perms: r.perms, servers: r.servers }));
/** Al borrar un rol, quien lo tenía lo pierde. */
export const deleteRole = (id: string) => after(api.del(`/api/team/roles/${encodeURIComponent(id)}`));

/* ======================= Enlaces (sin sesión) ======================= */

export type PublicLink = { kind: "invite" | "reset"; email: string; name: string; expired: boolean; roles: string[]; by: string };
export const fetchLink = (tok: string) => api.get<PublicLink>(`/api/links/${encodeURIComponent(tok)}`);
export const redeemLink = (tok: string, password: string) => api.post<{ email: string }>(`/api/links/${encodeURIComponent(tok)}`, { password });

export const inviteLink = (tok: string) => `${location.origin}/invitacion?t=${tok}`;
