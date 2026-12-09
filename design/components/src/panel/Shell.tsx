import { Dropdown, Label, Modal, Toast, Tooltip, toast } from "@heroui/react";
import { Equipo } from "./pages/Equipo";
import { Maquinas } from "./pages/Maquinas";
import { Invitacion } from "./pages/Invitacion";
import { canOn, hasGlobal, useAccess, view } from "./team";
import type { Access } from "./auth";
import {
  IconAdjustments,
  IconArchive,
  IconBell,
  IconCalendarTime,
  IconFileText,
  IconFolder,
  IconHeartbeat,
  IconLayoutDashboard,
  IconPackage,
  IconPlayerStop,
  IconPuzzle,
  IconRefresh,
  IconSearch,
  IconSettings,
  IconTerminal2,
  IconUsers,
  IconWorld,
  IconSelector,
  IconLogout,
  IconShieldLock,
  IconUsersGroup,
  IconUserCircle,
  IconError404,
  IconCheck,
  IconPlus,
  IconServer2,
  IconServerCog,
  IconSitemap,
  IconLock,
} from "@tabler/icons-react";
import { AnimatePresence, MotionConfig, motion } from "motion/react";
import { useDeferredValue, useEffect, useMemo, useState, type ReactNode } from "react";
import { EASE, KeyHint, PixelAvatar } from "../ui";
import { Page as PageFrame, ServerMark, StatusText } from "./common";
import { Ajustes, AjustesPanel } from "./pages/Ajustes";
import { Archivos } from "./pages/Archivos";
import { Consola } from "./pages/Consola";
import { Datapacks } from "./pages/Datapacks";
import { Jugadores } from "./pages/Jugadores";
import { Mundos } from "./pages/Mundos";
import { Plugins } from "./pages/Plugins";
import { Registros } from "./pages/Registros";
import { Respaldos } from "./pages/Respaldos";
import { Tareas } from "./pages/Tareas";
import { Placeholder } from "./pages/Placeholder";
import { Resumen } from "./pages/Resumen";
import { Salud } from "./pages/Salud";
import { NotFound } from "./pages/NotFound";
import { Login } from "./pages/Login";
import { hasTwofa, logout, useAuth, useMe } from "./auth";
import { Setup } from "./setup/Setup";
import { useHasServer } from "./setup/data";
import { Servidores } from "./pages/Servidores";
import { MiCuenta, Seguridad } from "./pages/Cuenta";
import { Red } from "./pages/Red";
import { ProxyResumen } from "./pages/ProxyResumen";
import { ProxyJugadores } from "./pages/ProxyJugadores";
import { isProxy } from "./network";
import { getServer, lastServerId, serverPath, setLastServer, stopWatching, useServers, useServersLoaded, watchServers } from "./servers";
import { useHealth, useHealthWatcher } from "./health";
import { NotificationsDrawer } from "./Notifications";
import { PageSkeleton, type SkeletonKind } from "./Skeleton";
import { GLOBAL, navigate, parseServerPath, safeNext, usePath } from "./router";
import { ServerProvider, useServer } from "./server";

type Icon = typeof IconSearch;
type Route = { path: string; label: string; icon: Icon; group: string; sk: SkeletonKind; page?: () => ReactNode };
type RouteDef = Route & { only?: "server" | "proxy"; proxyPage?: () => ReactNode };

const ALL_ROUTES: RouteDef[] = [
  { path: "/", sk: "resumen", label: "Resumen", icon: IconLayoutDashboard, group: "Servidor", page: Resumen, proxyPage: ProxyResumen },
  { path: "/consola", sk: "consola", label: "Consola", icon: IconTerminal2, group: "Servidor", page: Consola },
  { path: "/jugadores", sk: "split", label: "Jugadores", icon: IconUsers, group: "Servidor", page: Jugadores, proxyPage: ProxyJugadores },
  { path: "/red", sk: "table", label: "Red", icon: IconSitemap, group: "Servidor", page: Red, only: "proxy" },
  { path: "/mundos", sk: "cards", label: "Mundos", icon: IconWorld, group: "Servidor", page: Mundos, only: "server" },
  { path: "/plugins", sk: "cards", label: "Plugins", icon: IconPuzzle, group: "Contenido", page: Plugins },
  { path: "/archivos", sk: "files", label: "Archivos", icon: IconFolder, group: "Contenido", page: Archivos },
  { path: "/respaldos", sk: "table", label: "Respaldos", icon: IconArchive, group: "Contenido", page: Respaldos },
  { path: "/datapacks", sk: "table", label: "Datapacks", icon: IconPackage, group: "Contenido", page: Datapacks, only: "server" },
  { path: "/salud", sk: "salud", label: "Salud", icon: IconHeartbeat, group: "Sistema", page: Salud },
  { path: "/tareas", sk: "table", label: "Workflows", icon: IconCalendarTime, group: "Sistema", page: Tareas },
  { path: "/registros", sk: "logs", label: "Registros", icon: IconFileText, group: "Sistema", page: Registros },
  { path: "/ajustes", sk: "ajustes", label: "Ajustes", icon: IconSettings, group: "Sistema", page: Ajustes },
];
/** Páginas de un servidor de juego o de un proxy: el proxy no tiene mundos ni datapacks y suma la red. */
export function routesFor(s?: { kind?: "proxy" }): Route[] {
  const px = isProxy(s);
  return ALL_ROUTES.filter((r) => !r.only || r.only === (px ? "proxy" : "server")).map(({ only: _o, proxyPage, ...r }) => ({
    ...r,
    group: px && r.group === "Servidor" ? "Proxy" : r.group,
    page: px && proxyPage ? proxyPage : r.page,
  }));
}
/** Las de un servidor de juego, para quien no sabe de qué servidor se trata. */
export const ROUTES = routesFor();

