import { AlertDialog, Button, Dropdown, Input, Label, Spinner, TextField, toast } from "@heroui/react";
import { IconArrowsExchange, IconBan, IconDots, IconDoorExit, IconSearch } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useEffect, useRef, useState } from "react";
import { api } from "../api";
import { EASE, PlayerHead } from "../../ui";
import { Dot, Page, PageHeader, Panel, UnderTabs, stagger } from "../common";
import { ago, onlineTargets, useServer, type Player } from "../server";
import { getServer, useServers } from "../servers";
import { useCan } from "../team";

type Known = { name: string; op: boolean; playMin: number; last?: number };

/** Quienes han jugado en los servidores de la red, sumados por nombre. */
function useNetworkPlayers(id: string) {
  const [data, setData] = useState<{ list: Known[]; banPlugin: boolean; loaded: boolean; error?: string }>({ list: [], banPlugin: false, loaded: false });
  useEffect(() => {
    let live = true;
    const load = () =>
      api
        .get<{ players: Known[]; banPlugin?: boolean }>(`/api/servers/${encodeURIComponent(id)}/players`)
        .then((r) => live && setData({ list: r.players, banPlugin: !!r.banPlugin, loaded: true }))
        .catch((e) => live && setData((d) => ({ ...d, loaded: true, error: e instanceof Error ? e.message : "No se pudo leer" })));
    void load();
    const t = window.setInterval(load, 60_000);
    return () => {
      live = false;
      clearInterval(t);
    };
  }, [id]);
  return data;
}

/** Nombre visible de un servidor de la red. */
function useLabel() {
  const { info } = useServer();
  return (name: string) => {
    const b = info.net?.backends.find((x) => x.name === name);
    return (b?.serverId && getServer(b.serverId)?.name) || name;
  };
}

function MoveMenu({ who, from, onMove, children, label }: { who: string; from?: string; onMove: (to: string) => void; children: React.ReactNode; label: string }) {
  const { info } = useServer();
  const name = useLabel();
  const up = onlineTargets(info.net);
  const options = (info.net?.backends ?? []).map((b) => b.name);
  return (
    <Dropdown>
      <Dropdown.Trigger aria-label={label} className="flex h-8 items-center gap-1.5 rounded-md px-2.5 text-[13px] text-muted transition-colors hover:bg-[#161616] hover:text-foreground">
        {children}
      </Dropdown.Trigger>
      <Dropdown.Popover placement="bottom end" className="min-w-52">
        <Dropdown.Menu aria-label={`Mover a ${who}`} disabledKeys={options.filter((o) => o === from || !up.includes(o))} onAction={(k) => onMove(String(k))}>
          {options.map((o) => (
            <Dropdown.Item key={o} id={o} textValue={name(o)}>
              <Label>{name(o)}</Label>
              <span className="ms-auto text-xs text-subtle">{o === from ? "aquí" : up.includes(o) ? "" : "apagado"}</span>
            </Dropdown.Item>
          ))}
        </Dropdown.Menu>
      </Dropdown.Popover>
    </Dropdown>
  );
}

function KickDialog({ p, ban, onClose }: { p: Player | null; ban: boolean; onClose: () => void }) {
  const { send, info } = useServer();
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const last = useRef(p);
  if (p) last.current = p;
  const x = last.current;
  const go = () => {
    if (!x) return;
    setBusy(true);
    setTimeout(() => {
      send(`${ban ? "ban" : "kick"} ${x.name}${reason ? ` ${reason}` : ""}`);
      toast(ban ? `${x.name} baneado de la red` : `${x.name} expulsado de la red`, { description: reason || undefined });
      setBusy(false);
      setReason("");
      onClose();
    }, 500);
  };
  return (
    <AlertDialog.Backdrop isOpen={!!p} onOpenChange={(v) => !v && !busy && onClose()}>
      <AlertDialog.Container>
        <AlertDialog.Dialog className="sm:max-w-[440px]">
          <AlertDialog.Header>
            <AlertDialog.Icon status={ban ? "danger" : "warning"} />
            <AlertDialog.Heading>
              ¿{ban ? "Banear" : "Expulsar"} a {x?.name}?
            </AlertDialog.Heading>
          </AlertDialog.Header>
          <AlertDialog.Body className="flex flex-col gap-3">
            <p className="text-sm text-muted">{ban ? `No podrá entrar a ningún servidor de ${info.name} hasta que se le quite el baneo.` : "Sale de toda la red. Puede volver a entrar."}</p>
            <TextField value={reason} onChange={setReason} isDisabled={busy}>
              <Label>Motivo</Label>
              <Input placeholder="Opcional, lo verá en pantalla" />
            </TextField>
          </AlertDialog.Body>
          <AlertDialog.Footer>
            <Button variant="secondary" isDisabled={busy} onPress={onClose}>
              Cancelar
            </Button>
            <Button variant="danger" isPending={busy} onPress={go}>
              {({ isPending }) => (
                <>
                  {isPending && <Spinner color="current" size="sm" />}
                  {ban ? "Banear" : "Expulsar"}
                </>
              )}
            </Button>
          </AlertDialog.Footer>
        </AlertDialog.Dialog>
      </AlertDialog.Container>
    </AlertDialog.Backdrop>
  );
}

