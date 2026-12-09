import { Dropdown, Label, toast } from "@heroui/react";
import { IconAlertTriangle, IconArchive, IconArrowRight, IconBug, IconCalendarTime, IconCopy, IconPlus, IconSitemap, IconX } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useEffect, useState, type ReactNode } from "react";
import { api } from "../api";
import { canOn, useAccess, useCan } from "../team";
import { AnimatedNumber, EASE, PlayerHead } from "../../ui";
import { Sparkline } from "../charts";
import { PowerButtons, StatusText, stagger } from "../common";
import { navigate } from "../router";
import { ago, duration, last, useServer } from "../server";
import { useHealth } from "../health";
import { fmtGB, getServer, getServers, serverPath, useServers } from "../servers";
import { isProxy, publicAddress } from "../network";
import { Terminal } from "./Consola";
import { TwofaNudge } from "./Cuenta";

function Header() {
  const { state, startedAt, info } = useServer();
  useServers();
  const proxy = info.behind ? getServer(info.behind) : undefined;
  const addr = publicAddress(info.port);
  const access = useAccess();
  // Proxies a los que se puede sumar: los que el usuario puede editar y donde todavía no está.
  const nets = isProxy(info) || info.control === "observe"
    ? []
    : getServers().filter((p) => isProxy(p) && p.net && canOn(access, p.id, "red.edit") && !p.net.backends.some((b) => b.serverId === info.id) && (!p.node || p.node.online));
  return (
    <motion.div variants={stagger.item} className="flex flex-wrap items-center gap-x-6 gap-y-3">
      <h1 className="text-2xl font-semibold tracking-tight">{info.name}</h1>
      <div className="flex items-center gap-3 text-[13px] text-muted">
        {proxy ? (
          <button onClick={() => navigate(serverPath(proxy.id, "/red"))} className="group flex items-center gap-1.5 transition-colors hover:text-foreground">
            <IconSitemap className="size-3.5 text-subtle group-hover:text-foreground" />
            Detrás de <span className="text-foreground group-hover:text-accent-text">{proxy.name}</span>
            <span className="font-mono text-subtle">· {publicAddress(proxy.port)}</span>
          </button>
        ) : (
        <button
          onClick={() => (navigator.clipboard?.writeText(addr), toast.success("Dirección copiada"))}
          className="group flex items-center gap-1.5 font-mono text-foreground transition-colors hover:text-accent-text"
        >
          {addr}
          <IconCopy className="size-3.5 text-subtle transition-colors group-hover:text-accent-text" />
        </button>
        )}
        {nets.length > 0 && (
          <Dropdown>
            <Dropdown.Trigger aria-label="Agregar a una red" className="group flex items-center gap-1 text-muted transition-colors hover:text-foreground">
              <IconPlus className="size-3.5 text-subtle group-hover:text-foreground" />
              {proxy ? "Otra red" : "Agregar a una red"}
            </Dropdown.Trigger>
            <Dropdown.Popover placement="bottom start" className="min-w-56">
              <Dropdown.Menu onAction={(k) => navigate(`${serverPath(String(k), "/red")}?agregar=${encodeURIComponent(info.id)}`)}>
                {nets.map((p) => (
                  <Dropdown.Item key={p.id} id={p.id} textValue={p.name}>
                    <IconSitemap className="size-4 text-muted" />
                    <Label>{p.name}</Label>
                    <span className="ms-auto font-mono text-xs text-subtle">{p.node ? p.node.name : publicAddress(p.port)}</span>
                  </Dropdown.Item>
                ))}
              </Dropdown.Menu>
            </Dropdown.Popover>
          </Dropdown>
        )}
        <span className="text-[#3a3a3a]">·</span>
        <span>
          {info.sw} {info.v}
        </span>
        <span className="text-[#3a3a3a]">·</span>
        <span>
          <StatusText state={state} />
          {state === "online" && <span> desde hace {duration(startedAt)}</span>}
        </span>
      </div>
      <div className="ml-auto flex items-center gap-2">
        <PowerButtons />
      </div>
    </motion.div>
  );
}

export function Metric({ label, value, unit, spark, color, tone }: { label: string; value: ReactNode; unit?: string; spark: number[]; color: string; tone?: string }) {
  return (
    <div className="flex items-center justify-between gap-4">
      <div>
        <p className="text-xs text-subtle">{label}</p>
        <p className={`mt-1 text-[22px] leading-none font-semibold tracking-tight ${tone ?? ""}`}>
          {value}
          {unit && <span className="ms-0.5 text-sm font-normal text-subtle">{unit}</span>}
        </p>
      </div>
      <Sparkline data={spark} color={color} w={96} h={30} />
    </div>
  );
}