/** Qué página del catálogo de permisos es cada ruta. */
const PAGE_OF: Record<string, string> = {
  "/": "resumen",
  "/consola": "consola",
  "/jugadores": "jugadores",
  "/red": "red",
  "/mundos": "mundos",
  "/plugins": "plugins",
  "/archivos": "archivos",
  "/respaldos": "respaldos",
  "/datapacks": "datapacks",
  "/salud": "salud",
  "/tareas": "tareas",
  "/registros": "registros",
  "/ajustes": "ajustes",
};
const routeAllowed = (a: Access, serverId: string, path: string) => !PAGE_OF[path] || canOn(a, serverId, view(PAGE_OF[path]));
/** Páginas del servidor que esta cuenta puede abrir. */
export const visibleRoutes = (s: { id: string; kind?: "proxy" }, a: Access) => routesFor(s).filter((r) => routeAllowed(a, s.id, r.path));

/** Páginas del panel que piden algo más que haber iniciado sesión. */
function globalAllowed(a: Access, path: string) {
  if (path === "/usuarios" || path === "/roles") return hasGlobal(a, "users.manage");
  if (path === "/panel") return a.owner;
  if (path === "/maquinas") return hasGlobal(a, "servers.create");
  return true;
}

function NoAccess({ label }: { label: string }) {
  return (
    <PageFrame>
      <div className="flex flex-1 flex-col items-center justify-center gap-2 py-24 text-center">
        <IconLock className="mb-1 size-6 text-subtle" />
        <p className="text-[15px] font-medium">Sin acceso a {label}</p>
        <p className="max-w-sm text-[13px] text-muted">Tus roles no incluyen esta página. Si la necesitas, pídela a quien administra el panel.</p>
      </div>
    </PageFrame>
  );
}

/* ------------------------------------------------------------------ */

