import { Dropdown, Label, ToggleButton, ToggleButtonGroup, Tooltip, toast, type Key } from "@heroui/react";
import {
  IconArrowDown,
  IconArrowUpRight,
  IconClock,
  IconPlayerPause,
  IconPlayerPlay,
  IconCopy,
  IconDeviceFloppy,
  IconDots,
  IconDownload,
  IconEraser,
  IconList,
  IconMessage,
  IconSearch,
  IconSun,
  IconCloud,
  IconShieldCheck,
  IconShieldOff,
  IconTextWrap,
  IconUserMinus,
  IconUserShield,
  IconBrush,
  IconX,
  IconArrowsExchange,
} from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { AnimatedNumber, EASE, KeyHint, PlayerHead } from "../../ui";
import { Sparkline } from "../charts";
import { Hint, PowerButtons, StatusText } from "../common";
import { messageOf } from "../api";
import { navigate } from "../router";
import { MAX_LINES, ago, last, onlineTargets, useServer, type Level, type Line } from "../server";
import { getServer, type ServerInfo } from "../servers";
import { useCan } from "../team";

const LEVEL: Record<Level, { tag: string; cls: string }> = {
  info: { tag: "INFO", cls: "text-accent-text" },
  warn: { tag: "WARN", cls: "text-warning" },
  error: { tag: "ERROR", cls: "text-danger" },
  ok: { tag: "INFO", cls: "text-success" },
  chat: { tag: "CHAT", cls: "text-[#b48ef2]" },
  cmd: { tag: "", cls: "" },
};

const KNOWN = [
  "list",
  "say ",
  "tps",
  "mspt",
  "save-all",
  "save-off",
  "save-on",
  "time set day",
  "time set night",
  "weather clear",
  "weather rain",
  "whitelist on",
  "whitelist off",
  "whitelist add ",
  "whitelist remove ",
  "whitelist list",
  "kick ",
  "op ",
  "deop ",
  "gamemode survival ",
  "gamemode creative ",
  "gamerule ",
  "difficulty ",
  "tp ",
  "give ",
  "help",
  "stop",
];

/** Comandos que conoce el autocompletado según lo que corre en la consola. */
function knownFor(s: ServerInfo) {
  if (s.kind !== "proxy") return KNOWN;
  const to = s.net?.backends.map((b) => b.name) ?? [];
  const sends = to.flatMap((n) => [`send all ${n}`]);
  return s.sw === "Velocity"
    ? ["glist", "send ", ...sends, "server", "velocity version", "velocity plugins", "velocity reload", "kick ", "help", "shutdown"]
    : ["glist", "send ", ...sends, "server", "alert ", "bungee", "greload", "kick ", "help", "end"];
}

function highlight(text: string, q: string): ReactNode {
  if (!q) return text;
  const i = text.toLowerCase().indexOf(q.toLowerCase());
  if (i < 0) return text;
  return (
    <>
      {text.slice(0, i)}
      <mark className="rounded-[2px] bg-[#3987e5]/35 text-foreground">{text.slice(i, i + q.length)}</mark>
      {highlight(text.slice(i + q.length), q)}
    </>
  );
}

function LineRow({ l, q, times, wrap }: { l: Line; q: string; times: boolean; wrap: boolean }) {
  const base = `px-4 ${wrap ? "whitespace-pre-wrap break-all" : "truncate"}`;
  if (l.level === "cmd")
    return (
      <div className={`${base} my-0.5 border-l-2 border-accent bg-[#3987e5]/[0.07] py-0.5 pl-[14px]`}>
        {times && <span className="me-2 text-[#55554f]">{l.t}</span>}
        <span className="text-accent-text">&gt; </span>
        <span className="text-foreground">{highlight(l.msg, q)}</span>
      </div>
    );
  const chat = l.level === "chat" ? /^(<[^>]+>|\[Server\])(.*)$/.exec(l.msg) : null;
  return (
    <div className={`${base} ${l.level === "error" ? "bg-[#e5484d]/[0.06]" : ""}`}>
      {times && <span className="me-2 text-[#55554f]">{l.t}</span>}
      <span className={`me-2 inline-block w-[5ch] ${LEVEL[l.level].cls}`}>{LEVEL[l.level].tag}</span>
      {chat ? (
        <>
          <span className="text-[#cdb6f7]">{chat[1]}</span>
          <span className="text-[#d6d5d0]">{highlight(chat[2], q)}</span>
        </>
      ) : (
        <span className={l.level === "error" ? "text-[#f0a8aa]" : l.level === "warn" ? "text-[#f3d68c]" : "text-[#cfcfcf]"}>{highlight(l.msg, q)}</span>
      )}
    </div>
  );
}

