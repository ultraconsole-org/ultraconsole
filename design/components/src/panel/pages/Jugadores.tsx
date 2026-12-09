import { Button, Input, Label, Modal, SearchField, TextField, toast } from "@heroui/react";
import { IconBan, IconCopy, IconHeart, IconMapPin, IconMessage, IconMeat, IconShieldCheck, IconUserMinus, IconUserPlus, IconUserShield } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { EASE, PlayerHead } from "../../ui";
import { Dot, Page, PageHeader, Toggle, UnderTabs, stagger } from "../common";
import { api, messageOf } from "../api";
import { useCan } from "../team";
import { ago, useServer } from "../server";

type Known = {
  name: string;
  uuid: string;
  op: boolean;
  white: boolean;
  banned?: { reason: string; by: string; at: string; expires?: number };
  first?: number;
  last?: number;
  playMin: number;
  health?: number;
  food?: number;
  pos?: number[];
  dim?: string;
  mode?: string;
};
type PlayersRes = { whitelist: boolean; enforce: boolean; players: Known[] };

const DIMS: Record<string, string> = { "minecraft:overworld": "Overworld", "minecraft:the_nether": "Nether", "minecraft:the_end": "End" };
const dimLabel = (d?: string) => (d ? (DIMS[d] ?? d.replace(/^minecraft:/, "")) : "");
const MODES: Record<string, string> = { survival: "Supervivencia", creative: "Creativo", adventure: "Aventura", spectator: "Espectador" };
const fmtDate = (ms?: number) => (ms ? new Date(ms).toLocaleDateString("es", { day: "numeric", month: "short", year: "numeric" }) : "—");
const hours = (min: number) => (min < 60 ? `${min} min` : `${Math.round(min / 60)} h`);
/** banned-players.json guarda "2026-12-07 09:00:00 -0500". */
const banDate = (s: string) => {
  const d = new Date(s.replace(" ", "T").replace(/ ([+-]\d{2})(\d{2})$/, "$1:$2"));
  return isNaN(d.getTime()) ? s : d.toLocaleDateString("es", { day: "numeric", month: "short", year: "numeric" });
};

/** Acción sobre un jugador: encendido va como comando; apagado el panel edita los archivos del servidor. */
async function act(serverId: string, name: string, body: { action: string; reason?: string; days?: number; text?: string }) {
  await api.post(`/api/servers/${encodeURIComponent(serverId)}/players/${encodeURIComponent(name)}`, body);
}

type Tab = "all" | "online" | "white" | "ops" | "banned";

function Row({ k, online, sel, onClick }: { k: Known; online?: { since: number }; sel: boolean; onClick: () => void }) {
  return (
    <motion.button
      layout="position"
      initial={{ opacity: 0 }}
      animate={{ opacity: 1 }}
      exit={{ opacity: 0 }}
      transition={{ duration: 0.18, ease: EASE }}
      onClick={onClick}
      className={`relative grid w-full grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)_90px_minmax(0,1fr)] items-center gap-4 border-b border-line px-4 py-2.5 text-left text-[13px] last:border-b-0 ${sel ? "" : "hover:bg-[#141414]"}`}
    >
      {sel && <motion.span layoutId="player-sel" className="absolute inset-0 bg-[#171717]" transition={{ duration: 0.2, ease: EASE }} />}
      <span className="relative flex min-w-0 items-center gap-3">
        <span className="relative">
          <PlayerHead name={k.name} size={28} />
        </span>
        <span className="truncate font-medium">{k.name}</span>
        {k.op && <IconUserShield className="size-3.5 shrink-0 text-accent-text" aria-label="Operador" />}
      </span>
      <span className="relative truncate text-muted">
        {online ? <span className="text-success">{dimLabel(k.dim) || "En línea"}</span> : k.banned ? <span className="text-danger">Baneado</span> : k.last ? ago(k.last) : "—"}
      </span>
      <span className="num relative text-right text-muted">{hours(k.playMin)}</span>
      <span className="relative truncate text-subtle">{fmtDate(k.first)}</span>
    </motion.button>
  );
}