/** Selector de servidor: cambia de servidor, abre la lista completa o añade uno nuevo. */
function ServerCard({ onList }: { onList: boolean }) {
  const { state, info } = useServer();
  const servers = useServers();
  const access = useAccess();
  return (
    <Dropdown>
      <Dropdown.Trigger
        aria-label={`Servidor: ${info.name}. Cambiar de servidor`}
        className="mb-2 flex w-full items-center gap-2.5 rounded-lg border border-line bg-surface p-2 text-left transition-colors hover:border-line-strong data-[pressed=true]:border-line-strong"
      >
        {onList ? (
          <span className="grid size-8 shrink-0 place-items-center rounded-md bg-[#161616] text-muted">
            <IconServer2 className="size-4" />
          </span>
        ) : (
          <ServerMark s={info} />
        )}
        <span className="min-w-0 flex-1">
          <span className="block truncate text-[13px] font-semibold">{onList ? "Todos los servidores" : info.name}</span>
          <span className="flex items-center gap-1.5 truncate text-xs text-subtle">
            {onList ? (
              <span className="truncate">
                {servers.length} {servers.length === 1 ? "servidor" : "servidores"}
              </span>
            ) : (
              <>
                <StatusText state={state} /> · {info.sw} {info.v}
                {info.node && ` · ${info.node.name}`}
              </>
            )}
          </span>
        </span>
        <IconSelector className="size-4 shrink-0 text-subtle" />
      </Dropdown.Trigger>
      <Dropdown.Popover placement="bottom start" className="w-[var(--trigger-width)] min-w-[232px]">
        <Dropdown.Menu
          aria-label="Servidores"
          onAction={(k) => {
            const key = String(k);
            if (key === "__all") navigate("/servidores");
            else if (key === "__new") navigate("/nuevo");
            else {
              setLastServer(key);
              // Se queda en la misma sección al cambiar de servidor, si el otro la tiene y se puede abrir.
              const section = parseServerPath(location.pathname)?.section ?? "/";
              const s = getServer(key);
              const routes = s ? visibleRoutes(s, access) : [];
              navigate(serverPath(key, routes.some((r) => r.path === section) ? section : (routes[0]?.path ?? "/")));
            }
          }}
        >
          <Dropdown.Section>
            {servers.map((s) => (
              <Dropdown.Item key={s.id} id={s.id} textValue={s.name}>
                <ServerMark s={s} size={24} />
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-[13px]">{s.name}</span>
                  <span className="block truncate text-xs text-subtle">
                    <StatusText state={s.state} /> · {isProxy(s) ? `proxy · :${s.port}` : s.behind ? `detrás de ${getServer(s.behind)?.name ?? "proxy"}` : `:${s.port}`}
                  </span>
                </span>
                {!onList && s.id === info.id && <IconCheck className="size-4 shrink-0 text-accent-text" />}
              </Dropdown.Item>
            ))}
          </Dropdown.Section>
          <Dropdown.Section className="mt-1 border-t border-line pt-1">
            <Dropdown.Item id="__all" textValue="Todos los servidores">
              <IconServer2 className="size-4 text-muted" />
              <Label>Todos los servidores</Label>
              {onList && <IconCheck className="ms-auto size-4 shrink-0 text-accent-text" />}
            </Dropdown.Item>
            {hasGlobal(access, "servers.create") ? (
              <Dropdown.Item id="__new" textValue="Nuevo servidor">
                <IconPlus className="size-4 text-muted" />
                <Label>Nuevo servidor</Label>
              </Dropdown.Item>
            ) : null}
          </Dropdown.Section>
        </Dropdown.Menu>
      </Dropdown.Popover>
    </Dropdown>
  );
}

/** Aparte para que el tick del servidor no vuelva a pintar toda la barra lateral. */
function HealthCount() {
  const { errors, warns } = useHealth();
  if (!errors && !warns) return null;
  return (
    <span aria-label={errors ? `${errors} problemas` : `${warns} avisos`} className={`num relative ms-auto text-xs ${errors ? "text-danger" : "text-warning"}`}>
      {errors || warns}
    </span>
  );
}

function HealthWatcher() {
  useHealthWatcher();
  return null;
}

function Sidebar({ section, serverId, path }: { section: string | null; serverId: string; path: string }) {
  const { info } = useServer();
  const routes = visibleRoutes(info, useAccess());
  const groups = [...new Set(routes.map((r) => r.group))];
  return (
    <aside className="sticky top-0 flex h-dvh flex-col border-r border-line p-3">
      <ServerCard onList={section === null} />
      <nav className="flex flex-1 flex-col overflow-y-auto">
        {groups.map((g) => (
          <div key={g}>
            <p className="px-2.5 pt-4 pb-1.5 text-xs text-subtle">{g}</p>
            <div className="flex flex-col gap-0.5">
              {routes.filter((r) => r.group === g).map((r) => {
                const on = r.path === section;
                const I = r.icon;
                const href = serverPath(serverId, r.path);
                return (
                  <a
                    key={r.path}
                    href={href}
                    onClick={(e) => {
                      e.preventDefault();
                      navigate(href);
                    }}
                    aria-current={on ? "page" : undefined}
                    className={`relative flex h-[34px] items-center gap-2.5 rounded-md px-2.5 text-[13.5px] transition-colors duration-150 ${on ? "font-medium text-foreground" : "text-muted hover:text-foreground"}`}
                  >
                    {on && <motion.span layoutId="nav-active" className="absolute inset-0 rounded-md bg-[#1a1a1a]" transition={{ type: "spring", duration: 0.35, bounce: 0.15 }} />}
                    <I className={`relative size-4 transition-colors ${on ? "text-accent-text" : ""}`} />
                    <span className="relative">{r.label}</span>
                    {r.path === "/salud" && <HealthCount />}
                  </a>
                );
              })}
            </div>
          </div>
        ))}
        <PanelLinks path={path} />
      </nav>
    </aside>
  );
}