function IconToggle({ on, onChange, label, children }: { on: boolean; onChange: (v: boolean) => void; label: string; children: ReactNode }) {
  return (
    <Tooltip delay={400}>
      <button
        aria-label={label}
        aria-pressed={on}
        onClick={() => onChange(!on)}
        className={`grid size-7 place-items-center rounded-md transition-colors [&_svg]:size-4 ${on ? "bg-[#1d1d1d] text-foreground" : "text-subtle hover:bg-[#161616] hover:text-muted"}`}
      >
        {children}
      </button>
      <Tooltip.Content>{label}</Tooltip.Content>
    </Tooltip>
  );
}

function IconAction({ label, onPress, children }: { label: string; onPress: () => void; children: ReactNode }) {
  return (
    <Tooltip delay={400}>
      <button aria-label={label} onClick={onPress} className="grid size-7 place-items-center rounded-md text-subtle transition-colors hover:bg-[#161616] hover:text-foreground [&_svg]:size-4">
        {children}
      </button>
      <Tooltip.Content>{label}</Tooltip.Content>
    </Tooltip>
  );
}

export function Terminal({ compact = false }: { compact?: boolean }) {
  const { state, lines, send, clearView, info } = useServer();
  const canCmd = useCan(info.id)("consola.cmd");
  const [filter, setFilter] = useState<Set<Key>>(new Set(["all"]));
  const [q, setQ] = useState("");
  const [times, setTimes] = useState(true);
  const [wrap, setWrap] = useState(false);
  const [atBottom, setAtBottom] = useState(true);
  const [unseen, setUnseen] = useState(0);
  const [input, setInput] = useState("");
  const [hist, setHist] = useState<string[]>(() => (info.kind === "proxy" ? ["glist"] : ["list", "say Reinicio en 5 minutos", "whitelist add Tavo_mx"]));
  const [hi, setHi] = useState(-1);
  const [sug, setSug] = useState(0);
  const logRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const prevLen = useRef(lines.length);
  // En pausa la vista se queda con lo que había; al reanudar entra todo lo nuevo de golpe.
  const [frozen, setFrozen] = useState<typeof lines | null>(null);
  const src = frozen ?? lines;
  const lastFrozen = frozen?.length ? frozen[frozen.length - 1].id : -1;
  const pending = frozen ? lines.filter((l) => l.id > lastFrozen).length : 0;
  const resume = () => {
    setFrozen(null);
    setAtBottom(true);
    setUnseen(0);
  };
  // Otra parte de la página deja un comando a medio escribir (p. ej. un mensaje privado).
  useEffect(() => {
    const on = (e: Event) => {
      setInput((e as CustomEvent<string>).detail);
      setHi(-1);
      requestAnimationFrame(() => {
        const el = inputRef.current;
        if (!el) return;
        el.focus();
        el.setSelectionRange(el.value.length, el.value.length);
      });
    };
    window.addEventListener("uc:prefill", on);
    return () => window.removeEventListener("uc:prefill", on);
  }, []);

  const sel = [...filter][0] as string;
  const visible = useMemo(
    () =>
      src.filter((l) => {
        if (sel === "warn" && l.level !== "warn") return false;
        if (sel === "error" && l.level !== "error") return false;
        if (sel === "chat" && l.level !== "chat") return false;
        return !q || l.msg.toLowerCase().includes(q.toLowerCase());
      }),
    [src, sel, q],
  );
  const counts = useMemo(() => ({ warn: src.filter((l) => l.level === "warn").length, error: src.filter((l) => l.level === "error").length }), [src]);

  useLayoutEffect(() => {
    const el = logRef.current;
    if (!el) return;
    const added = src.length - prevLen.current;
    prevLen.current = src.length;
    if (frozen) return;
    if (atBottom) el.scrollTop = el.scrollHeight;
    else if (added > 0) setUnseen((n) => n + added);
  }, [src, visible, atBottom, frozen]);

  const toBottom = () => {
    logRef.current?.scrollTo({ top: logRef.current.scrollHeight, behavior: "smooth" });
    setUnseen(0);
  };

  const suggestions = input && hi < 0 ? knownFor(info).filter((c) => c.startsWith(input.toLowerCase()) && c.trim() !== input.trim()).slice(0, 6) : [];
  useEffect(() => setSug(0), [input]);

  const submit = () => {
    const v = input.trim();
    if (!v) return;
    send(v);
    setHist((h) => [...h.filter((x) => x !== v), v].slice(-50));
    setInput("");
    setHi(-1);
    setFrozen(null);
    setAtBottom(true);
    setUnseen(0);
  };

  const pauseButton = (
    <button
      type="button"
      onClick={() => (frozen ? resume() : setFrozen(lines))}
      aria-pressed={!!frozen}
      className={`flex h-7 shrink-0 items-center gap-1.5 rounded-md px-2 text-xs transition-colors ${frozen ? "bg-[#f2b72c]/10 text-warning hover:bg-[#f2b72c]/15" : "text-muted hover:bg-[#161616] hover:text-foreground"}`}
    >
      {frozen ? <IconPlayerPlay className="size-3.5" /> : <IconPlayerPause className="size-3.5" />}
      {frozen ? (
        <>
          Reanudar{pending > 0 && <span className="num">· {pending} nuevas</span>}
        </>
      ) : (
        "Pausar"
      )}
    </button>
  );

  const online = state === "online";

  return (
    <section className={`flex min-h-0 flex-col overflow-hidden rounded-xl border border-line bg-[#0c0c0c] `}>
      <div className="flex h-12 shrink-0 items-center gap-2 border-b border-line px-3">
        <ToggleButtonGroup size="sm" selectionMode="single" disallowEmptySelection selectedKeys={filter} onSelectionChange={(k) => setFilter(new Set(k))} aria-label="Filtrar">
          <ToggleButton id="all">Todo</ToggleButton>
          <ToggleButton id="warn">
            <ToggleButtonGroup.Separator />
            Avisos <span className="num text-subtle">{counts.warn}</span>
          </ToggleButton>
          <ToggleButton id="error">
            <ToggleButtonGroup.Separator />
            Errores <span className="num text-subtle">{counts.error}</span>
          </ToggleButton>
          <ToggleButton id="chat">
            <ToggleButtonGroup.Separator />
            Chat
          </ToggleButton>
        </ToggleButtonGroup>
        {!compact && (<label className="ms-2 flex h-8 w-56 items-center gap-2 rounded-md border border-line-strong bg-[#0f0f0f] px-2.5 text-[13px] transition-[border-color,box-shadow] duration-150 focus-within:border-accent focus-within:shadow-[0_0_0_3px_rgb(57_135_229/0.18)]">
          <IconSearch className="size-3.5 shrink-0 text-subtle" />
          <input value={q} onChange={(e) => setQ(e.target.value)} placeholder="Buscar en la consola" className="min-w-0 flex-1 bg-transparent outline-none placeholder:text-[#6b6a66]" aria-label="Buscar en la consola" />
          <AnimatePresence>
            {q && (
              <motion.button initial={{ opacity: 0, scale: 0.8 }} animate={{ opacity: 1, scale: 1 }} exit={{ opacity: 0, scale: 0.8 }} transition={{ duration: 0.15 }} onClick={() => setQ("")} aria-label="Limpiar búsqueda" className="text-subtle hover:text-foreground">
                <IconX className="size-3.5" />
              </motion.button>
            )}
          </AnimatePresence>
        </label>)}
        {q && <span className="num text-xs text-subtle">{visible.length} coincidencias</span>}
        {compact ? (
          <>
          <span className="ms-auto">{pauseButton}</span>
          <a
            href="/consola"
            onClick={(e) => {
              e.preventDefault();
              navigate("/consola");
            }}
            className="ms-2 flex items-center gap-1 text-xs text-muted transition-colors hover:text-foreground"
          >
            Abrir consola <IconArrowUpRight className="size-3.5" />
          </a>
          </>
        ) : (
        <div className="ms-auto flex items-center gap-0.5">
          <span className="me-2">{pauseButton}</span>
          <Tooltip delay={400}>
            <span className={`num me-2 cursor-default text-xs ${lines.length >= MAX_LINES ? "text-muted" : "text-subtle"}`}>
              {lines.length}/{MAX_LINES}
            </span>
            <Tooltip.Content>Líneas en memoria. Las más viejas se descartan; el archivo completo queda en Registros.</Tooltip.Content>
          </Tooltip>
          <IconToggle on={times} onChange={setTimes} label="Hora">
            <IconClock />
          </IconToggle>
          <IconToggle on={wrap} onChange={setWrap} label="Ajustar líneas">
            <IconTextWrap />
          </IconToggle>
          <span className="mx-1.5 h-4 w-px bg-line-strong" />
          <IconAction
            label="Copiar"
            onPress={() => {
              navigator.clipboard?.writeText(visible.map((l) => `[${l.t}] ${l.msg}`).join("\n"));
              toast.success(`${visible.length} líneas copiadas`);
            }}
          >
            <IconCopy />
          </IconAction>
          <IconAction label="Descargar latest.log" onPress={() => toast("Descargando latest.log")}>
            <IconDownload />
          </IconAction>
          <IconAction label="Limpiar vista" onPress={clearView}>
            <IconEraser />
          </IconAction>
        </div>
        )}
      </div>

      <div className="relative min-h-0 flex-1">
        <div
          ref={logRef}
          onScroll={(e) => {
            const el = e.currentTarget;
            const b = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
            setAtBottom(b);
            if (b) setUnseen(0);
          }}
          className="absolute inset-0 overflow-y-auto py-3 font-mono text-[13px] leading-[1.7]"
          role="log"
          aria-live="polite"
        >
          {visible.map((l) => (
            <motion.div key={l.id} initial={{ opacity: 0, x: -4 }} animate={{ opacity: 1, x: 0 }} transition={{ duration: 0.18, ease: EASE }}>
              <LineRow l={l} q={q} times={times} wrap={wrap} />
            </motion.div>
          ))}
          {visible.length === 0 && <p className="py-16 text-center font-sans text-[13px] text-subtle">{src.length ? "Ninguna línea coincide." : "Vista limpia. Las líneas nuevas aparecerán aquí."}</p>}
        </div>
        <AnimatePresence>
          {!atBottom && (
            <motion.button
              initial={{ opacity: 0, y: 8, x: "-50%" }}
              animate={{ opacity: 1, y: 0, x: "-50%" }}
              exit={{ opacity: 0, y: 8, x: "-50%" }}
              transition={{ duration: 0.2, ease: EASE }}
              onClick={toBottom}
              className="absolute bottom-3 left-1/2 flex h-8 items-center gap-1.5 rounded-md border border-line-strong bg-[#171717] px-3 text-xs shadow-[0_8px_24px_-8px_rgb(0_0_0/0.9)] transition-colors hover:bg-[#1d1d1d]"
            >
              <IconArrowDown className="size-3.5" />
              {unseen ? (
                <>
                  <span className="num">{unseen}</span> líneas nuevas
                </>
              ) : (
                "Ir al final"
              )}
            </motion.button>
          )}
        </AnimatePresence>
      </div>

      {canCmd && (
      <div className="relative shrink-0 border-t border-line p-2">
        <AnimatePresence>
          {suggestions.length > 0 && (
            <motion.ul
              initial={{ opacity: 0, y: 4 }}
              animate={{ opacity: 1, y: 0 }}
              exit={{ opacity: 0, y: 4 }}
              transition={{ duration: 0.15, ease: EASE }}
              className="absolute bottom-full left-2 mb-1 w-72 overflow-hidden rounded-lg border border-line-strong bg-[#141414] p-1 font-mono text-[13px] shadow-[0_12px_32px_-12px_rgb(0_0_0/0.9)]"
              role="listbox"
            >
              {suggestions.map((s, i) => (
                <li
                  key={s}
                  role="option"
                  aria-selected={i === sug}
                  onMouseDown={(e) => {
                    e.preventDefault();
                    setInput(s);
                    inputRef.current?.focus();
                  }}
                  onMouseMove={() => setSug(i)}
                  className={`flex h-8 cursor-default items-center rounded-md px-2 ${i === sug ? "bg-[#1f1f1f] text-foreground" : "text-muted"}`}
                >
                  <span className="text-foreground">{s.slice(0, input.length)}</span>
                  <span className="text-subtle">{s.slice(input.length)}</span>
                  {i === sug && <span className="ms-auto font-sans"><KeyHint>Tab</KeyHint></span>}
                </li>
              ))}
            </motion.ul>
          )}
        </AnimatePresence>
        <label className="flex h-10 items-center gap-2 rounded-md border border-line-strong bg-[#0f0f0f] px-3 font-mono text-[13px] transition-[border-color,box-shadow] duration-150 focus-within:border-accent focus-within:shadow-[0_0_0_3px_rgb(57_135_229/0.18)] has-disabled:opacity-60">
          <span className="text-accent-text">&gt;</span>
          <input
            ref={inputRef}
            value={input}
            disabled={!online}
            onChange={(e) => {
              setInput(e.target.value);
              setHi(-1);
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                submit();
              } else if (e.key === "Tab" && suggestions.length) {
                e.preventDefault();
                setInput(suggestions[sug]);
              } else if (e.key === "ArrowUp") {
                e.preventDefault();
                if (suggestions.length) return setSug((i) => (i - 1 + suggestions.length) % suggestions.length);
                const n = hi < 0 ? hist.length - 1 : Math.max(0, hi - 1);
                if (hist[n] !== undefined) {
                  setHi(n);
                  setInput(hist[n]);
                }
              } else if (e.key === "ArrowDown") {
                e.preventDefault();
                if (suggestions.length) return setSug((i) => (i + 1) % suggestions.length);
                if (hi < 0) return;
                const n = hi + 1;
                if (n >= hist.length) {
                  setHi(-1);
                  setInput("");
                } else {
                  setHi(n);
                  setInput(hist[n]);
                }
              } else if (e.key === "Escape") setInput("");
            }}
            placeholder={online ? "Comando" : "El servidor no está en línea"}
            className="min-w-0 flex-1 bg-transparent text-foreground outline-none placeholder:text-[#6b6a66]"
            aria-label="Comando"
            autoComplete="off"
            spellCheck={false}
          />
          <span className="flex items-center gap-1 font-sans text-xs text-subtle">
            <KeyHint>↑</KeyHint> historial
          </span>
          <KeyHint>Enter</KeyHint>
        </label>
      </div>
      )}
    </section>
  );
}

