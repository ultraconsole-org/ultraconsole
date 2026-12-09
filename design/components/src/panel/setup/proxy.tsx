import { Button, Input, Spinner, TextField } from "@heroui/react";
import { RamInput, fmtGB } from "../pages/Ajustes";
import { IconCheck, IconDice5, IconWorldWww } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import type { ReactNode } from "react";
import { EASE } from "../../ui";
import { ServerMark, StatusText, Toggle } from "../common";
import { freeRam, getServers, onTarget, slug, SW_NAME, useMachine, type Forwarding, type ServerInfo } from "../servers";
import { FORWARDING, PLACE, bestForwarding, forwardingFor, isProxy, joinChanges, placeOf, publicAddress, signed, supportsModern } from "../network";
import { nextFreePort, randomName, usedPorts, useVersions, type Inspection } from "./data";
import { nameProblem } from "./steps";
import { Choice, Row, StepHead } from "./ui";

/* ======================= Estado ======================= */

export type ProxySw = "velocity" | "bungeecord";
export const PROXY_SW: { id: ProxySw; desc: string; note?: string; color: string }[] = [
  { id: "velocity", note: "Recomendado", desc: "Rápido y con reenvío moderno: cada servidor rechaza a quien no venga del proxy.", color: "#3987E5" },
  { id: "bungeecord", desc: "El original, con más plugins antiguos. Su reenvío no lleva firma; se protege con BungeeGuard.", color: "#F2B72C" },
];

export type ProxyState = {
  sw: ProxySw;
  name: string;
  /** Servidores del panel detrás, en el orden de entrada. */
  members: string[];
  /** Dar 25565 al proxy y mover al servidor que lo tenía. */
  takeover: boolean;
  forwarding: Forwarding;
  ram: number;
  /** Servidor al que se le quita la memoria que falta. */
  steal: string | null;
  online: boolean;
  autostart: boolean;
  /** Conectar: servidores declarados que se quitan de la red. */
  drop: string[];
};

export function initProxy(): ProxyState {
  return { sw: "velocity", name: freeProxyName(), members: [], takeover: true, forwarding: "modern", ram: 1, steal: null, online: true, autostart: true, drop: [] };
}
function freeProxyName() {
  return randomName("proxy");
}
const display = (sw: string) => SW_NAME[sw] ?? sw;

/** Servidores que se pueden poner detrás de un proxy nuevo: administrados, listos y sin proxy. */
export const proxyCandidates = () => getServers().filter(onTarget).filter((s) => !isProxy(s) && !s.behind && s.control !== "observe" && s.status === "ready");

/* ======================= Conectar: lo que declara el proxy encontrado ======================= */

export type Declared = { name: string; host: string; port: number; server?: ServerInfo; problem?: string };
const loopback = (h: string) => h === "127.0.0.1" || h === "localhost" || h === "0.0.0.0";

/** Cada servidor de velocity.toml / config.yml, emparejado con los del panel por su puerto. */
export function declaredOf(d?: Inspection | null): Declared[] {
  return (d?.proxy?.servers ?? []).map((x) => {
    if (!loopback(x.host)) return x;
    const server = getServers().filter(onTarget).find((s) => s.port === x.port && !isProxy(s));
    if (!server) return { ...x, problem: `Nada del panel escucha en ${x.host}:${x.port}` };
    if (server.control === "observe" || server.status !== "ready") return { ...x, server, problem: `${server.name} no está administrado por UltraConsole` };
    if (server.behind) return { ...x, server, problem: `${server.name} ya está detrás de otro proxy` };
    return { ...x, server };
  });
}

/* ======================= Puertos ======================= */

/**
 * El proxy es la puerta de la red: lo normal es que tenga 25565 para que se entre sin escribir puerto.
 * Si 25565 lo tiene un servidor que va a quedar detrás, ese servidor pasa a otro puerto (y a escuchar en 127.0.0.1).
 * Es el mismo cálculo que hace el backend.
 */
export function portPlan(members: ServerInfo[], takeover: boolean, current?: number) {
  const holder = getServers().filter(onTarget).find((s) => s.port === 25565 && !isProxy(s));
  const memberHolds = !!holder && members.some((m) => m.id === holder.id);
  if (current) return { port: current, moves: [] as { id: string; name: string; from: number; to: number }[], holder, canTakeover: false };
  if (memberHolds && takeover) {
    const to = nextFreePort(25566);
    return { port: 25565, moves: [{ id: holder!.id, name: holder!.name, from: 25565, to }], holder, canTakeover: true };
  }
  const port = usedPorts()[25565] ? nextFreePort(25577) : 25565;
  return { port, moves: [] as { id: string; name: string; from: number; to: number }[], holder, canTakeover: memberHolds };
}