type Patch = (name: string, p: Partial<Known>) => void;
type Msg = { id: number; text: string; at: number; state: "sending" | "sent" | "error" };
/** Mensajes privados de la sesión, por jugador. */
const THREADS = new Map<string, Msg[]>();
const hhmm = (t: number) => new Date(t).toLocaleTimeString("es", { hour: "2-digit", minute: "2-digit" });

function Detail({ k, online, patch, reload }: { k: Known; online?: { since: number }; patch: Patch; reload: () => void }) {
  const { info, state } = useServer();
  const can = useCan(info.id);
  const canMod = can("jugadores.mod");
  const canAdmin = can("jugadores.admin");
  const busyState = state === "starting" || state === "stopping" || state === "restarting";
  /** Cambia en pantalla al momento; si el panel no pudo aplicarlo, vuelve atrás y avisa. */
  const run = async (body: Parameters<typeof act>[2], optimistic: Partial<Known>, undo: Partial<Known>, ok: string, desc?: string) => {
    patch(k.name, optimistic);
    try {
      await act(info.id, k.name, body);
      toast.success(ok, desc ? { description: desc } : undefined);
      window.setTimeout(reload, 1500);
    } catch (e) {
      patch(k.name, undo);
      toast.danger("No se aplicó", { description: messageOf(e) });
    }
  };
  const [modal, setModal] = useState<null | "op" | "msg" | "kick" | "ban">(null);
  const close = (v: boolean) => !v && setModal(null);
  return (
    <motion.div key={k.name} initial={{ opacity: 0, x: 12 }} animate={{ opacity: 1, x: 0 }} exit={{ opacity: 0, x: -12 }} transition={{ duration: 0.25, ease: EASE }} className="flex flex-col">
      <div className="flex items-center gap-4 border-b border-line p-5">
        <PlayerHead name={k.name} size={56} />
        <div className="min-w-0">
          <p className="truncate text-lg font-semibold tracking-tight">{k.name}</p>
          <p className="mt-0.5 flex items-center gap-2 text-xs text-subtle">
            {online ? (
              <span className="text-success">En línea desde {ago(online.since)}</span>
            ) : k.last ? (
              <>Visto {ago(k.last)}</>
            ) : (
              <>Nunca entró</>
            )}
          </p>
        </div>
      </div>

      <AnimatePresence initial={false}>
        {k.banned && (
          <motion.div initial={{ opacity: 0, height: 0 }} animate={{ opacity: 1, height: "auto" }} exit={{ opacity: 0, height: 0 }} transition={{ duration: 0.22, ease: EASE }} className="overflow-hidden">
            <div className="m-4 rounded-lg border border-[#e5484d]/30 bg-[#e5484d]/[0.06] p-4 text-[13px]">
              <p className="flex items-center gap-2 font-medium text-danger">
                <IconBan className="size-4" /> Baneado{k.banned.expires ? ` hasta ${fmtDate(k.banned.expires)}` : ""}
              </p>
              <p className="mt-2 text-muted">{k.banned.reason}</p>
              <p className="mt-1 text-xs text-subtle">
                Por {k.banned.by} · {banDate(k.banned.at)}
              </p>
              <Button size="sm" variant="secondary" className={`mt-3 ${canMod ? "" : "hidden"}`} isDisabled={busyState} onPress={() => run({ action: "pardon" }, { banned: undefined }, { banned: k.banned }, `${k.name} desbaneado`, "Ya puede volver a entrar.")}>
                Quitar baneo
              </Button>
            </div>
          </motion.div>
        )}
      </AnimatePresence>
      {!k.banned && (k.health !== undefined || k.pos) && (
        <div className="grid grid-cols-3 gap-px border-b border-line bg-line">
          {[
            { i: IconHeart, l: "Vida", v: k.health !== undefined ? `${Math.round(k.health)} / 20` : "—", c: "text-danger" },
            { i: IconMeat, l: "Hambre", v: k.food !== undefined ? `${k.food} / 20` : "—", c: "text-warning" },
            { i: IconMapPin, l: dimLabel(k.dim) || "Posición", v: k.pos ? k.pos.join(" ") : "—", c: "text-accent-text" },
          ].map((x) => (
            <div key={x.l} className="bg-surface px-4 py-3">
              <p className="flex items-center gap-1.5 text-xs text-subtle">
                <x.i className={`size-3.5 ${x.c}`} /> {x.l}
              </p>
              <p className="num mt-1 truncate text-[13px]">{x.v}</p>
            </div>
          ))}
        </div>
      )}

      <dl className="grid grid-cols-[110px_1fr] gap-y-2.5 px-5 py-4 text-[13px]">
        <dt className="text-subtle">UUID</dt>
        <dd className="flex min-w-0 items-center gap-1.5">
          {k.uuid ? (
            <>
              <span className="truncate font-mono text-xs text-muted">{k.uuid}</span>
              <button aria-label="Copiar UUID" onClick={() => (navigator.clipboard?.writeText(k.uuid), toast.success("UUID copiado"))} className="text-subtle hover:text-foreground">
                <IconCopy className="size-3.5" />
              </button>
            </>
          ) : (
            <span className="text-subtle">Se asigna al entrar</span>
          )}
        </dd>
        <dt className="text-subtle">Primera vez</dt>
        <dd>{fmtDate(k.first)}</dd>
        <dt className="text-subtle">Tiempo jugado</dt>
        <dd className="num">{hours(k.playMin)}</dd>
        <dt className="text-subtle">Modo</dt>
        <dd>{k.mode ? MODES[k.mode] ?? k.mode : "—"}</dd>
      </dl>

      <div className="flex flex-col gap-3 border-t border-line px-5 py-4">
        <Toggle
          on={k.op}
          disabled={busyState || !canAdmin}
          onChange={(v) => {
            if (v) return setModal("op");
            void run({ action: "deop" }, { op: false }, { op: true }, `${k.name} ya no es operador`);
          }}
        >
          <span className="text-[13px]">Operador</span>
        </Toggle>
        <Toggle
          on={k.white}
          disabled={busyState || !canAdmin}
          onChange={(v) => void run({ action: v ? "white" : "unwhite" }, { white: v }, { white: !v }, v ? `${k.name} agregado a la whitelist` : `${k.name} quitado de la whitelist`)}
        >
          <span className="text-[13px]">En la whitelist</span>
        </Toggle>
      </div>

      <div className={`flex flex-wrap gap-2 border-t border-line px-5 py-4 ${canMod ? "" : "hidden"}`}>
        <Button size="sm" variant="secondary" isDisabled={!online} onPress={() => setModal("msg")}>
          <IconMessage /> Mensaje
        </Button>
        <Button size="sm" variant="secondary" isDisabled={!online} onPress={() => setModal("kick")}>
          <IconUserMinus /> Expulsar
        </Button>
        {!k.banned && (
          <Button size="sm" variant="danger-soft" isDisabled={busyState} onPress={() => setModal("ban")}>
            <IconBan /> Banear
          </Button>
        )}
      </div>

      <OpModal name={k.name} open={modal === "op"} onOpenChange={close} onConfirm={() => void run({ action: "op" }, { op: true }, { op: false }, `${k.name} ahora es operador`)} />
      <MessageModal name={k.name} online={!!online} open={modal === "msg"} onOpenChange={close} />
      <ReasonModal
        kind="kick"
        name={k.name}
        open={modal === "kick"}
        onOpenChange={close}
        onConfirm={(reason) => void run({ action: "kick", reason }, {}, {}, `${k.name} expulsado`, reason)}
      />
      <ReasonModal
        kind="ban"
        name={k.name}
        open={modal === "ban"}
        onOpenChange={close}
        onConfirm={(reason, days) => {
          const expires = days ? Date.now() + days * 86_400_000 : undefined;
          void run({ action: "ban", reason, days }, { banned: { reason, by: "UltraConsole", at: new Date().toISOString().slice(0, 19).replace("T", " "), expires } }, { banned: undefined }, `${k.name} baneado`, expires ? `Hasta ${fmtDate(expires)}` : "Permanente");
        }}
      />
    </motion.div>
  );
}

