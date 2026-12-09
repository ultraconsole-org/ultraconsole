import { useSyncExternalStore } from "react";
import { api, whenUnauthorized } from "./api";

/* Sesión y cuenta propia. El servidor manda: aquí solo se guarda lo último que respondió /api/auth/me. */

/** La cuenta con sesión abierta. Fechas en milisegundos; `twofaSince` es 0 sin verificación en dos pasos. */
export type Profile = {
  id: string;
  email: string;
  name: string;
  role: string;
  owner: boolean;
  passwordAt: number;
  twofaSince: number;
  codesLeft: number;
  sessionAt: number;
  /** Lo que puede hacer, según sus roles vigentes. El servidor lo exige igual en cada petición. */
  access: Access;
};

/** Permisos de página en todos los servidores (`all`), en servidores concretos (`servers`) y del panel (`global`). */
export type Access = { owner: boolean; global: string[]; all: string[]; servers: Record<string, string[]> };

export type AuthState = { status: "loading" } | { status: "out" } | { status: "in"; me: Profile };

/* ---------- Estado ---------- */

let state: AuthState = { status: "loading" };
const subs = new Set<() => void>();
const subscribe = (f: () => void) => (subs.add(f), () => subs.delete(f));
function set(next: AuthState) {
  state = next;
  subs.forEach((f) => f());
}

export const useAuth = () => useSyncExternalStore(subscribe, () => state);
export const useMe = () => {
  const s = useAuth();
  return s.status === "in" ? s.me : null;
};
export const getMe = () => (state.status === "in" ? state.me : null);
export const hasTwofa = (me: Profile | null) => !!me?.twofaSince;

/** Pregunta al servidor quién es esta sesión. */
export async function refresh() {
  try {
    set({ status: "in", me: await api.get<Profile>("/api/auth/me") });
  } catch {
    set({ status: "out" });
  }
}

/** Tras un cambio en la cuenta: vuelve a leer el perfil, solo si ya se está dentro del panel. */
async function resync<T>(result: T): Promise<T> {
  if (state.status === "in") await refresh();
  return result;
}

whenUnauthorized(() => state.status === "in" && set({ status: "out" }));
void refresh();

/* ---------- Inicio de sesión ---------- */

/**
 * Paso 1. Con "done" la cookie de sesión ya está puesta, pero el panel no se abre hasta llamar a
 * `enter()`: así el login puede sugerir el 2FA antes. Con "code" falta el segundo paso.
 */
export type LoginStep = { next: "done"; twofa: boolean } | { next: "code"; ticket: string };
export const login = (email: string, password: string) => api.post<LoginStep>("/api/auth/login", { email, password });

export type SecondFactor = { code: string } | { recovery: string };
/** Paso 2: código de la app o de recuperación. `trust` recuerda este navegador 30 días. */
export const verifyLogin = (ticket: string, factor: SecondFactor, trust: boolean) => api.post("/api/auth/login/verify", { ticket, ...factor, trust });

/** Abre el panel con la sesión que dejó el login. */
export const enter = refresh;

export function logout() {
  set({ status: "out" });
  return api.post("/api/auth/logout").catch(() => undefined);
}

/** Confirma una acción sensible con el código de la app o, sin 2FA, con la contraseña. */
export const stepUp = (proof: { code: string } | { password: string }) => api.post("/api/auth/step-up", proof);

/* ---------- Mi cuenta ---------- */

export const rename = (name: string) => api.patch("/api/account", { name }).then(resync);
/** Devuelve cuántas sesiones se cerraron en otros dispositivos. */
export const changePassword = (current: string, next: string) =>
  api.post<{ closedSessions: number }>("/api/account/password", { current, next }).then((r) => resync(r.closedSessions));
export const changeEmail = (email: string, password: string, code: string) => api.post("/api/account/email", { email, password, code }).then(resync);

/* ---------- Verificación en dos pasos ---------- */

export type TwofaKey = { secret: string; uri: string };
/** Clave nueva para escanear. Si ya hay 2FA (cambio de teléfono) hace falta el código del teléfono actual. */
export const startTwofa = (currentCode?: string) => api.post<TwofaKey>("/api/account/2fa/setup", currentCode ? { code: currentCode } : undefined);
/** Activa la clave escaneada y devuelve los códigos de recuperación, que no se vuelven a mostrar. */
export const confirmTwofa = (code: string) => api.post<{ codes: string[] }>("/api/account/2fa/confirm", { code }).then((r) => resync(r.codes));
export const regenerateCodes = (code: string) => api.post<{ codes: string[] }>("/api/account/2fa/codes", { code }).then((r) => resync(r.codes));
export const disableTwofa = (code: string) => api.post("/api/account/2fa/disable", { code }).then(resync);

/* ---------- Sesiones y accesos ---------- */

export type SessionEntry = { id: string; device: string; ip: string; at: number; current: boolean };
export type LoginEntry = { at: number; ok: boolean; how: string; ip: string; where: string };

export const listSessions = () => api.get<SessionEntry[]>("/api/account/sessions");
export const closeSession = (id: string) => api.del(`/api/account/sessions/${encodeURIComponent(id)}`);
export const closeOtherSessions = () => api.del<{ closed: number }>("/api/account/sessions").then((r) => r.closed);
export const recentLogins = () => api.get<LoginEntry[]>("/api/account/logins");