/* ======================= Memoria ======================= */

/** Memoria del proxy: si la máquina no tiene libre, se le quita lo que falta a otro servidor. */
export function memoryPlan(p: ProxyState) {
  const room = freeRam();
  const need = p.ram - room;
  const pool = getServers().filter(onTarget).filter((s) => s.control !== "observe" && s.status === "ready");
  const donor = pool.filter((s) => s.ram - need >= 1).sort((a, b) => b.ram - a.ram)[0];
  const stolen = p.steal ? pool.find((s) => s.id === p.steal) : undefined;
  const fits = need <= 0 || (!!stolen && stolen.ram - need >= 1);
  return { room, need, donor, stolen, fits };
}

export function MemoryValue({ p, set }: { p: ProxyState; set: (x: Partial<ProxyState>) => void }) {
  useMachine();
  const m = memoryPlan(p);
  if (m.need <= 0) return <span>{fmtGB(p.ram)} GB · quedan {fmtGB(m.room - p.ram)} GB libres</span>;
  if (m.stolen && m.fits)
    return (
      <span className="flex flex-wrap items-center gap-x-2">
        <span>
          {fmtGB(p.ram)} GB · se toman {fmtGB(m.need)} GB de {m.stolen.name} ({fmtGB(m.stolen.ram)} → {fmtGB(m.stolen.ram - m.need)} GB, al reiniciarlo)
        </span>
        <button onClick={() => set({ steal: null })} className="text-accent-text hover:underline">
          Deshacer
        </button>
      </span>
    );
  return (
    <span className="flex flex-wrap items-center gap-x-2">
      <span className="text-danger">
        Necesita {fmtGB(p.ram)} GB y {m.room ? `solo quedan ${fmtGB(m.room)} GB` : "no queda memoria"} sin asignar en esta máquina
      </span>
      {m.donor && (
        <button onClick={() => set({ steal: m.donor!.id })} className="text-accent-text hover:underline">
          Quitar {fmtGB(m.need)} GB a {m.donor.name}
        </button>
      )}
    </span>
  );
}

/* ======================= Pasos ======================= */

function LatestVersion({ sw }: { sw: ProxySw }) {
  const { list, error } = useVersions(sw);
  if (error) return null;
  if (!list) return <Spinner size="sm" className="size-3" />;
  const v = list.find((x) => !x.experimental) ?? list[0];
  return <span className="font-normal text-subtle">{v?.id}</span>;
}

export function ProxySoftwareStep({ p, set }: { p: ProxyState; set: (x: Partial<ProxyState>) => void }) {
  return (
    <>
      <StepHead title="Proxy" sub="Recibe a los jugadores, verifica sus cuentas y los reparte entre los servidores de atrás." />
      <div role="radiogroup" className="flex flex-col gap-2">
        {PROXY_SW.map((x) => (
          <Choice
            key={x.id}
            on={p.sw === x.id}
            onSelect={() => {
              const members = getServers().filter(onTarget).filter((s) => p.members.includes(s.id));
              set({ sw: x.id, forwarding: bestForwarding(display(x.id), members) });
            }}
            lead={
              <span className="grid size-9 shrink-0 place-items-center rounded-md font-mono text-[13px] font-semibold" style={{ color: x.color, background: `color-mix(in srgb, ${x.color} 14%, #0f0f0f)` }}>
                {display(x.id)[0]}
              </span>
            }
            title={
              <span className="flex items-center gap-2">
                {display(x.id)} {(x.id !== "bungeecord" || p.sw === x.id) && <LatestVersion sw={x.id} />}
              </span>
            }
            note={x.note}
            desc={x.desc}
          />
        ))}
      </div>
    </>
  );
}