/** Lo que es de todo el panel y no de un servidor: aparece igual en proxies y servidores. */
function PanelLinks({ path }: { path: string }) {
  const access = useAccess();
  const team = hasGlobal(access, "users.manage");
  const on = path === "/usuarios" || path === "/roles";
  const machines = hasGlobal(access, "servers.create");
  const onSettings = path === "/panel";
  const onMachines = path === "/maquinas";
  const onList = path === "/servidores";
  return (
    <div>
      <p className="px-2.5 pt-4 pb-1.5 text-xs text-subtle">Panel</p>
      <a
        href="/servidores"
        onClick={(e) => {
          e.preventDefault();
          navigate("/servidores");
        }}
        aria-current={onList ? "page" : undefined}
        className={`relative flex h-[34px] items-center gap-2.5 rounded-md px-2.5 text-[13.5px] transition-colors duration-150 ${onList ? "font-medium text-foreground" : "text-muted hover:text-foreground"}`}
      >
        {onList && <motion.span layoutId="nav-active" className="absolute inset-0 rounded-md bg-[#1a1a1a]" transition={{ type: "spring", duration: 0.35, bounce: 0.15 }} />}
        <IconServer2 className={`relative size-4 transition-colors ${onList ? "text-accent-text" : ""}`} />
        <span className="relative">Servidores</span>
      </a>
      {access.owner && (
      <a
        href="/panel"
        onClick={(e) => {
          e.preventDefault();
          navigate("/panel");
        }}
        aria-current={onSettings ? "page" : undefined}
        className={`relative flex h-[34px] items-center gap-2.5 rounded-md px-2.5 text-[13.5px] transition-colors duration-150 ${onSettings ? "font-medium text-foreground" : "text-muted hover:text-foreground"}`}
      >
        {onSettings && <motion.span layoutId="nav-active" className="absolute inset-0 rounded-md bg-[#1a1a1a]" transition={{ type: "spring", duration: 0.35, bounce: 0.15 }} />}
        <IconAdjustments className={`relative size-4 transition-colors ${onSettings ? "text-accent-text" : ""}`} />
        <span className="relative">Ajustes del panel</span>
      </a>
      )}
      {team && (
      <a
        href="/usuarios"
        onClick={(e) => {
          e.preventDefault();
          navigate("/usuarios");
        }}
        aria-current={on ? "page" : undefined}
        className={`relative flex h-[34px] items-center gap-2.5 rounded-md px-2.5 text-[13.5px] transition-colors duration-150 ${on ? "font-medium text-foreground" : "text-muted hover:text-foreground"}`}
      >
        {on && <motion.span layoutId="nav-active" className="absolute inset-0 rounded-md bg-[#1a1a1a]" transition={{ type: "spring", duration: 0.35, bounce: 0.15 }} />}
        <IconUsersGroup className={`relative size-4 transition-colors ${on ? "text-accent-text" : ""}`} />
        <span className="relative">Usuarios y roles</span>
      </a>
      )}
      {machines && (
      <a
        href="/maquinas"
        onClick={(e) => {
          e.preventDefault();
          navigate("/maquinas");
        }}
        aria-current={onMachines ? "page" : undefined}
        className={`relative flex h-[34px] items-center gap-2.5 rounded-md px-2.5 text-[13.5px] transition-colors duration-150 ${onMachines ? "font-medium text-foreground" : "text-muted hover:text-foreground"}`}
      >
        {onMachines && <motion.span layoutId="nav-active" className="absolute inset-0 rounded-md bg-[#1a1a1a]" transition={{ type: "spring", duration: 0.35, bounce: 0.15 }} />}
        <IconServerCog className={`relative size-4 transition-colors ${onMachines ? "text-accent-text" : ""}`} />
        <span className="relative">Máquinas</span>
      </a>
      )}
    </div>
  );
}

/* ------------------------------------------------------------------ */

type Cmd = { id: string; label: string; group: string; icon: Icon; hint?: string; run: () => void };

