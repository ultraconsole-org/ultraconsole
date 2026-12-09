import { Modal, Toast, toast } from "@heroui/react";
import {
  IconArchive,
  IconBell,
  IconForms,
  IconGitBranch,
  IconMenu2,
  IconPlayerStop,
  IconPointer,
  IconRefresh,
  IconSearch,
  IconServer2,
  IconSettings,
  IconTable,
  IconUsers,
  IconActivityHeartbeat,
  IconPuzzle,
} from "@tabler/icons-react";
import { AnimatePresence, MotionConfig, motion } from "motion/react";
import { useEffect, useMemo, useState } from "react";
import { ButtonsSection, FormsSection, MenusSection, StatusSection, TablesSection } from "./sections";
import { EASE, KeyHint } from "./ui";
import { WorkflowsSection } from "./workflows";

const NAV = [
  { id: "botones", label: "Botones", icon: IconPointer },
  { id: "formularios", label: "Formularios", icon: IconForms },
  { id: "menus", label: "Menús", icon: IconMenu2 },
  { id: "tablas", label: "Tablas y listas", icon: IconTable },
  { id: "estados", label: "Estados y avisos", icon: IconActivityHeartbeat },
  { id: "workflows", label: "Workflows", icon: IconGitBranch },
];

function useActiveSection() {
  const [active, setActive] = useState(NAV[0].id);
  useEffect(() => {
    const els = [...document.querySelectorAll<HTMLElement>("[data-section]")];
    const io = new IntersectionObserver(
      (entries) => {
        const vis = entries.filter((e) => e.isIntersecting).sort((a, b) => a.boundingClientRect.top - b.boundingClientRect.top);
        if (vis[0]) setActive(vis[0].target.id);
      },
      { rootMargin: "-20% 0px -60% 0px" },
    );
    els.forEach((e) => io.observe(e));
    return () => io.disconnect();
  }, []);
  return [active, setActive] as const;
}

/* ------------------------------------------------------------------ */
/* Paleta de comandos (Ctrl K)                                         */
/* ------------------------------------------------------------------ */

type Cmd = { id: string; label: string; group: string; icon: typeof IconSearch; hint?: string; run: () => void };

function CommandPalette({ open, onOpenChange, go }: { open: boolean; onOpenChange: (v: boolean) => void; go: (id: string) => void }) {
  const [q, setQ] = useState("");
  const [idx, setIdx] = useState(0);

  const cmds: Cmd[] = useMemo(
    () => [
      ...NAV.map((n) => ({ id: n.id, label: n.label, group: "Ir a", icon: n.icon, run: () => go(n.id) })),
      { id: "restart", label: "Reiniciar servidor", group: "Acciones", icon: IconRefresh, hint: "Ctrl R", run: () => toast("Reiniciando Survival…") },
      { id: "backup", label: "Crear respaldo", group: "Acciones", icon: IconArchive, run: () => toast.success("Respaldo en cola") },
      { id: "stop", label: "Detener servidor", group: "Acciones", icon: IconPlayerStop, run: () => toast.warning("Usa el botón Detener para confirmar") },
      { id: "p-alex", label: "Alex_Rivera", group: "Jugadores", icon: IconUsers, run: () => go("tablas") },
      { id: "p-kiki", label: "Kiki", group: "Jugadores", icon: IconUsers, run: () => go("tablas") },
      { id: "pl-ess", label: "EssentialsX", group: "Plugins", icon: IconPuzzle, run: () => go("estados") },
      { id: "pl-lp", label: "LuckPerms", group: "Plugins", icon: IconPuzzle, run: () => go("estados") },
      { id: "settings", label: "Ajustes del servidor", group: "Acciones", icon: IconSettings, run: () => go("formularios") },
    ],
    [go],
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
        <Modal.Dialog className="overflow-hidden p-0 sm:max-w-[560px]" aria-label="Paleta de comandos">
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
              placeholder="Busca una sección, jugador, plugin o acción"
              className="h-12 flex-1 bg-transparent text-[15px] text-foreground outline-none placeholder:text-[#6b6a66]"
              aria-label="Buscar"
            />
            <KeyHint>Esc</KeyHint>
          </div>
          <motion.div layout className="max-h-[360px] overflow-y-auto p-2" transition={{ duration: 0.2, ease: EASE }}>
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
                        {i === idx && (
                          <motion.span layoutId="cmd-hl" className="absolute inset-0 rounded-md bg-[#1d1d1d]" transition={{ duration: 0.18, ease: EASE }} />
                        )}
                        <I className="relative size-4" />
                        <span className="relative">{c.label}</span>
                        {c.hint && <span className="relative ms-auto font-mono text-[11px] text-subtle">{c.hint}</span>}
                      </button>
                    );
                  })}
              </div>
            ))}
          </motion.div>
          <div className="flex items-center gap-4 border-t border-line px-4 py-2 text-xs text-subtle">
            <span className="flex items-center gap-1.5"><KeyHint>↑</KeyHint><KeyHint>↓</KeyHint> moverse</span>
            <span className="flex items-center gap-1.5"><KeyHint>Enter</KeyHint> abrir</span>
          </div>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