export function MembersStep({ p, set }: { p: ProxyState; set: (x: Partial<ProxyState>) => void }) {
  useMachine();
  const cands = proxyCandidates();
  const members = cands.filter((s) => p.members.includes(s.id));
  const plan = portPlan(members, p.takeover);
  const toggle = (id: string) => {
    const next = p.members.includes(id) ? p.members.filter((x) => x !== id) : [...p.members, id];
    const ms = getServers().filter(onTarget).filter((s) => next.includes(s.id));
    set({ members: next, forwarding: p.sw === "velocity" && !ms.every(supportsModern) && p.forwarding === "modern" ? "bungeeguard" : p.forwarding });
  };
  return (
    <>
      <StepHead title="Servidores detrás" sub={`Escuchan solo en 127.0.0.1: desde fuera de la máquina se entra únicamente por el proxy. El primero que marques es la entrada.`} />
      {cands.length === 0 ? (
        <p className="rounded-lg border border-line bg-surface px-5 py-8 text-center text-[13px] text-subtle">No hay servidores disponibles: todos están detrás de un proxy o solo se observan. Puedes crear el proxy vacío y sumarlos después desde Red.</p>
      ) : (
        <div className="flex flex-col gap-2">
          {cands.map((s) => {
            const on = p.members.includes(s.id);
            const n = p.members.indexOf(s.id);
            const move = plan.moves.find((m) => m.id === s.id);
            return (
              <div key={s.id} className={`rounded-lg border transition-colors ${on ? "border-accent/60 bg-[#0d1520]" : "border-line bg-surface hover:border-line-strong"}`}>
                <button type="button" role="checkbox" aria-checked={on} onClick={() => toggle(s.id)} className="flex w-full items-center gap-3.5 px-4 py-3 text-left">
                  <ServerMark s={s} size={30} />
                  <span className="min-w-0 flex-1">
                    <span className="flex items-baseline gap-2 text-[14px] font-medium">
                      {s.name}
                      {n === 0 && <span className="text-xs font-normal text-accent-text">entrada</span>}
                      {n > 0 && <span className="num text-xs font-normal text-subtle">{n + 1}.º</span>}
                    </span>
                    <span className="block text-[13px] text-muted">
                      {s.sw} {s.v} · <span className="font-mono">:{s.port}</span> · <StatusText state={s.state} />
                    </span>
                  </span>
                  <span className={`grid size-[18px] shrink-0 place-items-center rounded-[4px] border transition-colors ${on ? "border-accent bg-accent" : "border-[#3a3a3a]"}`}>{on && <IconCheck className="size-3 text-white" stroke={3} />}</span>
                </button>
                <AnimatePresence initial={false}>
                  {on && (
                    <motion.ul initial={{ height: 0, opacity: 0 }} animate={{ height: "auto", opacity: 1 }} exit={{ height: 0, opacity: 0 }} transition={{ duration: 0.2, ease: EASE }} className="overflow-hidden px-4 pl-[62px] text-xs text-subtle">
                      <div className="flex flex-col gap-1 pb-3">
                        {joinChanges(s, { forwarding: p.forwarding }, move?.to).map((c) => (
                          <li key={c}>{c}</li>
                        ))}
                      </div>
                    </motion.ul>
                  )}
                </AnimatePresence>
              </div>
            );
          })}
        </div>
      )}
    </>
  );
}

/** Conectar: qué se hace con cada servidor que declara el proxy encontrado. */
export function MatchStep({ p, set, d }: { p: ProxyState; set: (x: Partial<ProxyState>) => void; d: Inspection }) {
  const list = declaredOf(d);
  return (
    <>
      <StepHead title="Servidores de la red" sub={`Los que declara ${display(d.software)}. Los de esta máquina pasan a escuchar solo en 127.0.0.1; los de otras máquinas se dejan como están.`} />
      {list.length === 0 && <p className="rounded-lg border border-line bg-surface px-5 py-8 text-center text-[13px] text-subtle">La configuración no declara ningún servidor.</p>}
      <div className="flex flex-col gap-2">
        {list.map((x) => {
          const local = loopback(x.host);
          const keep = !p.drop.includes(x.name) && !x.problem;
          return (
            <div key={x.name} className={`rounded-lg border px-4 py-3 ${keep ? "border-line bg-surface" : "border-line bg-transparent opacity-70"}`}>
              <div className="flex items-center gap-3.5">
                {x.server ? (
                  <ServerMark s={x.server} size={30} />
                ) : (
                  <span className="grid size-[30px] shrink-0 place-items-center rounded-md bg-[#161616] text-muted">
                    <IconWorldWww className="size-4" />
                  </span>
                )}
                <span className="min-w-0 flex-1">
                  <span className="block text-[14px] font-medium">
                    {x.name}
                    {x.server && <span className="font-normal text-muted"> → {x.server.name}</span>}
                  </span>
                  <span className="block text-[13px] text-subtle">
                    <span className="font-mono">
                      {x.host}:{x.port}
                    </span>{" "}
                    · {PLACE[placeOf({ host: x.host, serverId: local ? "x" : undefined })]}
                  </span>
                </span>
                {!x.problem && <Toggle label={`Mantener ${x.name} en la red`} on={keep} onChange={(v) => set({ drop: v ? p.drop.filter((n) => n !== x.name) : [...p.drop, x.name] })} />}
              </div>
              {x.problem ? (
                <p className="mt-2 pl-[44px] text-xs text-warning">{x.problem} · se quita de la configuración</p>
              ) : keep && x.server ? (
                <ul className="mt-2 flex flex-col gap-1 pl-[44px] text-xs text-subtle">
                  {joinChanges(x.server, { forwarding: p.forwarding }).map((c) => (
                    <li key={c}>{c}</li>
                  ))}
                </ul>
              ) : keep && !local && signed(p.forwarding) && p.forwarding !== d.proxy?.forwarding ? (
                <p className="mt-2 pl-[44px] text-xs text-subtle">Hay que poner el {p.forwarding === "modern" ? "secreto" : "token"} nuevo en {x.host} a mano; el panel te lo da al terminar.</p>
              ) : null}
            </div>
          );
        })}
      </div>
    </>
  );
}