function Health() {
  const { state, tps, mspt, ticks, hasMspt, info, players } = useServer();
  const on = state === "online";
  if (info.kind === "proxy") {
    const up = onlineTargets(info.net).length;
    const total = info.net?.backends.length ?? 0;
    return (
      <div className="grid grid-cols-2 gap-px overflow-hidden rounded-xl border border-line bg-line">
        <div className="bg-surface px-4 py-3">
          <p className="text-xs text-subtle">En la red</p>
          <p className="mt-0.5 text-xl font-semibold tracking-tight">{on ? <AnimatedNumber value={players.length} /> : "–"}</p>
        </div>
        <div className="bg-surface px-4 py-3">
          <p className="text-xs text-subtle">Servidores encendidos</p>
          <p className={`mt-0.5 text-xl font-semibold tracking-tight ${total && !up ? "text-danger" : ""}`}>
            {up}
            <span className="text-sm font-normal text-subtle"> / {total}</span>
          </p>
        </div>
      </div>
    );
  }
  const t = last(tps);
  const m = last(mspt);
  return (
    <div className="grid grid-cols-2 gap-px overflow-hidden rounded-xl border border-line bg-line">
      {[
        { k: "TPS", v: t, d: 1, data: tps, real: ticks === "ok", c: t < 18 ? "#f2b72c" : "#199e70" },
        { k: "MSPT", v: m, d: 1, data: mspt, real: hasMspt, c: m > 45 ? "#f2b72c" : "#3987e5" },
      ].map((x) => (
        <div key={x.k} className="bg-surface px-4 py-3">
          <p className="text-xs text-subtle">{x.k}</p>
          <p className={`mt-0.5 text-xl font-semibold tracking-tight ${on && !x.real ? "text-subtle" : ""}`}>{on && x.real ? <AnimatedNumber value={x.v} decimals={x.d} /> : "–"}</p>
          <div className="mt-2">
            <Sparkline data={x.data} color={x.real ? x.c : "#4a4a4a"} w={120} h={22} />
          </div>
        </div>
      ))}
    </div>
  );
}