/** Dar OP exige escribir el nombre exacto del jugador. */
function OpModal({ name, open, onOpenChange, onConfirm }: { name: string; open: boolean; onOpenChange: (v: boolean) => void; onConfirm: () => void }) {
  const [typed, setTyped] = useState("");
  const match = typed === name;
  return (
    <Modal.Backdrop isOpen={open} onOpenChange={(v) => (onOpenChange(v), !v && setTyped(""))}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-[440px]">
          <Modal.Header>
            <Modal.Heading>Dar operador a {name}</Modal.Heading>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-4">
            <p className="text-[13px] leading-relaxed text-muted">
              Un operador puede usar cualquier comando: detener el servidor, cambiarse a creativo, darse objetos, banear a otros y dar operador a más gente.
            </p>
            <TextField value={typed} onChange={setTyped} autoFocus>
              <Label>
                Escribe <span className="font-mono text-foreground select-all">{name}</span> para confirmar
              </Label>
              <Input className="font-mono" autoComplete="off" spellCheck={false} />
            </TextField>
            <p className={`-mt-2 h-4 text-xs transition-opacity ${typed && !match ? "text-danger opacity-100" : "opacity-0"}`}>
              {typed && name.toLowerCase() === typed.toLowerCase() ? "Respeta mayúsculas y minúsculas." : "No coincide con el nombre."}
            </p>
          </Modal.Body>
          <Modal.Footer>
            <Button slot="close" variant="secondary">
              Cancelar
            </Button>
            <Button
              variant="danger"
              isDisabled={!match}
              onPress={() => {
                onConfirm();
                setTyped("");
                onOpenChange(false);
              }}
            >
              <IconUserShield /> Dar operador
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

function MessageModal({ name, online, open, onOpenChange }: { name: string; online: boolean; open: boolean; onOpenChange: (v: boolean) => void }) {
  const { info } = useServer();
  const [thread, setThread] = useState<Msg[]>(() => THREADS.get(name) ?? []);
  const [text, setText] = useState("");
  const listRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    THREADS.set(name, thread);
    listRef.current?.scrollTo({ top: listRef.current.scrollHeight, behavior: "smooth" });
  }, [thread, name]);

  const submit = () => {
    const t = text.trim();
    if (!t || !online) return;
    const id = Date.now();
    setThread((x) => [...x, { id, text: t, at: id, state: "sending" }]);
    setText("");
    act(info.id, name, { action: "msg", text: t })
      .then(() => setThread((x) => x.map((m) => (m.id === id ? { ...m, state: "sent" } : m))))
      .catch((e) => {
        setThread((x) => x.map((m) => (m.id === id ? { ...m, state: "error" } : m)));
        toast.danger("No se envió", { description: messageOf(e) });
      });
  };

  return (
    <Modal.Backdrop isOpen={open} onOpenChange={onOpenChange}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-[460px]">
          <Modal.CloseTrigger />
          <Modal.Header>
            <Modal.Heading className="flex items-center gap-2.5">
              <PlayerHead name={name} size={24} /> {name}
            </Modal.Heading>
            <p className="text-xs text-subtle">Mensaje privado. Solo lo ve {name}, en gris dentro del chat.</p>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-3">
            <div ref={listRef} className="flex max-h-56 min-h-24 flex-col gap-2 overflow-y-auto rounded-lg border border-line bg-[#0c0c0c] p-3">
              {thread.length === 0 ? (
                <p className="m-auto text-xs text-subtle">Sin mensajes en esta sesión</p>
              ) : (
                <AnimatePresence initial={false}>
                  {thread.map((m) => (
                    <motion.div key={m.id} initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.18, ease: EASE }} className="text-[13px]">
                      <p className="font-mono text-[12px] text-[#b9b9b9] italic">
                        <span className="text-subtle not-italic">Admin → {name}:</span> {m.text}
                      </p>
                      <p className="mt-0.5 text-[11px] text-subtle">
                        {hhmm(m.at)} · {m.state === "sending" ? "Enviando…" : m.state === "error" ? <span className="text-danger">No se envió</span> : <span className="text-success">Enviado</span>}
                      </p>
                    </motion.div>
                  ))}
                </AnimatePresence>
              )}
            </div>
            <div className="flex flex-wrap gap-1.5">
              {["Hola, ¿todo bien?", "Reinicio en 5 minutos", "Por favor no hagas spam"].map((q) => (
                <button key={q} type="button" onClick={() => setText(q)} className="h-7 rounded-md border border-line px-2.5 text-xs text-muted transition-colors hover:border-line-strong hover:text-foreground">
                  {q}
                </button>
              ))}
            </div>
            <form
              onSubmit={(e) => {
                e.preventDefault();
                submit();
              }}
              className="flex items-center gap-2"
            >
              <TextField value={text} onChange={setText} aria-label="Mensaje" className="flex-1" autoFocus isDisabled={!online}>
                <Input placeholder={online ? `Escribe a ${name}` : `${name} se desconectó`} maxLength={256} />
              </TextField>
              <Button type="submit" variant="primary" isDisabled={!text.trim() || !online}>
                Enviar
              </Button>
            </form>
          </Modal.Body>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

