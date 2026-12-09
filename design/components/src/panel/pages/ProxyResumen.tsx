import { toast } from "@heroui/react";
import { IconArrowRight, IconCopy, IconWorldWww } from "@tabler/icons-react";
import { motion } from "motion/react";
import { AnimatedNumber, EASE } from "../../ui";
import { PowerButtons, ServerMark, StatusText, stagger } from "../common";
import { fmtGB } from "../servers";
import { navigate } from "../router";
import { duration, last, onlineTargets, useServer } from "../server";
import { getServer, serverColor, useServers } from "../servers";
import { FORWARDING, PLACE, placeOf, publicAddress } from "../network";
import { Attention, Footer, Metric } from "./Resumen";
import { Terminal } from "./Consola";
import { TwofaNudge } from "./Cuenta";

function Header() {
  const { state, startedAt, info } = useServer();
  const addr = publicAddress(info.port);
  return (
    <motion.div variants={stagger.item} className="flex flex-wrap items-center gap-x-6 gap-y-3">
      <h1 className="text-2xl font-semibold tracking-tight">{info.name}</h1>
      <div className="flex items-center gap-3 text-[13px] text-muted">
        <button onClick={() => (navigator.clipboard?.writeText(addr), toast.success("Dirección copiada"))} className="group flex items-center gap-1.5 font-mono text-foreground transition-colors hover:text-accent-text">
          {addr}
          <IconCopy className="size-3.5 text-subtle transition-colors group-hover:text-accent-text" />
        </button>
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

export function Metrics() {
  const { state, cpu, ram, info, players } = useServer();
  const on = state === "online";
  const net = info.net!;
  const up = onlineTargets(net).length;
  return (
    <motion.div variants={stagger.item} className="grid grid-cols-4 divide-x divide-line rounded-xl border border-line [&>*]:px-5 [&>*]:py-3.5">
      <div>
        <p className="text-xs text-subtle">En la red</p>
        <p className="mt-1 text-[22px] leading-none font-semibold tracking-tight">
          {on ? <AnimatedNumber value={players.length} /> : "–"}
          <span className="ms-0.5 text-sm font-normal text-subtle"> / {net.showMax}</span>
        </p>
      </div>
      <div>
        <p className="text-xs text-subtle">Servidores encendidos</p>
        <p className={`mt-1 text-[22px] leading-none font-semibold tracking-tight ${net.backends.length && !up ? "text-danger" : ""}`}>
          {up}
          <span className="ms-0.5 text-sm font-normal text-subtle"> / {net.backends.length}</span>
        </p>
      </div>
      <Metric label="CPU" value={<AnimatedNumber value={last(cpu)} />} unit="%" spark={cpu} color="#3987e5" />
      <Metric label="Memoria" value={<AnimatedNumber value={last(ram)} decimals={1} />} unit={` / ${fmtGB(info.ram)} GB`} spark={ram} color="#8eb8f2" />
    </motion.div>
  );
}

/** Cuántos hay en cada servidor de la red. */
function Network() {
  const { info, players, state } = useServer();
  useServers();
  const net = info.net!;
  const up = onlineTargets(net);
  const total = Math.max(1, players.length);
  return (
    <section className="flex min-h-0 flex-col overflow-hidden rounded-xl border border-line bg-surface">
      <header className="flex h-12 shrink-0 items-center justify-between border-b border-line px-4">
        <h2 className="text-[13px] font-semibold">Red</h2>
        <button onClick={() => navigate("/red")} className="flex items-center gap-1 text-xs text-muted transition-colors hover:text-foreground">
          Administrar <IconArrowRight className="size-3.5" />
        </button>
      </header>
      <ul className="min-h-0 flex-1 overflow-y-auto p-1.5">
        {net.backends.map((b) => {
          const s = b.serverId ? getServer(b.serverId) : undefined;
          const n = players.filter((p) => p.world === b.name).length;
          const on = up.includes(b.name);
          return (
            <li key={b.name}>
              <button
                onClick={() => navigate(s ? `/s/${s.id}` : "/red")}
                className="flex w-full flex-col gap-1.5 rounded-md px-2.5 py-2.5 text-left hover:bg-[#161616]"
              >
                <span className="flex w-full items-center gap-2.5">
                  {s ? (
                    <ServerMark s={s} size={22} />
                  ) : (
                    <span className="grid size-[22px] place-items-center rounded-md bg-[#1a1a1a] text-muted">
                      <IconWorldWww className="size-3.5" />
                    </span>
                  )}
                  <span className="min-w-0 flex-1 truncate text-[13px]">{s?.name ?? b.name}</span>
                  {s ? <StatusText state={s.state} className="text-xs" /> : <span className={`text-xs ${on ? "text-muted" : "text-danger"}`}>{on ? PLACE[placeOf(b)].split(" · ")[1] : "No responde"}</span>}
                  <span className="num w-6 text-right text-[13px]">{on && state === "online" ? n : "–"}</span>
                </span>
                <span className="h-1 w-full overflow-hidden rounded-full bg-[#1a1a1a]">
                  <motion.span className="block h-full rounded-full" style={{ background: s ? serverColor(s.id) : "#8a8984" }} animate={{ width: `${(n / total) * 100}%` }} transition={{ duration: 0.4, ease: EASE }} />
                </span>
              </button>
            </li>
          );
        })}
        {net.backends.length === 0 && (
          <li>
            <button onClick={() => navigate("/red")} className="w-full py-10 text-center text-[13px] text-subtle hover:text-foreground">
              La red no tiene servidores
            </button>
          </li>
        )}
      </ul>
      <footer className="border-t border-line px-4 py-2.5 text-xs text-subtle">
        Reenvío {FORWARDING[net.forwarding].label} · {net.onlineMode ? "verifica cuentas" : <span className="text-danger">no verifica cuentas</span>}
      </footer>
    </section>
  );
}

export function ProxyResumen() {
  return (
    <motion.div className="mx-auto flex h-[calc(100dvh-3.5rem)] min-h-[680px] w-full max-w-[1400px] flex-col gap-4 px-8 pt-6 pb-6" initial="initial" animate="animate" variants={stagger.container}>
      <Header />
      <Metrics />
      <TwofaNudge />
      <Attention />
      <motion.div variants={stagger.item} className="grid min-h-0 flex-1 grid-cols-[minmax(0,3fr)_minmax(260px,1.1fr)] gap-4">
        <Terminal compact />
        <Network />
      </motion.div>
      <Footer />
    </motion.div>
  );
}
