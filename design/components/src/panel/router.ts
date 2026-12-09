import { useEffect, useState } from "react";
import { lastServerId, setLastServer } from "./servers";

export function usePath() {
  const [path, setPath] = useState(location.pathname);
  useEffect(() => {
    const on = () => setPath(location.pathname);
    window.addEventListener("popstate", on);
    return () => window.removeEventListener("popstate", on);
  }, []);
  return path;
}

/** Rutas del panel que no pertenecen a un servidor. */
export const GLOBAL = ["/login", "/nuevo", "/servidores", "/panel", "/cuenta", "/cuenta/seguridad", "/usuarios", "/roles", "/invitacion", "/maquinas"];

/** `/s/:id/<sección>` → { id, section }. */
export function parseServerPath(path: string) {
  const m = path.match(/^\/s\/([^/]+)(\/.*)?$/);
  if (!m) return null;
  const section = (m[2] ?? "/").replace(/\/+$/, "") || "/";
  return { id: decodeURIComponent(m[1]), section };
}

/**
 * Las secciones se escriben sin servidor (`/consola`, `/salud`…) en todo el panel;
 * aquí se resuelven al servidor que se está viendo, o al último que se abrió.
 */
export function resolve(to: string) {
  const [p, rest = ""] = to.split(/(?=[?#])/);
  if (p.startsWith("/s/") || GLOBAL.includes(p)) return to;
  const id = parseServerPath(location.pathname)?.id ?? lastServerId();
  if (!id) return to;
  return `/s/${encodeURIComponent(id)}${p === "/" ? "" : p}${rest}`;
}

export function navigate(to: string, opts: { replace?: boolean } = {}) {
  const url = resolve(to);
  if (location.pathname + location.search === url) return;
  const id = parseServerPath(url.split(/[?#]/)[0])?.id;
  if (id) setLastServer(id);
  // Cada entrada recuerda de qué página del panel se llegó; al reemplazar se conserva la de antes.
  const from = opts.replace ? previousPath() : location.pathname + location.search;
  history[opts.replace ? "replaceState" : "pushState"]({ from }, "", url);
  window.dispatchEvent(new PopStateEvent("popstate"));
}

/**
 * Destino guardado en ?next= tras el login. Solo se aceptan rutas internas del panel: nada de otro dominio
 * (`//evil.com`, `/\evil.com`, `https:`), ni caracteres de control, ni volver al login.
 */
export function safeNext(raw: string | null): string {
  if (!raw || raw.length > 2048 || !raw.startsWith("/") || raw.startsWith("//") || raw.startsWith("/\\") || /[\u0000-\u001f\\]/.test(raw)) return "/";
  try {
    const u = new URL(raw, location.origin);
    if (u.origin !== location.origin || u.pathname === "/login") return "/";
    return u.pathname + u.search;
  } catch {
    return "/";
  }
}

/** Página del panel desde la que se llegó a la actual, o null si se abrió directo. */
export function previousPath(): string | null {
  const from = (history.state as { from?: unknown } | null)?.from;
  return typeof from === "string" ? from : null;
}

/** Regresa a la página anterior del panel, o a `fallback` si no la hay. */
export function goBack(fallback = "/") {
  if (previousPath()) history.back();
  else navigate(fallback, { replace: true });
}