const DURATIONS: [string, string][] = [
  ["perm", "Permanente"],
  ["1d", "1 día"],
  ["7d", "7 días"],
  ["30d", "30 días"],
];
const daysOf = (d: string) => (d === "perm" ? 0 : Number(d.slice(0, -1)));

function ReasonModal({
  kind,
  name,
  open,
  onOpenChange,
  onConfirm,
}: {
  kind: "kick" | "ban";
  name: string;
  open: boolean;
  onOpenChange: (v: boolean) => void;
  onConfirm: (reason: string, days: number) => void;
}) {
  const ban = kind === "ban";
  const [reason, setReason] = useState("");
  const [dur, setDur] = useState("perm");
  const presets = ban ? ["Grief", "Hacks / cliente modificado", "Spam en el chat", "Insultos"] : ["AFK", "Reinicio de la conexión", "Advertencia"];
  return (
    <Modal.Backdrop isOpen={open} onOpenChange={(v) => (onOpenChange(v), !v && (setReason(""), setDur("perm")))}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-[440px]">
          <Modal.Header>
            <Modal.Heading>{ban ? `Banear a ${name}` : `Expulsar a ${name}`}</Modal.Heading>
            <p className="text-xs text-subtle">{ban ? "No podrá volver a entrar hasta que se quite el baneo." : "Se desconecta ahora; puede volver a entrar."}</p>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-4">
            <TextField value={reason} onChange={setReason} autoFocus>
              <Label>Motivo · lo verá {name}</Label>
              <Input placeholder={ban ? "Grief en la base de spawn" : "AFK"} maxLength={120} />
            </TextField>
            <div className="-mt-1.5 flex flex-wrap gap-1.5">
              {presets.map((p) => (
                <button key={p} type="button" onClick={() => setReason(p)} className="h-7 rounded-md border border-line px-2.5 text-xs text-muted transition-colors hover:border-line-strong hover:text-foreground">
                  {p}
                </button>
              ))}
            </div>
            {ban && (
              <div>
                <p className="mb-2 text-[13px] font-medium">Duración</p>
                <div className="inline-flex rounded-md border border-line bg-[#0f0f0f] p-0.5">
                  {DURATIONS.map(([id, l]) => (
                    <button key={id} type="button" onClick={() => setDur(id)} className={`relative h-7 rounded-[5px] px-3 text-[13px] transition-colors ${dur === id ? "text-foreground" : "text-subtle hover:text-muted"}`}>
                      {dur === id && <motion.span layoutId="ban-dur" className="absolute inset-0 rounded-[5px] bg-[#1f1f1f]" transition={{ duration: 0.2, ease: EASE }} />}
                      <span className="relative">{l}</span>
                    </button>
                  ))}
                </div>
              </div>
            )}
          </Modal.Body>
          <Modal.Footer>
            <Button slot="close" variant="secondary">
              Cancelar
            </Button>
            <Button
              variant={ban ? "danger" : "primary"}
              onPress={() => {
                onConfirm(reason.trim() || (ban ? "Baneado por un administrador" : "Expulsado por un administrador"), ban ? daysOf(dur) : 0);
                setReason("");
                setDur("perm");
                onOpenChange(false);
              }}
            >
              {ban ? "Banear" : "Expulsar"}
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

function AddModal({ open, onOpenChange, onAdd }: { open: boolean; onOpenChange: (v: boolean) => void; onAdd: (name: string) => void }) {
  const { info } = useServer();
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const ok = /^[A-Za-z0-9_]{3,16}$/.test(name);
  return (
    <Modal.Backdrop isOpen={open} onOpenChange={onOpenChange}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-[400px]">
          <Modal.Header>
            <Modal.Heading>Agregar a la whitelist</Modal.Heading>
          </Modal.Header>
          <Modal.Body>
            <TextField value={name} onChange={setName} isInvalid={!!name && !ok} autoFocus>
              <Label>Nombre de usuario</Label>
              <Input placeholder="Steve" className="font-mono" />
            </TextField>
          </Modal.Body>
          <Modal.Footer>
            <Button slot="close" variant="secondary">
              Cancelar
            </Button>
            <Button
              variant="primary"
              isDisabled={!ok}
              isPending={busy}
              onPress={async () => {
                setBusy(true);
                try {
                  await act(info.id, name, { action: "white" });
                  onAdd(name);
                  toast.success(`${name} agregado a la whitelist`);
                  setName("");
                  onOpenChange(false);
                } catch (e) {
                  toast.danger("No se agregó", { description: messageOf(e) });
                } finally {
                  setBusy(false);
                }
              }}
            >
              {busy ? "Agregando" : "Agregar"}
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

export function Jugadores() {
  const { players, whitelist, setWhitelist, info, state } = useServer();
  const canAdmin = useCan(info.id)("jugadores.admin");
  const [known, setKnown] = useState<Known[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [loadErr, setLoadErr] = useState<string | null>(null);
  const load = useCallback(async () => {
    try {
      const r = await api.get<PlayersRes>(`/api/servers/${encodeURIComponent(info.id)}/players`);
      setKnown(r.players ?? []);
      setLoadErr(null);
    } catch (e) {
      setLoadErr(messageOf(e));
    } finally {
      setLoaded(true);
    }
  }, [info.id]);
  const namesKey = players.map((p) => p.name).join(",");
  useEffect(() => {
    void load();
    const t = window.setInterval(load, 15_000);
    return () => clearInterval(t);
  }, [load, namesKey]);
  const patch: Patch = (name, p) => setKnown((ks) => ks.map((k) => (k.name === name ? { ...k, ...p } : k)));
  const [tab, setTab] = useState<Tab>("online");
  const [q, setQ] = useState("");
  const [sel, setSel] = useState("");
  const [add, setAdd] = useState(false);
  const onl = useMemo(() => new Map(players.map((p) => [p.name.toLowerCase(), p])), [players]);
  // Los conectados que todavía no aparecen en los archivos del servidor.
  const all = useMemo(() => {
    const out = [...known];
    for (const p of players) if (!out.some((k) => k.name.toLowerCase() === p.name.toLowerCase())) out.push({ name: p.name, uuid: "", op: false, white: false, playMin: 0 });
    return out;
  }, [known, players]);
  const isOn = (k: Known) => onl.has(k.name.toLowerCase());

  const list = all
    .filter((k) => {
      if (tab === "online" && !isOn(k)) return false;
      if (tab === "white" && !k.white) return false;
      if (tab === "ops" && !k.op) return false;
      if (tab === "banned" && !k.banned) return false;
      return k.name.toLowerCase().includes(q.toLowerCase());
    })
    .sort((a, b) => Number(isOn(b)) - Number(isOn(a)) || (b.last ?? 0) - (a.last ?? 0));
  const cur = all.find((k) => k.name === sel) ?? list[0];
  const known_ = all;

  return (
    <Page>
      <PageHeader
        title="Jugadores"
        meta={
          <>
            <span>
              <span className="num text-foreground">{players.length}</span> / {info.maxPlayers} en línea
            </span>
            <Dot />
            <span>
              <span className="num text-foreground">{known_.length}</span> registrados
            </span>
            <Dot />
            <span className="flex items-center gap-2">
              <Toggle
                label="Whitelist"
                on={whitelist}
                disabled={!canAdmin || state === "starting" || state === "stopping" || state === "restarting"}
                onChange={(on) =>
                  setWhitelist(on)
                    .then(() => toast(on ? "Whitelist activada" : "Whitelist desactivada", { description: on ? "Solo entran los jugadores de la lista." : "Cualquiera puede entrar al servidor." }))
                    .catch((e) => toast.danger("No se cambió la whitelist", { description: messageOf(e) }))
                }
              />
              {whitelist ? (
                <span className="flex items-center gap-1.5">
                  <IconShieldCheck className="size-3.5 text-success" /> Whitelist activa
                </span>
              ) : (
                <span className="text-warning">Whitelist apagada</span>
              )}
            </span>
          </>
        }
      >
        {canAdmin && (
          <Button size="sm" variant="primary" onPress={() => setAdd(true)}>
            <IconUserPlus /> Agregar a whitelist
          </Button>
        )}
      </PageHeader>

      <motion.div variants={stagger.item} className="flex items-end justify-between gap-4">
        <UnderTabs
          id="players"
          value={tab}
          onChange={setTab}
          tabs={[
            { id: "online", label: "En línea", count: players.length },
            { id: "all", label: "Todos", count: known_.length },
            { id: "white", label: "Whitelist", count: known_.filter((k) => k.white).length },
            { id: "ops", label: "Operadores", count: known_.filter((k) => k.op).length },
            { id: "banned", label: "Baneados", count: known_.filter((k) => k.banned).length },
          ]}
        />
        <SearchField value={q} onChange={setQ} aria-label="Buscar jugador" className="mb-1.5">
          <SearchField.Group>
            <SearchField.SearchIcon />
            <SearchField.Input className="w-[220px]" placeholder="Buscar jugador" />
            <SearchField.ClearButton />
          </SearchField.Group>
        </SearchField>
      </motion.div>

      <motion.div variants={stagger.item} className="grid items-start gap-5 xl:grid-cols-[minmax(0,1fr)_380px]">
        <div className="overflow-hidden rounded-xl border border-line bg-surface">
          <div className="grid grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)_90px_minmax(0,1fr)] gap-4 border-b border-line px-4 py-2.5 text-xs text-subtle">
            <span>Jugador</span>
            <span>Mundo o última vez</span>
            <span className="text-right">Jugado</span>
            <span>Primera vez</span>
          </div>
          <div className="max-h-[min(640px,calc(100dvh-300px))] overflow-y-auto overscroll-contain">
            <AnimatePresence initial={false} mode="popLayout">
              {list.map((k) => (
                <Row key={k.name} k={k} online={onl.get(k.name.toLowerCase())} sel={k.name === cur?.name} onClick={() => setSel(k.name)} />
              ))}
            </AnimatePresence>
          </div>
          {list.length === 0 && (
            <p className="py-14 text-center text-[13px] text-subtle">
              {!loaded ? "Cargando…" : loadErr ? <span className="text-danger">{loadErr}</span> : q ? `Nadie coincide con “${q}”.` : known_.length ? "No hay jugadores aquí." : "Nadie ha entrado a este servidor todavía."}
            </p>
          )}
        </div>
        {cur && (
          <div className="sticky top-20 overflow-hidden rounded-xl border border-line bg-surface">
            <AnimatePresence mode="wait" initial={false}>
              <Detail key={cur.name} k={cur} online={onl.get(cur.name.toLowerCase())} patch={patch} reload={load} />
            </AnimatePresence>
          </div>
        )}
      </motion.div>
      <AddModal
        open={add}
        onOpenChange={setAdd}
        onAdd={(name) =>
          setKnown((ks) => {
            const ex = ks.find((k) => k.name.toLowerCase() === name.toLowerCase());
            if (ex) return ks.map((k) => (k === ex ? { ...k, white: true } : k));
            return [...ks, { name, uuid: "", op: false, white: true, playMin: 0 }];
          })
        }
      />
    </Page>
  );
}