function Players() {
  const { players, send, kick, info } = useServer();
  const px = info.kind === "proxy";
  // Las acciones sobre jugadores van como comandos de consola.
  const canCmd = useCan(info.id)("consola.cmd");
  const backendName = (n: string) => {
    const b = info.net?.backends.find((x) => x.name === n);
    return (b?.serverId && getServer(b.serverId)?.name) || n;
  };
  const entry = onlineTargets(info.net)[0];
  return (
    <section className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-xl border border-line bg-surface">
      <header className="flex h-11 shrink-0 items-center justify-between border-b border-line px-4">
        <h2 className="text-[13px] font-semibold">{px ? "En la red" : "En línea"}</h2>
        <span className="num text-xs text-subtle">
          <AnimatedNumber value={players.length} /> / {px ? info.net?.showMax : info.maxPlayers}
        </span>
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
              className="group flex h-10 items-center gap-2.5 rounded-md px-2 hover:bg-[#161616]"
            >
              <PlayerHead name={p.name} size={22} />
              <span className="min-w-0 flex-1 truncate text-[13px]">{p.name}</span>
              <span className="text-xs text-subtle group-hover:hidden">{px ? backendName(p.world) : ago(p.since).replace("hace ", "")}</span>
              {canCmd && (
              <Dropdown>
                <Dropdown.Trigger aria-label={`Acciones para ${p.name}`} className="hidden size-6 place-items-center rounded text-muted hover:bg-[#222] hover:text-foreground group-hover:grid aria-expanded:grid">
                  <IconDots className="size-4" />
                </Dropdown.Trigger>
                <Dropdown.Popover className="min-w-52">
                  {px ? (
                    <Dropdown.Menu
                      disabledKeys={!entry || entry === p.world ? ["entry"] : []}
                      onAction={(k) => {
                        if (k === "entry" && entry) {
                          send(`send ${p.name} ${entry}`);
                          toast.success(`${p.name} va a ${backendName(entry)}`);
                        }
                        if (k === "players") navigate("/jugadores");
                        if (k === "kick") {
                          send(`kick ${p.name}`);
                          toast(`${p.name} expulsado de la red`);
                        }
                      }}
                    >
                      <Dropdown.Item id="entry" textValue="Mandar a la entrada">
                        <IconArrowsExchange className="size-4 text-muted" />
                        <Label>Mandar a {entry ? backendName(entry) : "la entrada"}</Label>
                      </Dropdown.Item>
                      <Dropdown.Item id="players" textValue="Mover a otro servidor">
                        <IconArrowUpRight className="size-4 text-muted" />
                        <Label>Mover a otro servidor…</Label>
                      </Dropdown.Item>
                      <Dropdown.Item id="kick" textValue="Expulsar de la red" variant="danger">
                        <IconUserMinus className="size-4 text-danger" />
                        <Label>Expulsar de la red</Label>
                      </Dropdown.Item>
                    </Dropdown.Menu>
                  ) : (
                  <Dropdown.Menu
                    onAction={(k) => {
                      if (k === "msg") window.dispatchEvent(new CustomEvent("uc:prefill", { detail: `tell ${p.name} ` }));
                      if (k === "op") send(`op ${p.name}`);
                      if (k === "creative") send(`gamemode creative ${p.name}`);
                      if (k === "kick") {
                        kick(p.name);
                        toast(`${p.name} expulsado`);
                      }
                    }}
                  >
                    <Dropdown.Item id="msg" textValue="Mensaje privado">
                      <IconMessage className="size-4 text-muted" />
                      <Label>Mensaje privado</Label>
                    </Dropdown.Item>
                    <Dropdown.Item id="op" textValue="Hacer operador">
                      <IconUserShield className="size-4 text-muted" />
                      <Label>Hacer operador</Label>
                    </Dropdown.Item>
                    <Dropdown.Item id="creative" textValue="Modo creativo">
                      <IconBrush className="size-4 text-muted" />
                      <Label>Modo creativo</Label>
                    </Dropdown.Item>
                    <Dropdown.Item id="kick" textValue="Expulsar" variant="danger">
                      <IconUserMinus className="size-4 text-danger" />
                      <Label>Expulsar</Label>
                    </Dropdown.Item>
                  </Dropdown.Menu>
                  )}
                </Dropdown.Popover>
              </Dropdown>
              )}
            </motion.li>
          ))}
        </AnimatePresence>
        {players.length === 0 && <li className="py-10 text-center text-[13px] text-subtle">Nadie conectado</li>}
      </ul>
    </section>
  );
}