export function ProxyJugadores() {
  const { info, players, send, state } = useServer();
  // Mover, expulsar y banear van como comandos del proxy.
  const canCmd = useCan(info.id)("consola.cmd");
  useServers();
  const net = useNetworkPlayers(info.id);
  const name = useLabel();
  const [tab, setTab] = useState<"online" | "known">("online");
  const [q, setQ] = useState("");
  const [kicking, setKicking] = useState<{ p: Player; ban: boolean } | null>(null);
  const canBan = net.banPlugin;
  const online = players.filter((p) => p.name.toLowerCase().includes(q.toLowerCase()));
  const known = net.list.filter((k) => k.name.toLowerCase().includes(q.toLowerCase()));
  const move = (who: string, to: string) => {
    send(`send ${who} ${to}`);
    toast.success(who === "all" ? `Todos van a ${name(to)}` : `${who} va a ${name(to)}`);
  };

  return (
    <Page>
      <PageHeader
        title="Jugadores"
        meta={
          <>
            <span>
              <span className="num text-foreground">{players.length}</span> / {info.net?.showMax} en la red
            </span>
            <Dot />
            <span>
              <span className="num text-foreground">{net.list.length}</span> han jugado en algún servidor
            </span>
          </>
        }
      >
        {players.length > 0 && (
          <MoveMenu who="todos" onMove={(to) => move("all", to)} label="Mandar a todos a otro servidor">
            <IconArrowsExchange className="size-4" /> Mandar a todos a…
          </MoveMenu>
        )}
      </PageHeader>

      <motion.div variants={stagger.item} className="flex items-end justify-between gap-4">
        <UnderTabs
          id="px-players"
          value={tab}
          onChange={setTab}
          tabs={[
            { id: "online", label: "En la red", count: players.length },
            { id: "known", label: "Han jugado", count: net.list.length },
          ]}
        />
        <TextField aria-label="Buscar jugador" value={q} onChange={setQ} className="mb-1.5 w-64">
          <div className="relative">
            <IconSearch className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-subtle" />
            <Input placeholder="Buscar jugador" className="pl-8" />
          </div>
        </TextField>
      </motion.div>

      <motion.div variants={stagger.item}>
        <Panel bodyClass="p-0">
          {tab === "online" ? (
            <>
              <div className="grid grid-cols-[minmax(0,1fr)_160px_140px_220px] gap-4 border-b border-line px-5 py-2.5 text-xs text-subtle">
                <span>Jugador</span>
                <span>Servidor</span>
                <span>En la red</span>
                <span />
              </div>
              <ul className="max-h-[min(640px,calc(100dvh-300px))] overflow-y-auto overscroll-contain">
                <AnimatePresence initial={false}>
                  {online.map((p) => (
                    <motion.li key={p.name} layout="position" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0, height: 0 }} transition={{ duration: 0.22, ease: EASE }} className="grid grid-cols-[minmax(0,1fr)_160px_140px_220px] items-center gap-4 border-b border-line px-5 py-2 last:border-b-0">
                      <span className="flex min-w-0 items-center gap-2.5">
                        <PlayerHead name={p.name} size={24} />
                        <span className="truncate text-[13.5px]">{p.name}</span>
                      </span>
                      <span className="relative inline-grid overflow-hidden text-[13px] text-muted">
                        <AnimatePresence mode="popLayout" initial={false}>
                          <motion.span key={p.world} initial={{ y: 10, opacity: 0 }} animate={{ y: 0, opacity: 1 }} exit={{ y: -10, opacity: 0 }} transition={{ duration: 0.22, ease: EASE }} className="truncate">
                            {name(p.world)}
                          </motion.span>
                        </AnimatePresence>
                      </span>
                      <span className="text-[13px] text-subtle">{ago(p.since)}</span>
                      <span className={`flex items-center justify-end gap-1 ${canCmd ? "" : "invisible"}`}>
                        <MoveMenu who={p.name} from={p.world} onMove={(to) => move(p.name, to)} label={`Mover a ${p.name}`}>
                          <IconArrowsExchange className="size-4" /> Mover
                        </MoveMenu>
                        <Dropdown>
                          <Dropdown.Trigger aria-label={`Más acciones de ${p.name}`} className="grid size-8 place-items-center rounded-md text-muted transition-colors hover:bg-[#161616] hover:text-foreground">
                            <IconDots className="size-4" />
                          </Dropdown.Trigger>
                          <Dropdown.Popover placement="bottom end" className="min-w-48">
                            <Dropdown.Menu onAction={(k) => setKicking({ p, ban: k === "ban" })}>
                              <Dropdown.Item id="kick" textValue="Expulsar de la red" variant="danger">
                                <IconDoorExit className="size-4 text-danger" />
                                <Label>Expulsar de la red</Label>
                              </Dropdown.Item>
                              {canBan ? (
                                <Dropdown.Item id="ban" textValue="Banear de la red" variant="danger">
                                  <IconBan className="size-4 text-danger" />
                                  <Label>Banear de la red</Label>
                                </Dropdown.Item>
                              ) : null}
                            </Dropdown.Menu>
                          </Dropdown.Popover>
                        </Dropdown>
                      </span>
                    </motion.li>
                  ))}
                </AnimatePresence>
              </ul>
              {online.length === 0 && <p className="py-12 text-center text-[13px] text-subtle">{q ? `Nadie coincide con “${q}”.` : state === "online" ? "Nadie conectado." : `${info.name} está detenido.`}</p>}
            </>
          ) : (
            <>
              <div className="grid grid-cols-[minmax(0,1fr)_160px_140px] gap-4 border-b border-line px-5 py-2.5 text-xs text-subtle">
                <span>Jugador</span>
                <span>Jugado en la red</span>
                <span>Ahora</span>
              </div>
              <ul className="max-h-[min(640px,calc(100dvh-300px))] overflow-y-auto overscroll-contain">
                {known.map((k) => {
                  const on = players.find((p) => p.name === k.name);
                  return (
                    <li key={k.name} className="grid grid-cols-[minmax(0,1fr)_160px_140px] items-center gap-4 border-b border-line px-5 py-2 last:border-b-0">
                      <span className="flex min-w-0 items-center gap-2.5">
                        <PlayerHead name={k.name} size={24} />
                        <span className="truncate text-[13.5px]">{k.name}</span>
                        {k.op && <span className="text-xs text-subtle">operador</span>}
                      </span>
                      <span className="num text-[13px] text-muted">{k.playMin >= 60 ? `${Math.round(k.playMin / 60)} h` : `${k.playMin} min`}</span>
                      <span className={`text-[13px] ${on ? "text-success" : "text-subtle"}`}>{on ? name(on.world) : "Fuera"}</span>
                    </li>
                  );
                })}
              </ul>
              {known.length === 0 && <p className="py-12 text-center text-[13px] text-subtle">{q ? `Nadie coincide con “${q}”.` : !net.loaded ? "Leyendo jugadores…" : net.error ? net.error : "Nadie ha jugado en los servidores de esta red todavía."}</p>}
            </>
          )}
        </Panel>
      </motion.div>

      <KickDialog p={kicking?.p ?? null} ban={!!kicking?.ban} onClose={() => setKicking(null)} />
    </Page>
  );
}
