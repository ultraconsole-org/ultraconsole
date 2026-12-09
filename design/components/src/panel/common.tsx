import { AlertDialog, Button, Spinner, Switch } from "@heroui/react";
import { IconPlayerPlay, IconPlayerStop, IconRefresh } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useRef, useState, type ReactNode } from "react";
import { EASE } from "../ui";
import { useServer, type ServerState } from "./server";
import { useCan } from "./team";
import { serverColor, type ServerInfo } from "./servers";

export const STATE: Record<ServerState, { label: string; color: string; busy?: boolean }> = {
  online: { label: "En línea", color: "var(--success)" },
  stopping: { label: "Deteniendo", color: "var(--warning)", busy: true },
  offline: { label: "Detenido", color: "#7d7c76" },
  starting: { label: "Iniciando", color: "var(--accent)", busy: true },
  restarting: { label: "Reiniciando", color: "var(--accent)", busy: true },
};

/** Estado del servidor como texto de color. Los estados en curso llevan puntos suspensivos animados. */
export function StatusText({ state, className = "" }: { state: ServerState; className?: string }) {
  const s = STATE[state];
  return (
    <span className={`relative inline-grid overflow-hidden ${className}`}>
      <AnimatePresence mode="popLayout" initial={false}>
        <motion.span
          key={state}
          style={{ color: s.color }}
          initial={{ y: 10, opacity: 0 }}
          animate={{ y: 0, opacity: 1 }}
          exit={{ y: -10, opacity: 0 }}
          transition={{ duration: 0.25, ease: EASE }}
          className="whitespace-nowrap"
        >
          {s.label}
          {s.busy && (
            <span aria-hidden="true">
              {[0, 1, 2].map((i) => (
                <motion.span key={i} animate={{ opacity: [0.2, 1, 0.2] }} transition={{ repeat: Infinity, duration: 1.1, delay: i * 0.18 }}>
                  .
                </motion.span>
              ))}
            </span>
          )}
        </motion.span>
      </AnimatePresence>
    </span>
  );
}

/** Iniciar / Detener / Reiniciar con confirmación antes de detener. */
export function PowerButtons({ size = "sm" }: { size?: "sm" | "md" }) {
  const { state, players, start, stop, restart, info } = useServer();
  const [confirm, setConfirm] = useState(false);
  const can = useCan(info.id);
  const busy = !!STATE[state].busy;
  if (!can("resumen.power")) return null;
  return (
    <>
      <AnimatePresence mode="popLayout" initial={false}>
        {state === "offline" || state === "starting" ? (
          <motion.div key="start" initial={{ opacity: 0, scale: 0.96 }} animate={{ opacity: 1, scale: 1 }} exit={{ opacity: 0, scale: 0.96 }} transition={{ duration: 0.2, ease: EASE }}>
            <Button size={size} variant="primary" isPending={state === "starting"} onPress={start}>
              {({ isPending }) => (
                <>
                  {isPending ? <Spinner color="current" size="sm" /> : <IconPlayerPlay />}
                  {isPending ? "Iniciando" : "Iniciar"}
                </>
              )}
            </Button>
          </motion.div>
        ) : (
          <motion.div key="run" className="flex gap-2" initial={{ opacity: 0, scale: 0.96 }} animate={{ opacity: 1, scale: 1 }} exit={{ opacity: 0, scale: 0.96 }} transition={{ duration: 0.2, ease: EASE }}>
            <Button size={size} variant="secondary" isDisabled={busy} onPress={() => setConfirm(true)}>
              <IconPlayerStop />
              Detener
            </Button>
            <Button size={size} variant="primary" isPending={state === "restarting"} isDisabled={state === "stopping"} onPress={restart}>
              {({ isPending }) => (
                <>
                  {isPending ? <Spinner color="current" size="sm" /> : <IconRefresh />}
                  {isPending ? "Reiniciando" : "Reiniciar"}
                </>
              )}
            </Button>
          </motion.div>
        )}
      </AnimatePresence>
      <AlertDialog.Backdrop isOpen={confirm} onOpenChange={setConfirm}>
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[420px]">
            <AlertDialog.Header>
              <AlertDialog.Icon status="warning" />
              <AlertDialog.Heading>¿Detener {info.name}?</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body>
              <p className="text-sm text-muted">
                {info.kind === "proxy" ? (
                  <>
                    Hay <span className="num text-foreground">{players.length}</span> jugadores en la red. Se les desconecta de todos los servidores y nadie puede entrar hasta encenderlo.
                  </>
                ) : (
                  <>
                    Hay <span className="num text-foreground">{players.length}</span> jugadores conectados. Se guardará el mundo y se les desconectará.
                  </>
                )}
              </p>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                Cancelar
              </Button>
              <Button slot="close" variant="danger" onPress={stop}>
                {info.kind === "proxy" ? "Detener proxy" : "Detener servidor"}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </>
  );
}

export function Panel({ title, action, children, className = "", bodyClass = "p-5" }: { title?: ReactNode; action?: ReactNode; children: ReactNode; className?: string; bodyClass?: string }) {
  return (
    <section className={`flex flex-col rounded-xl border border-line bg-surface ${className}`}>
      {title && (
        <header className="flex h-12 shrink-0 items-center justify-between gap-3 border-b border-line px-5">
          <h2 className="text-[13.5px] font-semibold">{title}</h2>
          {action}
        </header>
      )}
      <div className={`min-h-0 flex-1 ${bodyClass}`}>{children}</div>
    </section>
  );
}