export function Metrics() {
  const { state, tps, ticks, cpu, ram, info } = useServer();
  const on = state === "online";
  const t = last(tps);
  const real = on && ticks === "ok";
  return (
    <motion.div variants={stagger.item} className="grid grid-cols-3 divide-x divide-line rounded-xl border border-line [&>*]:px-5 [&>*]:py-3.5">
      <Metric label="TPS" value={real ? <AnimatedNumber value={t} decimals={1} /> : "–"} spark={tps} color={!real ? "#4a4a4a" : t < 18 ? "#f2b72c" : "#199e70"} tone={!real ? "text-subtle" : t < 18 ? "text-warning" : ""} />
      <Metric label="CPU" value={<AnimatedNumber value={last(cpu)} />} unit="%" spark={cpu} color="#3987e5" />
      <Metric label="Memoria" value={<AnimatedNumber value={last(ram)} decimals={1} />} unit={` / ${fmtGB(info.ram)} GB`} spark={ram} color="#8eb8f2" />
    </motion.div>
  );
}

/** Problemas de salud primero; si no hay, la última notificación sin leer que requiere atención. */
export function Attention() {
  const { notifs, markRead } = useServer();
  const health = useHealth();
  const problems = health.active.filter((c) => c.status === "error");
  if (problems.length)
    return (
      <motion.button
        variants={stagger.item}
        onClick={() => navigate("/salud")}
        className="flex shrink-0 items-center gap-3 rounded-lg border border-[#e5484d]/30 bg-[#e5484d]/[0.06] px-4 py-2.5 text-left text-[13px] transition-colors hover:bg-[#e5484d]/[0.09]"
      >
        <IconBug className="size-4 shrink-0 text-danger" />
        <span className="min-w-0 truncate">
          <span className="font-medium">
            {problems.length} {problems.length === 1 ? "problema" : "problemas"} de salud
          </span>
          <span className="text-muted"> · {problems.map((c) => `${c.title}: ${c.value}`).join(" · ")}</span>
        </span>
        {health.warns > 0 && <span className="num shrink-0 text-xs text-subtle">+{health.warns} avisos</span>}
        <span className="flex-1" />
        <span className="flex shrink-0 items-center gap-1 text-xs text-accent-text">
          Ver salud <IconArrowRight className="size-3.5" />
        </span>
      </motion.button>
    );
  const items = notifs.filter((n) => !n.read && (n.kind === "error" || n.kind === "warn"));
  const n = items[0];
  return (
    <AnimatePresence initial={false}>
      {n && (
        <motion.div key="att" initial={{ opacity: 0, height: 0 }} animate={{ opacity: 1, height: "auto" }} exit={{ opacity: 0, height: 0 }} transition={{ duration: 0.25, ease: EASE }} className="shrink-0 overflow-hidden">
          <div className={`flex items-center gap-3 rounded-lg border px-4 py-2.5 text-[13px] ${n.kind === "error" ? "border-[#e5484d]/30 bg-[#e5484d]/[0.06]" : "border-[#f2b72c]/25 bg-[#f2b72c]/[0.05]"}`}>
            {n.kind === "error" ? <IconBug className="size-4 shrink-0 text-danger" /> : <IconAlertTriangle className="size-4 shrink-0 text-warning" />}
            <AnimatePresence mode="popLayout" initial={false}>
              <motion.span key={n.id} initial={{ y: 8, opacity: 0 }} animate={{ y: 0, opacity: 1 }} exit={{ y: -8, opacity: 0 }} transition={{ duration: 0.2, ease: EASE }} className="min-w-0 truncate">
                <span className="font-medium">{n.title}</span>
                {n.body && <span className="text-muted"> · {n.body}</span>}
              </motion.span>
            </AnimatePresence>
            {items.length > 1 && <span className="num shrink-0 text-xs text-subtle">+{items.length - 1}</span>}
            <span className="flex-1" />
            {n.to && (
              <button onClick={() => (markRead(n.id), navigate(n.to!))} className="shrink-0 text-xs text-accent-text hover:underline">
                Ver
              </button>
            )}
            <button aria-label="Descartar" onClick={() => markRead(n.id)} className="grid size-6 shrink-0 place-items-center rounded text-subtle hover:bg-white/5 hover:text-foreground">
              <IconX className="size-3.5" />
            </button>
          </div>
        </motion.div>
      )}
    </AnimatePresence>
  );
}