/** Servidores del panel que quedan detrás según lo elegido. */
export function membersOf(p: ProxyState, d?: Inspection | null): ServerInfo[] {
  if (!d) return getServers().filter(onTarget).filter((s) => p.members.includes(s.id)).sort((a, b) => p.members.indexOf(a.id) - p.members.indexOf(b.id));
  return declaredOf(d).flatMap((x) => (x.server && !x.problem && !p.drop.includes(x.name) ? [x.server] : []));
}

export function ConnectionStep({ p, set, d }: { p: ProxyState; set: (x: Partial<ProxyState>) => void; d?: Inspection | null }) {
  const machine = useMachine();
  const members = membersOf(p, d);
  const plan = portPlan(members, p.takeover, d?.proxy?.port);
  const fallbackPort = portPlan(members, false).port;
  const nameErr = d ? null : nameProblem(p.name);
  const room = freeRam();
  const sw = display(d ? d.software : p.sw);
  const blockers = (f: Forwarding) => (f === "modern" ? members.filter((s) => !supportsModern(s)) : []);
  const max = Math.max(2, Math.min(4, room || 2));
  return (
    <>
      <StepHead title="Entrada a la red" sub={`Los jugadores entran por la IP de esta máquina${machine?.ip ? ` (${machine.ip})` : ""}.`} />
      <div className="rounded-lg border border-line bg-surface px-5">
        {!d && (
          <Row label="Nombre" hint={nameErr ? <span className="text-danger">{nameErr}</span> : <span className="font-mono">{machine?.serversDir}/{slug(p.name)}</span>}>
            <div className="flex items-center gap-1.5">
              <TextField aria-label="Nombre" value={p.name} onChange={(name) => set({ name })} isInvalid={!!nameErr} className="w-60">
                <Input />
              </TextField>
              <Button isIconOnly variant="ghost" size="sm" aria-label="Nombre al azar" onPress={() => set({ name: randomName("proxy") })}>
                <IconDice5 className="size-4" />
              </Button>
            </div>
          </Row>
        )}
        <div className="border-b border-line py-4">
          <p className="text-[13px] font-medium">Puerto</p>
          {plan.canTakeover ? (
            <div role="radiogroup" className="mt-3 flex flex-col gap-2">
              <Choice
                on={p.takeover}
                onSelect={() => set({ takeover: true })}
                title={<span className="font-mono">{publicAddress(25565)}</span>}
                note="Recomendado"
                desc={`${plan.holder!.name} pasa a 127.0.0.1:${portPlan(members, true).moves[0]?.to}. Los jugadores siguen entrando por la misma dirección, sin puerto.`}
              />
              <Choice
                on={!p.takeover}
                onSelect={() => set({ takeover: false })}
                title={<span className="font-mono">{publicAddress(fallbackPort)}</span>}
                desc={`${plan.holder!.name} se queda en 25565 pero solo para el proxy: quien entraba por ${machine?.ip} tendrá que escribir :${fallbackPort}.`}
              />
            </div>
          ) : (
            <p className="mt-1 text-xs text-subtle">
              <span className="font-mono text-foreground">{publicAddress(plan.port)}</span>
              {!d && plan.port !== 25565 && usedPorts()[25565] && <> · 25565 lo usa {usedPorts()[25565].split(" (")[0]}, que no entra a la red</>}
            </p>
          )}
        </div>
        <div className="border-b border-line py-4">
          <p className="text-[13px] font-medium">Reenvío de datos</p>
          <div role="radiogroup" className="mt-3 grid grid-cols-2 gap-2">
            {forwardingFor(sw)
              .filter((f) => f !== "none")
              .map((f) => {
                const b = blockers(f);
                return (
                  <Choice
                    key={f}
                    on={p.forwarding === f}
                    disabled={b.length > 0}
                    onSelect={() => set({ forwarding: f })}
                    title={FORWARDING[f].label}
                    note={f === bestForwarding(sw, members) ? "Recomendado" : undefined}
                    desc={b.length ? `${b.map((s) => `${s.name} (${s.sw} ${s.v})`).join(", ")} no lo acepta.` : FORWARDING[f].desc}
                  />
                );
              })}
          </div>
        </div>
        {!d && (
          <Row label="Memoria" hint={room < 1 ? <span className="text-warning">No queda memoria sin asignar: se resuelve en el resumen.</span> : "Para hasta unos 500 jugadores basta con 1 GB."}>
            <RamInput value={p.ram} max={max} onChange={(ram) => set({ ram, steal: null })} />
          </Row>
        )}
        <Row label="Verificar cuentas de Mojang" hint={p.online ? "Vale para todos los servidores de la red." : <span className="text-danger">Cualquiera entra a toda la red con el nombre de otro.</span>}>
          <Toggle on={p.online} onChange={(online) => set({ online })} label="Verificar cuentas" />
        </Row>
        {!d && (
          <Row label="Encender al iniciar la máquina" hint="Si la máquina se reinicia, la red vuelve sola.">
            <Toggle on={p.autostart} onChange={(autostart) => set({ autostart })} label="Encender al iniciar" />
          </Row>
        )}
      </div>
    </>
  );
}