/** Entrada escalonada para los bloques de una página. */
export const stagger = {
  container: { animate: { transition: { staggerChildren: 0.05 } } },
  item: {
    initial: { opacity: 0, y: 10 },
    animate: { opacity: 1, y: 0, transition: { duration: 0.4, ease: EASE } },
  },
};

/** Encabezado de página: título, datos de contexto y acciones. */
export function PageHeader({ title, meta, children }: { title: string; meta?: ReactNode; children?: ReactNode }) {
  return (
    <motion.div variants={stagger.item} className="flex flex-wrap items-end gap-x-6 gap-y-3">
      <div className="min-w-0">
        <h1 className="text-2xl font-semibold tracking-tight">{title}</h1>
        {meta && <div className="mt-1.5 flex flex-wrap items-center gap-3 text-[13px] text-muted">{meta}</div>}
      </div>
      {children && <div className="ml-auto flex items-center gap-2">{children}</div>}
    </motion.div>
  );
}

export const Dot = () => <span className="h-3.5 w-px bg-line-strong" />;

/** Página con entrada escalonada. */
export function Page({ children, wide = false, className = "" }: { children: ReactNode; wide?: boolean; className?: string }) {
  return (
    <motion.div
      className={`mx-auto flex w-full flex-col gap-5 px-8 pt-7 pb-16 ${wide ? "max-w-[1480px]" : "max-w-[1320px]"} ${className}`}
      initial="initial"
      animate="animate"
      variants={stagger.container}
    >
      {children}
    </motion.div>
  );
}

/** Pestañas subrayadas con indicador animado. */
export function UnderTabs<T extends string>({ id, tabs, value, onChange }: { id: string; tabs: { id: T; label: string; count?: number }[]; value: T; onChange: (v: T) => void }) {
  return (
    <div role="tablist" className="flex gap-1 border-b border-line">
      {tabs.map((t) => {
        const on = t.id === value;
        return (
          <button
            key={t.id}
            role="tab"
            aria-selected={on}
            onClick={() => onChange(t.id)}
            className={`relative flex h-10 items-center gap-2 px-3 text-[13.5px] transition-colors ${on ? "text-foreground" : "text-muted hover:text-foreground"}`}
          >
            {t.label}
            {t.count !== undefined && <span className={`num text-xs ${on ? "text-muted" : "text-subtle"}`}>{t.count}</span>}
            {on && <motion.span layoutId={`tab-${id}`} className="absolute inset-x-2 -bottom-px h-0.5 rounded-full bg-foreground" transition={{ type: "spring", duration: 0.35, bounce: 0.15 }} />}
          </button>
        );
      })}
    </div>
  );
}

export function Toggle({ on, onChange, label, children, disabled }: { on: boolean; onChange: (v: boolean) => void; label?: string; children?: ReactNode; disabled?: boolean }) {
  return (
    <Switch isSelected={on} onChange={onChange} aria-label={label} isDisabled={disabled}>
      <Switch.Content>
        <Switch.Control>
          <Switch.Thumb />
        </Switch.Control>
        {children}
      </Switch.Content>
    </Switch>
  );
}

export const fmtBytes = (mb: number) => (mb >= 1024 ? `${(mb / 1024).toFixed(1)} GB` : `${Math.round(mb)} MB`);

/** Tooltip ligero: aparece al pasar el mouse (con retraso) o al enfocar con teclado. Funciona con cualquier hijo. */
export function Hint({ content, children, delay = 350, className = "", align = "center" }: { content: ReactNode; children: ReactNode; delay?: number; className?: string; align?: "center" | "end" }) {
  const cx = align === "center" ? "-50%" : "0%";
  const [open, setOpen] = useState(false);
  const t = useRef<number>(0);
  const show = () => {
    clearTimeout(t.current);
    t.current = window.setTimeout(() => setOpen(true), delay);
  };
  const hide = () => {
    clearTimeout(t.current);
    setOpen(false);
  };
  return (
    <span className={`relative block ${className}`} onMouseEnter={show} onMouseLeave={hide} onFocus={show} onBlur={hide} onPointerDown={hide}>
      {children}
      <AnimatePresence>
        {open && (
          <motion.span
            role="tooltip"
            initial={{ opacity: 0, y: 4, x: cx }}
            animate={{ opacity: 1, y: 0, x: cx }}
            exit={{ opacity: 0, y: 2, x: cx }}
            transition={{ duration: 0.14, ease: EASE }}
            className={`pointer-events-none absolute bottom-[calc(100%+8px)] z-50 ${align === "center" ? "left-1/2" : "right-0"} block w-max max-w-60 rounded-md border border-line-strong bg-[#161616] px-2.5 py-1.5 text-left shadow-[0_12px_30px_-10px_rgb(0_0_0/0.9)]`}
          >
            {content}
          </motion.span>
        )}
      </AnimatePresence>
    </span>
  );
}

/** Inicial del servidor con su tono. */
export function ServerMark({ s, size = 32 }: { s: Pick<ServerInfo, "id" | "name">; size?: number }) {
  const c = serverColor(s.id);
  return (
    <span
      className="grid shrink-0 place-items-center rounded-md font-mono font-semibold"
      style={{ width: size, height: size, fontSize: size * 0.4, color: c, background: `color-mix(in srgb, ${c} 16%, #0f0f0f)` }}
    >
      {s.name.trim()[0]?.toUpperCase() ?? "?"}
    </span>
  );
}