/* ------------------------------------------------------------------ */
/* Página                                                              */
/* ------------------------------------------------------------------ */

export default function App() {
  const [active, setActive] = useActiveSection();
  const [palette, setPalette] = useState(false);

  const go = useMemo(
    () => (id: string) => {
      setActive(id);
      document.getElementById(id)?.scrollIntoView({ behavior: "smooth", block: "start" });
    },
    [setActive],
  );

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

  const current = NAV.find((n) => n.id === active)!;

  return (
    <MotionConfig reducedMotion="user">
      <div className="grid min-h-dvh grid-cols-[248px_minmax(0,1fr)]">
        <aside className="sticky top-0 flex h-dvh flex-col gap-1 border-r border-line p-3">
          <button className="mb-3 flex items-center gap-2.5 rounded-lg border border-line bg-surface p-2 text-left transition-colors hover:border-line-strong">
            <span className="grid size-8 place-items-center rounded-md bg-[#13233a] text-accent-text">
              <IconServer2 className="size-4" />
            </span>
            <span className="min-w-0 flex-1">
              <span className="block text-[13px] font-semibold">UltraConsole</span>
              <span className="block text-xs text-subtle">Componentes</span>
            </span>
          </button>
          <p className="px-2.5 pt-3 pb-1.5 text-xs text-subtle">Catálogo</p>
          <nav className="flex flex-col gap-0.5">
            {NAV.map((n) => {
              const on = n.id === active;
              const I = n.icon;
              return (
                <button
                  key={n.id}
                  onClick={() => go(n.id)}
                  className={`relative flex h-[34px] items-center gap-2.5 rounded-md px-2.5 text-left text-[13.5px] transition-colors duration-150 ${on ? "font-medium text-foreground" : "text-muted hover:text-foreground"}`}
                >
                  {on && (
                    <motion.span
                      layoutId="nav-active"
                      className="absolute inset-0 rounded-md bg-[#1a1a1a]"
                      transition={{ type: "spring", duration: 0.35, bounce: 0.15 }}
                    />
                  )}
                  <I className={`relative size-4 transition-colors ${on ? "text-accent-text" : ""}`} />
                  <span className="relative">{n.label}</span>
                </button>
              );
            })}
          </nav>
        </aside>

        <div className="min-w-0">
          <header className="sticky top-0 z-10 flex h-14 items-center gap-3 border-b border-line bg-[#0a0a0a]/80 px-6 backdrop-blur-md">
            <div className="flex items-center gap-2 text-sm text-muted">
              <span>Componentes</span>
              <span className="text-[#3a3a3a]">/</span>
              <span className="relative inline-grid overflow-hidden">
                <AnimatePresence mode="popLayout" initial={false}>
                  <motion.span
                    key={current.id}
                    className="font-medium text-foreground"
                    initial={{ y: 12, opacity: 0 }}
                    animate={{ y: 0, opacity: 1 }}
                    exit={{ y: -12, opacity: 0 }}
                    transition={{ duration: 0.22, ease: EASE }}
                  >
                    {current.label}
                  </motion.span>
                </AnimatePresence>
              </span>
            </div>
            <div className="flex-1" />
            <button
              onClick={() => setPalette(true)}
              className="flex h-8 w-60 items-center gap-2 rounded-md border border-line-strong bg-[#0f0f0f] pr-2 pl-2.5 text-[13px] text-subtle transition-colors hover:border-[#3a3a3a] hover:text-muted"
            >
              <IconSearch className="size-4" />
              Buscar
              <span className="ms-auto"><KeyHint>Ctrl K</KeyHint></span>
            </button>
            <button
              aria-label="Notificaciones"
              onClick={() => toast("Sin notificaciones nuevas")}
              className="grid size-8 place-items-center rounded-md text-muted transition-colors hover:bg-[#161616] hover:text-foreground"
            >
              <IconBell className="size-4" />
            </button>
          </header>

          <main className="mx-auto flex max-w-[1100px] flex-col gap-14 px-8 pt-8 pb-32">
            <motion.h1
              className="text-2xl font-semibold tracking-tight"
              initial={{ opacity: 0, y: 8 }}
              animate={{ opacity: 1, y: 0 }}
              transition={{ duration: 0.5, ease: EASE }}
            >
              Componentes
            </motion.h1>
            <ButtonsSection />
            <FormsSection />
            <MenusSection onOpenPalette={() => setPalette(true)} />
            <TablesSection />
            <StatusSection />
            <WorkflowsSection />
          </main>
        </div>
      </div>
      <CommandPalette open={palette} onOpenChange={setPalette} go={go} />
      <Toast.Provider placement="bottom end" />
    </MotionConfig>
  );
}