/** Filas del resumen de un proxy (crear o conectar). */
export function proxySummaryRows(p: ProxyState, set: (x: Partial<ProxyState>) => void, d: Inspection | null | undefined, steps: { sw?: number; members: number; conn: number }) {
  const members = membersOf(p, d);
  const plan = portPlan(members, p.takeover, d?.proxy?.port);
  const ext = d ? declaredOf(d).filter((x) => !loopback(x.host) && !p.drop.includes(x.name)) : [];
  const rows: { label: string; value: ReactNode; step?: number }[] = [
    { label: "Proxy", value: d ? `${display(d.software)} ${d.version}` : display(p.sw), step: steps.sw },
    {
      label: "Detrás",
      value: members.length || ext.length ? [...members.map((s) => s.name), ...ext.map((x) => `${x.name} (${x.host})`)].join(" → ") : <span className="text-subtle">Ninguno todavía</span>,
      step: steps.members,
    },
    {
      label: "Entrada",
      value: (
        <span>
          <span className="font-mono">{publicAddress(plan.port)}</span>
          {plan.moves.map((m) => (
            <span key={m.id} className="text-muted">
              {" "}
              · {m.name} pasa a 127.0.0.1:{m.to}
            </span>
          ))}
        </span>
      ),
      step: steps.conn,
    },
    { label: "Reenvío", value: `${FORWARDING[p.forwarding].label}${signed(p.forwarding) && (!d || p.forwarding !== d.proxy?.forwarding) ? ` · ${p.forwarding === "modern" ? "secreto" : "token"} nuevo` : ""}`, step: steps.conn },
    { label: "Cuentas", value: p.online ? "Las verifica el proxy" : <span className="text-danger">Sin verificar</span>, step: steps.conn },
    ...(!d ? [{ label: "Memoria", value: <MemoryValue p={p} set={set} /> }] : []),
    ...(members.some((s) => s.state === "online") ? [{ label: "Reinicios", value: members.filter((s) => s.state === "online").map((s) => s.name).join(", ") }] : []),
  ];
  return rows;
}

/** Lo que hace falta para poder terminar. */
export function proxyReady(p: ProxyState, d?: Inspection | null) {
  const members = membersOf(p, d);
  const blocked = p.forwarding === "modern" && members.some((s) => !supportsModern(s));
  return (d ? true : memoryPlan(p).fits && !nameProblem(p.name)) && !blocked;
}
