/* Cliente HTTP del panel. Todas las llamadas al backend pasan por aquí. */

/** Error que devuelve el servidor: `code` es estable para decidir en la interfaz; `message` se puede mostrar tal cual. */
export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  /** Segundos que hay que esperar antes de reintentar (límite de intentos). */
  readonly retryAfter: number;
  /** Campo del formulario al que se refiere el error, si lo dice el servidor. */
  readonly field?: string;

  constructor(status: number, code: string, message: string, retryAfter = 0, field?: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.retryAfter = retryAfter;
    this.field = field;
  }

  get rateLimited() {
    return this.code === "rate_limited";
  }
}

const OFFLINE = new ApiError(0, "offline", "No se pudo contactar con el panel. Revisa la conexión.");

type Listener = () => void;
const onUnauthorized = new Set<Listener>();

/** Avisa cuando el servidor dice que la sesión ya no vale (vencida o cerrada desde otro dispositivo). */
export function whenUnauthorized(fn: Listener) {
  onUnauthorized.add(fn);
  return () => onUnauthorized.delete(fn);
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response;
  try {
    res = await fetch(path, {
      method,
      credentials: "same-origin",
      headers: body === undefined ? undefined : { "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw OFFLINE;
  }
  if (res.status === 204) return undefined as T;
  const data = await res.json().catch(() => null);
  if (res.ok) return data as T;

  const err = new ApiError(res.status, data?.error ?? "unknown", data?.message ?? "Algo falló. Inténtalo de nuevo.", Number(res.headers.get("Retry-After")) || 0, typeof data?.field === "string" ? data.field : undefined);
  if (err.code === "unauthorized") onUnauthorized.forEach((f) => f());
  throw err;
}

export const api = {
  get: <T>(path: string) => request<T>("GET", path),
  post: <T = void>(path: string, body?: unknown) => request<T>("POST", path, body),
  patch: <T = void>(path: string, body?: unknown) => request<T>("PATCH", path, body),
  del: <T = void>(path: string) => request<T>("DELETE", path),
};

/** Mensaje para mostrar de cualquier error, sea del servidor o no. */
export const messageOf = (e: unknown) => (e instanceof ApiError ? e.message : "Algo falló. Inténtalo de nuevo.");

let versionCache: string | null = null;
/** Versión del panel para los pies de página públicos (login, invitación). */
export async function panelVersion(): Promise<string> {
  if (versionCache) return versionCache;
  const r = await fetch("/api/health").then((x) => x.json() as Promise<{ version?: string; build?: number }>);
  versionCache = r.version ? (r.build ? `${r.version} · compilación ${r.build}` : r.version) : "";
  return versionCache;
}