type QuickDef = { id: string; icon: typeof IconList; label: string; desc: string; cmd: string };
const QUICK: QuickDef[] = [
  { id: "save", cmd: "save-all", icon: IconDeviceFloppy, label: "Guardar", desc: "Guarda el mundo en disco ahora" },
  { id: "list", cmd: "list", icon: IconList, label: "Listar", desc: "Muestra en la consola quién está conectado" },
  { id: "day", cmd: "time set day", icon: IconSun, label: "Día", desc: "Pone la hora en el amanecer" },
  { id: "clear", cmd: "weather clear", icon: IconCloud, label: "Despejar", desc: "Quita la lluvia o la tormenta" },
  { id: "wl", cmd: "whitelist", icon: IconShieldCheck, label: "Whitelist", desc: "" },
  { id: "say", cmd: "say ", icon: IconMessage, label: "Avisar", desc: "Escribe un anuncio para todo el chat" },
];

function ProxyQuick() {
  const { state, send, info } = useServer();
  const entry = info.net?.try[0];
  const items: QuickDef[] = [
    { id: "glist", cmd: "glist", icon: IconList, label: "Listar", desc: "Quién está en cada servidor de la red" },
    { id: "reload", cmd: info.sw === "Velocity" ? "velocity reload" : "greload", icon: IconDeviceFloppy, label: "Recargar", desc: "Vuelve a leer la configuración sin reiniciar" },
    ...(entry ? [{ id: "all", cmd: `send all ${entry}`, icon: IconArrowsExchange, label: "Todos a entrada", desc: `Manda a todos a ${entry}` }] : []),
  ];
  return (
    <section className="rounded-xl border border-line bg-surface p-3">
      <h2 className="px-1 pb-2 text-[13px] font-semibold">Rápidos</h2>
      <div className="grid grid-cols-3 gap-1.5">
        {items.map((q, qi) => (
          <Hint
            key={q.id}
            align={qi % 3 === 2 ? "end" : "center"}
            content={
              <>
                <span className="block text-[12.5px] leading-snug text-foreground">{q.desc}</span>
                <span className="mt-1 block font-mono text-[11px] text-subtle">/{q.cmd}</span>
              </>
            }
          >
            <motion.button
              whileTap={{ scale: 0.96 }}
              disabled={state !== "online"}
              onClick={() => send(q.cmd)}
              className="relative flex h-14 w-full flex-col items-center justify-center gap-1 rounded-md border border-line bg-[#0f0f0f] text-xs text-muted transition-colors hover:border-line-strong hover:text-foreground disabled:pointer-events-none disabled:opacity-50"
            >
              <q.icon className="size-4" />
              <span>{q.label}</span>
            </motion.button>
          </Hint>
        ))}
      </div>
    </section>
  );
}