function Online() {
  const { players, info } = useServer();
  return (
    <section className="flex min-h-0 flex-col overflow-hidden rounded-xl border border-line bg-surface">
      <header className="flex h-12 shrink-0 items-center justify-between border-b border-line px-4">
        <h2 className="text-[13px] font-semibold">
          Jugadores{" "}
          <span className="num ms-1 font-normal text-subtle">
            <AnimatedNumber value={players.length} />/{info.maxPlayers}
          </span>
        </h2>
        <button onClick={() => navigate("/jugadores")} className="flex items-center gap-1 text-xs text-muted transition-colors hover:text-foreground">
          Ver todos <IconArrowRight className="size-3.5" />
        </button>
      </header>
      <ul className="min-h-0 flex-1 overflow-y-auto p-1.5">
        <AnimatePresence initial={false}>
          {players.map((p) => (
            <motion.li
              key={p.name}
              layout="position"
              initial={{ opacity: 0, x: 8 }}
              animate={{ opacity: 1, x: 0 }}
              exit={{ opacity: 0, x: -8 }}
              transition={{ duration: 0.22, ease: EASE }}
              className="flex h-10 items-center gap-2.5 rounded-md px-2.5 hover:bg-[#161616]"
            >
              <PlayerHead name={p.name} size={22} />
              <span className="min-w-0 flex-1 truncate text-[13px]">{p.name}</span>
              <span className="text-xs text-subtle">{p.world}</span>
            </motion.li>
          ))}
        </AnimatePresence>
        {players.length === 0 && <li className="py-10 text-center text-[13px] text-subtle">Nadie conectado</li>}
      </ul>
    </section>
  );
}

type FootData = { next?: { name: string; at: number } | null; backup?: number | null };

/** Próximo workflow programado y último respaldo, leídos del servidor. Cada parte solo con su permiso. */
function useFoot(id: string, wf: boolean, bk: boolean) {
  const [d, setD] = useState<FootData>({});
  useEffect(() => {
    let live = true;
    const load = () => {
      if (wf)
        api
          .get<{ workflows: { name: string; on: boolean; next?: number }[] }>(`/api/servers/${encodeURIComponent(id)}/workflows`)
          .then((r) => {
            const n = r.workflows.filter((w) => w.on && w.next).sort((x, y) => x.next! - y.next!)[0];
            if (live) setD((p) => ({ ...p, next: n ? { name: n.name, at: n.next! } : null }));
          })
          .catch(() => undefined);
      if (bk)
        api
          .get<{ backups: { created: number }[] }>(`/api/servers/${encodeURIComponent(id)}/backups`)
          .then((r) => live && setD((p) => ({ ...p, backup: r.backups.reduce<number | null>((m, b) => (m === null || b.created > m ? b.created : m), null) })))
          .catch(() => undefined);
    };
    load();
    const t = window.setInterval(load, 60_000);
    return () => {
      live = false;
      clearInterval(t);
    };
  }, [id, wf, bk]);
  return d;
}

const hhmm = (ts: number) => {
  const d = new Date(ts);
  const t = d.toLocaleTimeString("es", { hour: "2-digit", minute: "2-digit" });
  return d.toDateString() === new Date().toDateString() ? t : `${d.toLocaleDateString("es", { weekday: "short", day: "numeric" })}, ${t}`;
};

export function Footer() {
  const { info } = useServer();
  const can = useCan(info.id);
  const wf = can("tareas.view");
  const bk = can("respaldos.view");
  const { next, backup } = useFoot(info.id, wf, bk);
  return (
    <motion.div variants={stagger.item} className="flex flex-wrap items-center gap-x-6 gap-y-2 text-[13px] text-muted">
      {wf && next !== undefined && (
        <button onClick={() => navigate("/tareas")} className="flex items-center gap-2 transition-colors hover:text-foreground">
          <IconCalendarTime className="size-4 text-subtle" />
          {next ? (
            <>
              Próximo: <span className="text-foreground">{next.name}</span> a las <span className="num text-foreground">{hhmm(next.at)}</span>
            </>
          ) : (
            "Sin workflows programados"
          )}
        </button>
      )}
      {bk && backup !== undefined && (
        <button onClick={() => navigate("/respaldos")} className={`flex items-center gap-2 transition-colors hover:text-foreground ${backup ? "" : "text-warning"}`}>
          <IconArchive className={`size-4 ${backup ? "text-subtle" : ""}`} />
          {backup ? `Último respaldo ${ago(backup)}` : "Sin respaldos"}
        </button>
      )}
    </motion.div>
  );
}

export function Resumen() {
  return (
    <motion.div
      className="mx-auto flex h-[calc(100dvh-3.5rem)] min-h-[680px] w-full max-w-[1400px] flex-col gap-4 px-8 pt-6 pb-6"
      initial="initial"
      animate="animate"
      variants={stagger.container}
    >
      <Header />
      <Metrics />
      <TwofaNudge />
      <Attention />
      <motion.div variants={stagger.item} className="grid min-h-0 flex-1 grid-cols-[minmax(0,3fr)_minmax(240px,1fr)] gap-4">
        <Terminal compact />
        <Online />
      </motion.div>
      <Footer />
    </motion.div>
  );
}