function CommandPalette({ open, onOpenChange }: { open: boolean; onOpenChange: (v: boolean) => void }) {
  const { players, restart, send, info } = useServer();
  const servers = useServers();
  const access = useAccess();
  const can = (p: string) => canOn(access, info.id, p);
  const [q, setQ] = useState("");
  const [idx, setIdx] = useState(0);

  const cmds: Cmd[] = useMemo(
    () => [
      ...visibleRoutes(info, access).map((r) => ({ id: r.path, label: r.label, group: `Ir a · ${info.name}`, icon: r.icon, run: () => navigate(r.path) })),
      ...servers
        .filter((s) => s.id !== info.id)
        .map((s) => ({ id: `s-${s.id}`, label: s.name, group: "Servidores", icon: IconServer2, run: () => navigate(serverPath(s.id)) })),
      { id: "servidores", label: "Todos los servidores", group: "Servidores", icon: IconServer2, run: () => navigate("/servidores") },
      ...(hasGlobal(access, "servers.create") ? [{ id: "nuevo", label: "Nuevo servidor", group: "Servidores", icon: IconPlus, run: () => navigate("/nuevo") }] : []),
      ...(can("resumen.power") ? [{ id: "restart", label: `Reiniciar ${info.name}`, group: "Acciones", icon: IconRefresh, run: restart }] : []),
      ...(isProxy(info) || !can("consola.cmd") ? [] : [{ id: "save", label: "Guardar mundo (save-all)", group: "Acciones", icon: IconArchive, run: () => send("save-all") }]),
      ...(can("resumen.power") ? [{ id: "stop", label: "Detener servidor", group: "Acciones", icon: IconPlayerStop, run: () => toast.warning("Usa Detener en Resumen para confirmar") }] : []),
      ...(can("jugadores.view") ? players.map((p) => ({ id: `p-${p.name}`, label: p.name, group: "Jugadores en línea", icon: IconUsers, run: () => navigate("/jugadores") })) : []),
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [players, restart, send, info, servers, access],
  );

  const list = cmds.filter((c) => c.label.toLowerCase().includes(q.trim().toLowerCase()));
  const groups = [...new Set(list.map((c) => c.group))];

  useEffect(() => setIdx(0), [q, open]);
  useEffect(() => {
    if (!open) setQ("");
  }, [open]);

  const choose = (c?: Cmd) => {
    if (!c) return;
    onOpenChange(false);
    setTimeout(c.run, 120);
  };

  return (
    <Modal.Backdrop isOpen={open} onOpenChange={onOpenChange}>
      <Modal.Container placement="top" className="pt-[12vh]">
        <Modal.Dialog className="overflow-hidden p-0 sm:max-w-[560px]" aria-label="Buscar">
          <div className="flex items-center gap-3 border-b border-line px-4">
            <IconSearch className="size-4 text-subtle" />
            <input
              autoFocus
              value={q}
              onChange={(e) => setQ(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "ArrowDown") {
                  e.preventDefault();
                  setIdx((i) => Math.min(list.length - 1, i + 1));
                } else if (e.key === "ArrowUp") {
                  e.preventDefault();
                  setIdx((i) => Math.max(0, i - 1));
                } else if (e.key === "Enter") choose(list[idx]);
              }}
              placeholder="Buscar página, servidor, jugador o acción"
              className="h-12 flex-1 bg-transparent text-[15px] text-foreground outline-none placeholder:text-[#6b6a66]"
              aria-label="Buscar"
            />
            <KeyHint>Esc</KeyHint>
          </div>
          <motion.div layout className="max-h-[380px] overflow-y-auto p-2" transition={{ duration: 0.2, ease: EASE }}>
            {list.length === 0 && <p className="py-10 text-center text-[13px] text-subtle">Nada coincide con “{q}”.</p>}
            {groups.map((g) => (
              <div key={g} className="mb-1">
                <p className="px-2 pt-2 pb-1 text-xs text-subtle">{g}</p>
                {list
                  .filter((c) => c.group === g)
                  .map((c) => {
                    const i = list.indexOf(c);
                    const I = c.icon;
                    return (
                      <button
                        key={c.id}
                        onMouseMove={() => setIdx(i)}
                        onClick={() => choose(c)}
                        className={`relative flex h-10 w-full items-center gap-3 rounded-md px-2 text-left text-sm ${i === idx ? "text-foreground" : "text-muted"}`}
                      >
                        {i === idx && <motion.span layoutId="cmd-hl" className="absolute inset-0 rounded-md bg-[#1d1d1d]" transition={{ duration: 0.18, ease: EASE }} />}
                        <I className="relative size-4" />
                        <span className="relative">{c.label}</span>
                      </button>
                    );
                  })}
              </div>
            ))}
          </motion.div>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

/* ------------------------------------------------------------------ */

function Topbar({ route, crumb, onSearch, onBell }: { route: Route; crumb: string | null; onSearch: () => void; onBell: () => void }) {
  const unread = useServer().notifs.filter((n) => !n.read).length;
  return (
    <header className="sticky top-0 z-20 flex h-14 shrink-0 items-center gap-3 border-b border-line bg-[#0a0a0a]/80 px-6 backdrop-blur-md">
      <div className="flex items-center gap-2 text-sm text-muted">
        {crumb && (
          <>
            <span>{crumb}</span>
            <span className="text-[#3a3a3a]">/</span>
          </>
        )}
        <span className="relative inline-grid overflow-hidden">
          <AnimatePresence mode="popLayout" initial={false}>
            <motion.span
              key={route.path}
              className="font-medium text-foreground"
              initial={{ y: 12, opacity: 0 }}
              animate={{ y: 0, opacity: 1 }}
              exit={{ y: -12, opacity: 0 }}
              transition={{ duration: 0.22, ease: EASE }}
            >
              {route.label}
            </motion.span>
          </AnimatePresence>
        </span>
      </div>
      <div className="flex-1" />
      <button
        onClick={onSearch}
        className="flex h-8 w-60 items-center gap-2 rounded-md border border-line-strong bg-[#0f0f0f] pr-2 pl-2.5 text-[13px] text-subtle transition-colors hover:border-[#3a3a3a] hover:text-muted"
      >
        <IconSearch className="size-4" />
        Buscar
        <span className="ms-auto">
          <KeyHint>Ctrl K</KeyHint>
        </span>
      </button>
      <Tooltip delay={400}>
        <button
          aria-label={`Notificaciones${unread ? `, ${unread} sin leer` : ""}`}
          onClick={onBell}
          className="relative flex h-8 min-w-8 items-center justify-center gap-1.5 rounded-md px-2 text-muted transition-colors hover:bg-[#161616] hover:text-foreground"
        >
          <IconBell className="size-4" />
          <AnimatePresence mode="popLayout" initial={false}>
            {unread > 0 && (
              <motion.span key={unread} initial={{ y: 6, opacity: 0 }} animate={{ y: 0, opacity: 1 }} exit={{ y: -6, opacity: 0 }} transition={{ duration: 0.2, ease: EASE }} className="num text-xs font-medium text-accent-text">
                {unread}
              </motion.span>
            )}
          </AnimatePresence>
        </button>
        <Tooltip.Content>Notificaciones</Tooltip.Content>
      </Tooltip>
      <span className="h-5 w-px bg-line-strong" />
      <AccountMenu />
    </header>
  );
}

/** Cuenta del panel: arriba a la derecha, junto a las notificaciones. */
function since(t: number) {
  const m = Math.max(0, Math.round((Date.now() - t) / 60000));
  return m < 1 ? "hace un momento" : m < 60 ? `hace ${m} min` : `hace ${Math.round(m / 60)} h`;
}

function AccountMenu() {
  const me = useMe();
  if (!me) return null;
  const twofa = hasTwofa(me);
  return (
    <Dropdown>
      <Dropdown.Trigger aria-label="Cuenta" className="flex h-8 items-center gap-2 rounded-md pr-2 pl-1 text-[13px] text-muted transition-colors hover:bg-[#161616] hover:text-foreground">
        <PixelAvatar seed="propietario" size={22} />
        {me.name}
      </Dropdown.Trigger>
      <Dropdown.Popover placement="bottom end" className="min-w-60">
        <div className="flex items-center gap-3 border-b border-line px-3 py-3">
          <PixelAvatar seed="propietario" size={32} />
          <span className="min-w-0">
            <span className="block truncate text-[13px] font-medium">{me.email}</span>
            <span className="block truncate text-xs text-subtle">
              {me.role} · sesión iniciada {since(me.sessionAt)}
            </span>
          </span>
        </div>
        <Dropdown.Menu
          onAction={(k) => {
            if (k === "account") navigate("/cuenta");
            if (k === "security") navigate("/cuenta/seguridad");
            if (k === "logout") {
              void logout();
              navigate("/login");
            }
          }}
        >
          <Dropdown.Item id="account" textValue="Mi cuenta">
            <IconUserCircle className="size-4 text-muted" />
            <Label>Mi cuenta</Label>
          </Dropdown.Item>
          <Dropdown.Item id="security" textValue="Seguridad">
            <IconShieldLock className={`size-4 ${twofa ? "text-muted" : "text-warning"}`} />
            <Label>Seguridad y 2FA</Label>
            {!twofa && <span className="ms-auto text-xs text-warning">Sin 2FA</span>}
          </Dropdown.Item>
          <Dropdown.Item id="logout" textValue="Cerrar sesión" variant="danger">
            <IconLogout className="size-4 text-danger" />
            <Label>Cerrar sesión</Label>
          </Dropdown.Item>
        </Dropdown.Menu>
      </Dropdown.Popover>
    </Dropdown>
  );
}

const LIST_ROUTE: Route = { path: "/servidores", label: "Servidores", icon: IconServer2, group: "", sk: "table", page: Servidores };
/** Páginas del panel que no son de un servidor. */
const GLOBAL_ROUTES: Record<string, Route> = {
  "/servidores": LIST_ROUTE,
  "/cuenta": { path: "/cuenta", label: "Mi cuenta", icon: IconUserCircle, group: "", sk: "ajustes", page: MiCuenta },
  "/cuenta/seguridad": { path: "/cuenta/seguridad", label: "Seguridad", icon: IconShieldLock, group: "", sk: "ajustes", page: Seguridad },
  "/panel": { path: "/panel", label: "Ajustes del panel", icon: IconAdjustments, group: "", sk: "ajustes", page: () => <AjustesPanel /> },
  "/usuarios": { path: "/usuarios", label: "Usuarios", icon: IconUsersGroup, group: "", sk: "table", page: Equipo },
  "/roles": { path: "/roles", label: "Roles", icon: IconUsersGroup, group: "", sk: "table", page: Equipo },
  "/maquinas": { path: "/maquinas", label: "Máquinas", icon: IconServerCog, group: "", sk: "table", page: Maquinas },
};

const samePage = (p: string) => (p === "/roles" ? "/usuarios" : p);

/** `section` es null en la lista de servidores; `missing` es el id de un servidor que no existe. */
function Frame({ path, section, missing }: { path: string; section: string | null; missing?: string }) {
  const { info } = useServer();
  const [palette, setPalette] = useState(false);
  const [bell, setBell] = useState(false);
  // La barra y el esqueleto responden al instante; la página real se monta en segundo plano.
  const shown = useDeferredValue(path);
  const access = useAccess();
  const routes = routesFor(info);
  const match = section === null ? (GLOBAL_ROUTES[path] ?? LIST_ROUTE) : missing ? undefined : routes.find((r) => r.path === section);
  const allowed = section === null ? globalAllowed(access, path) : !match || routeAllowed(access, info.id, match.path);
  // Al entrar a un servidor sin permiso para su resumen, se abre la primera página que sí puede ver.
  const first = visibleRoutes(info, access)[0];
  useEffect(() => {
    if (!allowed && section === "/" && first) navigate(serverPath(info.id, first.path), { replace: true });
  }, [allowed, section, first, info.id]);
  const route: Route = match ?? { path, label: missing ? "Servidor no encontrado" : "Página no encontrada", icon: IconError404, group: "", sk: "blank" };
  // Pestañas de una misma página (/usuarios y /roles) no la vuelven a montar: la página anima el cambio.
  const ready = samePage(shown) === samePage(path);
  const Page = route.page;
  const crumb = section === null || missing ? null : info.name;

  useEffect(() => {
    document.title = `${crumb ? `${route.label} · ${crumb}` : route.label} · UltraConsole`;
  }, [route, crumb]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setPalette((v) => !v);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  return (
    <div className="grid min-h-dvh grid-cols-[248px_minmax(0,1fr)]">
      <Sidebar section={missing ? "" : section} serverId={info.id} path={path} />
      <div className="flex min-w-0 flex-col">
        <Topbar route={route} crumb={crumb} onSearch={() => setPalette(true)} onBell={() => setBell(true)} />
        <motion.main key={samePage(path)} className="flex min-h-0 flex-1 flex-col" initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.18, ease: EASE }}>
          {!ready ? (
            <PageSkeleton kind={route.sk} />
          ) : missing ? (
            <MissingServer id={missing} path={path} onSearch={() => setPalette(true)} />
          ) : !match ? (
            <NotFound path={path} section={section ?? ""} routes={visibleRoutes(info, access)} onSearch={() => setPalette(true)} />
          ) : !allowed ? (
            <NoAccess label={route.label} />
          ) : Page ? (
            <Page />
          ) : (
            <Placeholder label={route.label} icon={route.icon} />
          )}
        </motion.main>
      </div>
      <CommandPalette open={palette} onOpenChange={setPalette} />
      <NotificationsDrawer open={bell} onClose={() => setBell(false)} />
      <HealthWatcher />
    </div>
  );
}

function MissingServer({ id, path, onSearch }: { id: string; path: string; onSearch: () => void }) {
  const servers = useServers();
  const targets = servers.map((s) => ({ path: serverPath(s.id), label: s.name, icon: IconServer2 }));
  return (
    <NotFound
      title="Este servidor no existe"
      path={path}
      section={id}
      routes={targets}
      fallback={{ path: "/servidores", label: "Todos los servidores", icon: IconServer2 }}
      onSearch={onSearch}
    />
  );
}

/** Cuenta sin ningún servidor asignado y sin permiso para crear uno. */
function NoServers() {
  const me = useMe();
  return (
    <div className="grid min-h-dvh place-items-center px-6">
      <div className="w-full max-w-[380px] text-center">
        <IconServer2 className="mx-auto mb-4 size-7 text-subtle" />
        <h1 className="text-[20px] font-semibold tracking-tight">Todavía no tienes servidores</h1>
        <p className="mt-2 text-[13px] text-muted">
          Entraste como <span className="text-foreground">{me?.email}</span>. Cuando te den acceso a un servidor, aparecerá aquí.
        </p>
        <button type="button" onClick={() => void logout()} className="mt-8 text-[13px] text-accent-text hover:underline">
          Cerrar sesión
        </button>
      </div>
    </div>
  );
}

export default function PanelApp() {
  const auth = useAuth();
  const session = auth.status === "in";
  const hasServer = useHasServer();
  const servers = useServers();
  const canCreate = auth.status === "in" && !!auth.me.access && hasGlobal(auth.me.access, "servers.create");
  const loaded = useServersLoaded();
  const path = usePath();
  const parsed = parseServerPath(path);
  const inPanel = path in GLOBAL_ROUTES || !!parsed;

  // Con sesión, la lista de servidores se mantiene al día desde el backend.
  useEffect(() => {
    if (session) watchServers();
    else if (auth.status === "out") stopWatching();
  }, [session, auth.status]);

  useEffect(() => {
    // Hasta que el servidor responda quién es esta sesión (y qué servidores hay), no se redirige a ningún lado.
    if (auth.status === "loading" || (session && !loaded)) return;
    // Sin sesión todo lleva al login, recordando a dónde se quería ir.
    // La invitación se abre desde el enlace que pasó un administrador, sin sesión.
    if (path === "/invitacion") return;
    if (!session && path !== "/login") navigate(`/login${path !== "/" || location.search ? `?next=${encodeURIComponent(path + location.search)}` : ""}`, { replace: true });
    else if (session && path === "/login") navigate("/servidores", { replace: true });
    // Sin servidores, el panel no tiene nada que mostrar: va al asistente.
    else if (session && !hasServer && canCreate && path !== "/nuevo") navigate("/nuevo", { replace: true });
    // Crear servidores es un permiso: sin él, /nuevo no lleva a ningún lado.
    else if (session && hasServer && !canCreate && path === "/nuevo") navigate("/servidores", { replace: true });
    // La raíz es la lista de servidores.
    else if (session && hasServer && path === "/") navigate("/servidores", { replace: true });
    // Rutas sin servidor (/consola, /salud…) se abren en el último servidor visto.
    else if (session && hasServer && !GLOBAL.includes(path) && !parsed) navigate(path, { replace: true });
  }, [auth.status, session, loaded, hasServer, canCreate, path, parsed]);

  // Recordar el último servidor abierto, también al entrar directo por URL.
  useEffect(() => {
    if (parsed && getServer(parsed.id)) setLastServer(parsed.id);
  }, [parsed?.id]); // eslint-disable-line react-hooks/exhaustive-deps

  const valid = parsed && servers.find((s) => s.id === parsed.id);
  const current = valid || servers.find((s) => s.id === lastServerId());

  const screen = path === "/invitacion" ? "invite" : auth.status === "loading" ? "wait" : !session || path === "/login" ? "login" : !loaded ? "wait" : !hasServer && !canCreate ? "empty" : (path === "/nuevo" && canCreate) || !hasServer ? "setup" : inPanel && current ? "panel" : "wait";
  return (
    <MotionConfig reducedMotion="user">
      <AnimatePresence mode="wait" initial={false}>
        {screen === "setup" ? (
          <motion.div key="setup" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }} transition={{ duration: 0.2, ease: EASE }}>
            <Setup />
          </motion.div>
        ) : screen === "panel" && current ? (
          <motion.div key="panel" initial={{ opacity: 0 }} animate={{ opacity: 1 }} transition={{ duration: 0.25, ease: EASE }}>
            <ServerProvider key={current.id} server={current}>
              <Frame path={path} section={parsed ? parsed.section : null} missing={parsed && !valid ? parsed.id : undefined} />
            </ServerProvider>
          </motion.div>
        ) : screen === "empty" ? (
          <motion.div key="empty" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }} transition={{ duration: 0.2, ease: EASE }}>
            <NoServers />
          </motion.div>
        ) : screen === "invite" ? (
          <motion.div key="invite" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }} transition={{ duration: 0.2, ease: EASE }}>
            <Invitacion />
          </motion.div>
        ) : screen === "login" ? (
          <motion.div key="login" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }} transition={{ duration: 0.2, ease: EASE }}>
            <Login
              onDone={() => {
                const next = safeNext(new URLSearchParams(location.search).get("next"));
                navigate(next === "/" ? "/servidores" : next, { replace: true });
              }}
            />
          </motion.div>
        ) : null}
      </AnimatePresence>
      <Toast.Provider placement="bottom end" />
    </MotionConfig>
  );
}