function Quick() {
  const { state, send, whitelist, setWhitelist, info } = useServer();
  const canCmd = useCan(info.id)("consola.cmd");
  if (!canCmd) return null;
  if (info.kind === "proxy") return <ProxyQuick />;
  return (
    <section className="rounded-xl border border-line bg-surface p-3">
      <h2 className="px-1 pb-2 text-[13px] font-semibold">Rápidos</h2>
      <div className="grid grid-cols-3 gap-1.5">
        {QUICK.map((q, qi) => {
          const isWl = q.id === "wl";
          const I = isWl && !whitelist ? IconShieldOff : q.icon;
          const cmd = isWl ? `whitelist ${whitelist ? "off" : "on"}` : q.cmd;
          const desc = isWl ? (whitelist ? "Whitelist activa: solo entran los de la lista. Clic para desactivarla" : "Whitelist apagada: entra cualquiera. Clic para activarla") : q.desc;
          const isSay = q.id === "say";
          return (
            <Hint
              key={q.id}
              align={qi % 3 === 2 ? "end" : "center"}
              content={
                <>
                  <span className="block text-[12.5px] leading-snug text-foreground">{desc}</span>
                  <span className="mt-1 block font-mono text-[11px] text-subtle">/{cmd}</span>
                </>
              }
            >
                <motion.button
                  whileTap={{ scale: 0.96 }}
                  disabled={isWl ? state === "starting" || state === "stopping" || state === "restarting" : state !== "online"}
                  aria-pressed={isWl ? whitelist : undefined}
                  onClick={() => {
                    if (isSay) {
                      window.dispatchEvent(new CustomEvent("uc:prefill", { detail: "say " }));
                      return;
                    }
                    if (isWl) {
                      const on = !whitelist;
                      setWhitelist(on)
                        .then(() => toast(on ? "Whitelist activada" : "Whitelist desactivada", { description: on ? "Solo entran los jugadores de la lista." : "Cualquiera puede entrar al servidor." }))
                        .catch((e) => toast.danger("No se cambió la whitelist", { description: messageOf(e) }));
                      return;
                    }
                    send(cmd);
                  }}
                  className={`relative flex h-14 w-full flex-col items-center justify-center gap-1 rounded-md border text-xs transition-colors disabled:pointer-events-none disabled:opacity-50 ${
                    isWl && whitelist ? "border-[#1d3a2e] bg-[#0d1a14] text-success hover:border-[#265040]" : "border-line bg-[#0f0f0f] text-muted hover:border-line-strong hover:text-foreground"
                  }`}
                >
                  <I className="size-4" />
                  <span>
                    {q.label}
                    {isWl && <span className={whitelist ? "" : "text-subtle"}> · {whitelist ? "on" : "off"}</span>}
                  </span>
                </motion.button>
            </Hint>
          );
        })}
      </div>
    </section>
  );
}

export function Consola() {
  const { state } = useServer();
  return (
    <div className="flex h-[calc(100dvh-3.5rem)] flex-col gap-4 px-6 pt-5 pb-6">
      <div className="flex items-center gap-3">
        <h1 className="text-xl font-semibold tracking-tight">Consola</h1>
        <StatusText state={state} className="text-[13px]" />
        <div className="ms-auto flex items-center gap-2">
          <PowerButtons />
        </div>
      </div>
      <div className="grid min-h-0 flex-1 gap-4 grid-cols-[minmax(0,3fr)_minmax(260px,1fr)]">
        <Terminal />
        <aside className="flex min-h-0 flex-col gap-4">
          <Health />
          <Players />
          <Quick />
        </aside>
      </div>
    </div>
  );
}
