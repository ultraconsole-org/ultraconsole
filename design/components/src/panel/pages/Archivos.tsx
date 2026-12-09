import { AlertDialog, Button, Input, Label, Spinner, TextField, Tooltip, toast } from "@heroui/react";
import { sizeOf } from "../zip";
import {
  IconArrowBackUp,
  IconArrowDown,
  IconArrowUp,
  IconCheck,
  IconClipboard,
  IconCopyPlus,
  IconMinus,
  IconScissors,
  IconSend,
  IconChevronRight,
  IconCopy,
  IconCursorText,
  IconDeviceFloppy,
  IconDots,
  IconDownload,
  IconExternalLink,
  IconFile,
  IconFileCode,
  IconFilePlus,
  IconFileZip,
  IconFolder,
  IconFolderPlus,
  IconHistory,
  IconLink,
  IconPencil,
  IconPlayerPause,
  IconPlayerPlay,
  IconPuzzle,
  IconRefresh,
  IconTrash,
  IconUpload,
  IconX,
} from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { EASE } from "../../ui";
import { ApiError, api, messageOf } from "../api";
import { stagger } from "../common";
import { navigate } from "../router";
import { useCan } from "../team";
import { ago, useServer } from "../server";
import { HistoryView, type Version, type Who } from "./History";
import { TransferModal } from "./Transferir";

/* ---------- Tipos de la API ---------- */

type Entry = { name: string; dir: boolean; size: number; mod: number; items?: number; link?: boolean; text?: boolean };
type Listing = { path: string; entries: Entry[]; pending: string[]; online: boolean };
type Effect = { level: "restart" | "applied" | "warn" | "info"; module?: string; to?: string; text: string; cmd?: string };
type FileText = { path: string; text?: string; hash: string; size: number; mod: number; binary?: boolean; tooBig?: boolean; notes?: Effect[] };
type ApiVersion = { id: string; who: Who; author: string; msg: string; at: number; text: string };

/* ---------- Atajos ----------
   Se muestran donde vive la acción: en el tooltip del botón y alineados a la derecha en los menús, con <kbd>.
   Cada botón lleva aria-keyshortcuts para los lectores de pantalla. Se eligieron combinaciones que los
   navegadores dejan usar a la página (Ctrl+W, Ctrl+T o Ctrl+N no se pueden). */

const MAC = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform);
type Shortcut = { show: string[]; aria: string; test: (e: KeyboardEvent | React.KeyboardEvent) => boolean };
const mod = (e: KeyboardEvent | React.KeyboardEvent) => (MAC ? e.metaKey : e.ctrlKey);
const SC = {
  save: { show: MAC ? ["⌘", "S"] : ["Ctrl", "S"], aria: MAC ? "Meta+S" : "Control+S", test: (e) => mod(e) && !e.altKey && !e.shiftKey && e.code === "KeyS" },
  history: { show: MAC ? ["⌘", "⇧", "H"] : ["Ctrl", "Shift", "H"], aria: MAC ? "Meta+Shift+H" : "Control+Shift+H", test: (e) => mod(e) && e.shiftKey && !e.altKey && e.code === "KeyH" },
  discard: { show: MAC ? ["⌘", "⌥", "Z"] : ["Ctrl", "Alt", "Z"], aria: MAC ? "Meta+Alt+Z" : "Control+Alt+Z", test: (e) => mod(e) && e.altKey && !e.shiftKey && e.code === "KeyZ" },
  close: { show: ["Esc"], aria: "Escape", test: (e) => e.key === "Escape" },
  open: { show: ["Enter"], aria: "Enter", test: (e) => e.key === "Enter" },
  rename: { show: ["F2"], aria: "F2", test: (e) => e.key === "F2" },
  del: { show: MAC ? ["⌘", "⌫"] : ["Supr"], aria: MAC ? "Meta+Backspace" : "Delete", test: (e) => (MAC ? e.metaKey && e.key === "Backspace" : e.key === "Delete") },
  up: { show: ["Alt", "↑"], aria: "Alt+ArrowUp", test: (e) => e.altKey && e.key === "ArrowUp" },
  upload: { show: MAC ? ["⌘", "U"] : ["Ctrl", "U"], aria: MAC ? "Meta+U" : "Control+U", test: (e) => mod(e) && !e.shiftKey && !e.altKey && e.code === "KeyU" },
  copy: { show: MAC ? ["⌘", "C"] : ["Ctrl", "C"], aria: MAC ? "Meta+C" : "Control+C", test: (e) => mod(e) && !e.shiftKey && !e.altKey && e.code === "KeyC" },
  cut: { show: MAC ? ["⌘", "X"] : ["Ctrl", "X"], aria: MAC ? "Meta+X" : "Control+X", test: (e) => mod(e) && !e.shiftKey && !e.altKey && e.code === "KeyX" },
  paste: { show: MAC ? ["⌘", "V"] : ["Ctrl", "V"], aria: MAC ? "Meta+V" : "Control+V", test: (e) => mod(e) && !e.shiftKey && !e.altKey && e.code === "KeyV" },
  dup: { show: MAC ? ["⌘", "D"] : ["Ctrl", "D"], aria: MAC ? "Meta+D" : "Control+D", test: (e) => mod(e) && !e.shiftKey && !e.altKey && e.code === "KeyD" },
  all: { show: MAC ? ["⌘", "A"] : ["Ctrl", "A"], aria: MAC ? "Meta+A" : "Control+A", test: (e) => mod(e) && !e.shiftKey && !e.altKey && e.code === "KeyA" },
} satisfies Record<string, Shortcut>;

function Keys({ sc }: { sc: Shortcut }) {
  return (
    <span className="flex items-center gap-0.5">
      {sc.show.map((k) => (
        <kbd key={k} className="rounded border border-line-strong px-1 py-px font-mono text-[10.5px] leading-none font-medium text-subtle">
          {k}
        </kbd>
      ))}
    </span>
  );
}

/** Tooltip con el nombre de la acción y su atajo. */
function Hint({ label, sc, children }: { label: string; sc?: Shortcut; children: ReactNode }) {
  return (
    <Tooltip delay={400}>
      {children}
      <Tooltip.Content className="flex items-center gap-2 text-xs">
        {label}
        {sc && <Keys sc={sc} />}
      </Tooltip.Content>
    </Tooltip>
  );
}

const typing = (e: KeyboardEvent) => {
  const t = e.target as HTMLElement | null;
  return !!t && (t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.isContentEditable);
};

/* ---------- Formato ---------- */

function size(b: number) {
  if (b >= 1 << 30) return `${(b / (1 << 30)).toFixed(1)} GB`;
  if (b >= 1 << 20) return `${(b / (1 << 20)).toFixed(1)} MB`;
  if (b >= 1024) return `${Math.round(b / 1024)} KB`;
  return `${b} B`;
}
function when(ts: number) {
  const d = new Date(ts);
  if (Date.now() - ts < 24 * 3600_000) return ago(ts);
  const same = d.getFullYear() === new Date().getFullYear();
  return d.toLocaleString("es-MX", { day: "2-digit", month: "short", ...(same ? {} : { year: "2-digit" }), hour: "2-digit", minute: "2-digit" });
}
const full = (ts: number) => new Date(ts).toLocaleString("es-MX", { dateStyle: "full", timeStyle: "medium" });
const join = (dir: string, name: string) => (dir ? `${dir}/${name}` : name);
const parent = (p: string) => (p.includes("/") ? p.slice(0, p.lastIndexOf("/")) : "");
const baseName = (p: string) => p.slice(p.lastIndexOf("/") + 1);

function iconFor(e: { name: string; dir?: boolean }) {
  if (e.dir) return <IconFolder className="size-4 shrink-0 text-accent-text" />;
  if (/\.(jar|gz|zip|tar|mca|dat)$/i.test(e.name)) return <IconFileZip className="size-4 shrink-0 text-subtle" />;
  if (/\.(ya?ml|json5?|properties|toml|conf|cfg|ini)$/i.test(e.name)) return <IconFileCode className="size-4 shrink-0 text-muted" />;
  return <IconFile className="size-4 shrink-0 text-subtle" />;
}

/** Coloreado mínimo para .properties, .yml, .toml y .json. Todo es texto: React lo escapa. */
function Highlight({ line, ext }: { line: string; ext: string }) {
  if (/^\s*#/.test(line) || (ext === "json" && /^\s*\/\//.test(line))) return <span className="text-[#6b6a66]">{line}</span>;
  if (ext === "properties" || ext === "toml") {
    if (ext === "toml" && /^\s*\[.*\]\s*$/.test(line)) return <span className="text-[#c79bf2]">{line}</span>;
    const i = line.indexOf("=");
    if (i < 0) return <span className="text-[#d6d5d0]">{line}</span>;
    const v = line.slice(i + 1);
    return (
      <>
        <span className="text-[#8eb8f2]">{line.slice(0, i)}</span>
        <span className="text-subtle">=</span>
        <span className={/^\s*(true|false)\s*$/.test(v) ? "text-[#f2b72c]" : /^\s*-?[\d.]+\s*$/.test(v) ? "text-[#5fd1a8]" : "text-[#d6d5d0]"}>{v}</span>
      </>
    );
  }
  const m = /^(\s*-?\s*"?[\w.\- ]+"?)(:)(.*)$/.exec(line);
  if (m)
    return (
      <>
        <span className="text-[#8eb8f2]">{m[1]}</span>
        <span className="text-subtle">{m[2]}</span>
        <span className={/(true|false)/.test(m[3]) ? "text-[#f2b72c]" : /^\s*-?[\d.]+,?$/.test(m[3]) ? "text-[#5fd1a8]" : "text-[#d6d5d0]"}>{m[3]}</span>
      </>
    );
  return <span className="text-[#d6d5d0]">{line}</span>;
}

/* ---------- Menú contextual ---------- */

type MenuItem = { id: string; label: string; icon: ReactNode; sc?: Shortcut; note?: string; danger?: boolean; disabled?: boolean } | "sep";

function ContextMenu({ at, items, onAction, onClose }: { at: { x: number; y: number }; items: MenuItem[]; onAction: (id: string) => void; onClose: () => void }) {
  const ref = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState(at);
  const live = items.filter((i): i is Exclude<MenuItem, "sep"> => i !== "sep" && !i.disabled);
  const [cur, setCur] = useState(0);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const r = el.getBoundingClientRect();
    setPos({ x: Math.min(at.x, innerWidth - r.width - 8), y: at.y + r.height > innerHeight - 8 ? Math.max(8, at.y - r.height) : at.y });
    el.focus();
  }, [at]);
  useEffect(() => {
    const down = (e: PointerEvent) => !ref.current?.contains(e.target as Node) && onClose();
    const away = () => onClose();
    window.addEventListener("pointerdown", down, true);
    window.addEventListener("resize", away);
    window.addEventListener("blur", away);
    return () => {
      window.removeEventListener("pointerdown", down, true);
      window.removeEventListener("resize", away);
      window.removeEventListener("blur", away);
    };
  }, [onClose]);
  return (
    <motion.div
      ref={ref}
      role="menu"
      tabIndex={-1}
      initial={{ opacity: 0, scale: 0.97 }}
      animate={{ opacity: 1, scale: 1 }}
      transition={{ duration: 0.12, ease: EASE }}
      style={{ left: pos.x, top: pos.y, transformOrigin: "top left" }}
      onContextMenu={(e) => e.preventDefault()}
      onKeyDown={(e) => {
        if (e.key === "Escape") return e.preventDefault(), onClose();
        if (e.key === "ArrowDown") return e.preventDefault(), setCur((c) => (c + 1) % live.length);
        if (e.key === "ArrowUp") return e.preventDefault(), setCur((c) => (c - 1 + live.length) % live.length);
        if (e.key === "Enter" && live[cur]) return e.preventDefault(), onClose(), onAction(live[cur].id);
      }}
      className="fixed z-50 min-w-56 rounded-lg border border-line-strong bg-[#141414] p-1 text-[13px] shadow-[0_16px_40px_-12px_rgb(0_0_0/0.9)] outline-none"
    >
      {items.map((it, i) =>
        it === "sep" ? (
          <div key={`s${i}`} className="my-1 h-px bg-line" />
        ) : (
          <button
            key={it.id}
            role="menuitem"
            disabled={it.disabled}
            aria-keyshortcuts={it.sc?.aria}
            onPointerEnter={() => setCur(live.indexOf(it))}
            onClick={() => (onClose(), onAction(it.id))}
            className={`flex h-8 w-full items-center gap-2.5 rounded-md px-2 text-left disabled:opacity-40 ${live[cur] === it ? "bg-[#1f1f1f]" : ""} ${it.danger ? "text-danger" : ""}`}
          >
            <span className={`[&>svg]:size-4 ${it.danger ? "" : "text-muted"}`}>{it.icon}</span>
            <span className="flex-1">{it.label}</span>
            {it.note ? <span className="text-[11px] text-subtle">{it.note}</span> : it.sc && <Keys sc={it.sc} />}
          </button>
        ),
      )}
    </motion.div>
  );
}

/* ---------- Editor ---------- */

function effectToast(name: string, effects: Effect[], send: (c: string) => void) {
  const main = effects.find((e) => e.level === "warn") ?? effects.find((e) => e.level === "restart") ?? effects.find((e) => e.level === "applied") ?? effects[0];
  const withCmd = effects.find((e) => e.cmd);
  const link = effects.find((e) => e.to && e.module);
  const description = effects.map((e) => e.text).join(" ");
  const actionProps = withCmd
    ? { children: "Aplicar ahora", onPress: () => (send(withCmd.cmd!), toast.success(`Enviado: ${withCmd.cmd}`)) }
    : link
      ? { children: `Ir a ${link.module}`, onPress: () => navigate(link.to!) }
      : undefined;
  const opts = { description: description || undefined, actionProps, timeout: main?.level === "warn" || main?.level === "restart" ? 8000 : 4000 };
  if (main?.level === "warn") toast.warning(`${name} guardado`, opts);
  else toast.success(`${name} guardado`, opts);
}

function Editor({ path, startHist, onClose, onSaved, onDirty, readOnly }: { path: string; startHist: boolean; onClose: () => void; onSaved: (effects: Effect[]) => void; onDirty: (d: boolean) => void; readOnly?: boolean }) {
  const { info, send } = useServer();
  const base = `/api/servers/${encodeURIComponent(info.id)}/files`;
  const [file, setFile] = useState<FileText | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [text, setText] = useState("");
  const [saved, setSaved] = useState("");
  const [hash, setHash] = useState("");
  const [hist, setHist] = useState(startHist);
  const [versions, setVersions] = useState<Version[] | null>(null);
  const [histOff, setHistOff] = useState(false);
  const [saving, setSaving] = useState(false);
  const [changedOnDisk, setChangedOnDisk] = useState(false);
  const [conflict, setConflict] = useState(false);
  const dirty = text !== saved;
  const name = baseName(path);
  const ext = (name.split(".").pop() ?? "").toLowerCase();
  const lines = useMemo(() => text.split("\n"), [text]);
  const area = useRef<HTMLTextAreaElement>(null);
  // Sin foco, el texto marcado no se resalta: así no parece que Ctrl+C lo vaya a copiar cuando el foco está en otra parte.
  const [focused, setFocused] = useState(false);

  useEffect(() => onDirty(dirty), [dirty, onDirty]);

  const load = useCallback(async () => {
    try {
      const f = await api.get<FileText>(`${base}/read?path=${encodeURIComponent(path)}`);
      setFile(f);
      setText(f.text ?? "");
      setSaved(f.text ?? "");
      setHash(f.hash);
      setChangedOnDisk(false);
      setErr(null);
    } catch (e) {
      setErr(messageOf(e));
    }
  }, [base, path]);
  useEffect(() => void load(), [load]);

  const loadHist = useCallback(async () => {
    try {
      const r = await api.get<{ versions: ApiVersion[]; enabled: boolean }>(`${base}/history?path=${encodeURIComponent(path)}`);
      setHistOff(!r.enabled);
      setVersions(r.versions.map((v) => ({ id: v.id, who: v.who, author: v.author, msg: v.msg, when: when(v.at), text: v.text })));
    } catch (e) {
      toast.danger("No se pudo leer el historial", { description: messageOf(e) });
      setVersions([]);
    }
  }, [base, path]);
  useEffect(() => {
    if (hist) void loadHist();
  }, [hist, loadHist]);

  // En vivo: si el archivo cambia en el disco (el servidor, un plugin, SFTP), se recarga solo cuando no hay
  // cambios sin guardar; si los hay, se avisa y no se pisa nada.
  useEffect(() => {
    if (!hash) return;
    const t = window.setInterval(async () => {
      if (document.hidden) return;
      try {
        const f = await api.get<FileText>(`${base}/read?hash=1&path=${encodeURIComponent(path)}`);
        if (f.hash && f.hash !== hash) {
          if (text === saved) {
            await load();
            toast(`${name} cambió en el disco`, { description: "Se cargó la versión nueva." });
          } else setChangedOnDisk(true);
        }
      } catch {
        /* se reintenta */
      }
    }, 4000);
    return () => clearInterval(t);
  }, [base, path, hash, text, saved, load, name]);

  const save = useCallback(
    async (force = false) => {
      if (!dirty && !force) return;
      setSaving(true);
      try {
        const r = await api.post<{ hash: string; mod: number; effects: Effect[] }>(`${base}/write`, { path, text, base: hash, force });
        setSaved(text);
        setHash(r.hash);
        setChangedOnDisk(false);
        setConflict(false);
        effectToast(name, r.effects, send);
        onSaved(r.effects);
        if (hist) void loadHist();
      } catch (e) {
        if (e instanceof ApiError && e.code === "conflict") setConflict(true);
        else toast.danger(`No se guardó ${name}`, { description: messageOf(e) });
      } finally {
        setSaving(false);
      }
    },
    [base, path, text, hash, dirty, name, send, onSaved, hist, loadHist],
  );
  const discard = useCallback(() => {
    if (!dirty) return;
    setText(saved);
    toast(`Cambios de ${name} descartados`);
  }, [dirty, saved, name]);

  useEffect(() => {
    const k = (e: KeyboardEvent) => {
      if (SC.save.test(e)) return e.preventDefault(), !readOnly && void save();
      if (SC.history.test(e)) return e.preventDefault(), setHist((h) => !h);
      if (SC.discard.test(e)) return e.preventDefault(), discard();
      if (SC.close.test(e) && hist && !document.querySelector("[role=dialog],[role=menu]")) return e.preventDefault(), setHist(false);
    };
    window.addEventListener("keydown", k);
    return () => window.removeEventListener("keydown", k);
  }, [save, discard, hist]);

  const notes = file?.notes ?? [];
  return (
    <motion.section
      initial={{ opacity: 0, x: 16 }}
      animate={{ opacity: 1, x: 0 }}
      exit={{ opacity: 0, x: 16 }}
      transition={{ duration: 0.25, ease: EASE }}
      className="flex h-full min-h-0 flex-col overflow-hidden rounded-xl border border-line bg-[#0c0c0c]"
    >
      <header className="flex h-12 shrink-0 items-center gap-3 border-b border-line px-4">
        {iconFor({ name })}
        <span className="truncate font-mono text-[13px]" title={path}>
          {name}
        </span>
        <AnimatePresence>
          {dirty && <motion.span initial={{ opacity: 0, scale: 0.6 }} animate={{ opacity: 1, scale: 1 }} exit={{ opacity: 0, scale: 0.6 }} className="size-2 shrink-0 rounded-full bg-warning" aria-label="Sin guardar" />}
        </AnimatePresence>
        <div className="ms-auto flex gap-2">
          <Hint label={hist ? "Volver al editor" : "Ver historial"} sc={SC.history}>
            <Button size="sm" variant={hist ? "secondary" : "ghost"} onPress={() => setHist((h) => !h)} aria-pressed={hist} aria-keyshortcuts={SC.history.aria} isDisabled={!file?.text && !file?.hash}>
              <IconHistory /> Historial
            </Button>
          </Hint>
          {readOnly ? (
            <span className="self-center text-xs text-subtle">Solo lectura</span>
          ) : (
            <>
              <Hint label="Descartar los cambios sin guardar" sc={SC.discard}>
                <Button size="sm" variant="ghost" isDisabled={!dirty} onPress={discard} aria-keyshortcuts={SC.discard.aria}>
                  <IconArrowBackUp /> Descartar
                </Button>
              </Hint>
              <Hint label="Guardar" sc={SC.save}>
                <Button size="sm" variant="primary" isDisabled={!dirty} isPending={saving} onPress={() => void save()} aria-keyshortcuts={SC.save.aria}>
                  <IconDeviceFloppy /> Guardar
                </Button>
              </Hint>
            </>
          )}
          <Hint label="Cerrar">
            <Button size="sm" variant="ghost" isIconOnly aria-label="Cerrar" onPress={onClose}>
              <IconX />
            </Button>
          </Hint>
        </div>
      </header>
      {(changedOnDisk || notes.length > 0) && !hist && (
        <div className="flex shrink-0 flex-col gap-1 border-b border-line bg-[#101010] px-4 py-2 text-xs">
          {changedOnDisk && (
            <p className="flex items-center gap-2 text-warning">
              Cambió en el disco mientras lo editabas.
              <button onClick={() => void load()} className="text-accent-text hover:underline">
                Cargar lo del disco
              </button>
              <span className="text-subtle">o guarda para reemplazarlo.</span>
            </p>
          )}
          {notes.map((n, i) => (
            <p key={i} className="text-muted">
              {n.text}{" "}
              {n.to && (
                <button onClick={() => navigate(n.to!)} className="text-accent-text hover:underline">
                  Ir a {n.module}
                </button>
              )}
            </p>
          ))}
        </div>
      )}
      {!file ? (
        <p className="py-16 text-center text-[13px] text-subtle">{err ? <span className="text-danger">{err}</span> : "Abriendo…"}</p>
      ) : file.binary || file.tooBig ? (
        <div className="flex flex-col items-center gap-3 py-16 text-center text-[13px] text-muted">
          {file.tooBig ? `Pesa ${size(file.size)}: es demasiado para el editor.` : "No es un archivo de texto."}
          <Button size="sm" variant="secondary" onPress={() => window.open(`${base}/download?path=${encodeURIComponent(path)}`, "_self")}>
            <IconDownload /> Descargar
          </Button>
        </div>
      ) : hist ? (
        versions === null ? (
          <p className="py-16 text-center text-[13px] text-subtle">Leyendo el historial…</p>
        ) : histOff ? (
          <p className="py-16 text-center text-[13px] text-subtle">El historial necesita git en la máquina del panel.</p>
        ) : versions.length === 0 ? (
          <p className="py-16 text-center text-[13px] text-subtle">Todavía no hay versiones guardadas de {name}.</p>
        ) : (
          <HistoryView key={String(versions[0]?.id)} versions={versions} current={text} onRestore={(t) => (setText(t), setHist(false), toast("Versión cargada en el editor", { description: "Guarda para aplicarla." }))} />
        )
      ) : (
        <div className="relative min-h-0 flex-1 overflow-auto font-mono text-[13px] leading-[1.7]" onClick={() => area.current?.focus()}>
          <div className="grid min-h-full grid-cols-[auto_1fr]">
            <div className="border-r border-line bg-[#0a0a0a] px-3 py-3 text-right text-[#3f3f3c] select-none">
              {lines.map((_, i) => (
                <div key={i}>{i + 1}</div>
              ))}
            </div>
            <div className="relative">
              <pre aria-hidden className="pointer-events-none px-4 py-3 whitespace-pre">
                {lines.map((l, i) => (
                  <div key={i}>
                    <Highlight line={l} ext={ext} />
                    {"​"}
                  </div>
                ))}
              </pre>
              <textarea
                ref={area}
                readOnly={readOnly}
                value={text}
                onChange={(e) => setText(e.target.value)}
                onFocus={() => setFocused(true)}
                onBlur={() => setFocused(false)}
                onKeyDown={(e) => {
                  if (e.key === "Tab" && !e.shiftKey) {
                    e.preventDefault();
                    const t = e.currentTarget;
                    const a = t.selectionStart;
                    const b = t.selectionEnd;
                    const ins = ext === "yml" || ext === "yaml" ? "  " : "\t";
                    setText(text.slice(0, a) + ins + text.slice(b));
                    requestAnimationFrame(() => t.setSelectionRange(a + ins.length, a + ins.length));
                  }
                }}
                spellCheck={false}
                aria-label={`Contenido de ${name}`}
                className={`absolute inset-0 resize-none overflow-hidden bg-transparent px-4 py-3 whitespace-pre text-transparent caret-foreground outline-none ${focused ? "selection:bg-[#3987e5]/35" : "selection:bg-transparent"}`}
              />
            </div>
          </div>
        </div>
      )}
      <AlertDialog.Backdrop isOpen={conflict} onOpenChange={(v) => !v && setConflict(false)}>
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[440px]">
            <AlertDialog.Header>
              <AlertDialog.Icon status="warning" />
              <AlertDialog.Heading>{name} cambió en el disco</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body>
              <p className="text-sm text-muted">Mientras lo editabas, algo fuera del panel lo modificó (el servidor, un plugin o alguien por SFTP). Si guardas, tu versión reemplaza a la del disco; la otra queda en el historial.</p>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                Cancelar
              </Button>
              <Button variant="secondary" onPress={() => (setConflict(false), void load())}>
                Cargar lo del disco
              </Button>
              <Button variant="danger" onPress={() => void save(true)}>
                Guardar el mío
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </motion.section>
  );
}

/* ---------- Explorador ---------- */

type SortKey = "name" | "size" | "mod";
type Up = { id: number; name: string; p: number };

function readUrl() {
  const q = new URLSearchParams(location.search);
  return { dir: q.get("ruta") ?? "", file: q.get("abrir") ?? "", hist: q.get("historial") === "1" };
}

/** Lo copiado o cortado: solo rutas, en memoria del panel (por servidor). Nunca pasa por el portapapeles del sistema. */
type Clip = { from: string; names: string[]; move: boolean };
const clips = new Map<string, Clip>();

type Job = { done: boolean; error?: string; result?: Record<string, unknown>; stages?: { detail?: string; progress?: number }[] };
async function pollJob(id: string, onTick?: (j: Job) => void): Promise<Job> {
  for (;;) {
    try {
      const j = await api.get<Job>(`/api/jobs/${encodeURIComponent(id)}`);
      onTick?.(j);
      if (j.done) return j;
    } catch {
      /* se reintenta */
    }
    await new Promise((r) => setTimeout(r, 600));
  }
}

/** En pantallas táctiles no hay doble clic: tocar abre. */
const COARSE = typeof matchMedia !== "undefined" && matchMedia("(pointer: coarse)").matches;

function Check({ on, partial, show, onToggle, label }: { on: boolean; partial?: boolean; show: boolean; onToggle: () => void; label: string }) {
  return (
    <button
      type="button"
      role="checkbox"
      aria-checked={partial ? "mixed" : on}
      aria-label={label}
      tabIndex={show ? 0 : -1}
      aria-hidden={!show}
      onClick={(e) => (e.stopPropagation(), onToggle())}
      onDoubleClick={(e) => e.stopPropagation()}
      className={`grid size-4 place-items-center rounded-[4px] border transition-opacity duration-150 ${show ? "opacity-100" : "pointer-events-none opacity-0"} ${on || partial ? "border-[#3987e5] bg-[#3987e5] text-white" : "border-[#4a4a47] hover:border-[#6b6a66]"}`}
    >
      {partial ? <IconMinus className="size-3" stroke={3} /> : on && <IconCheck className="size-3" stroke={3} />}
    </button>
  );
}

function uploadOne(url: string, file: File, onProgress: (p: number) => void) {
  return new Promise<{ effects: Effect[] }>((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("POST", url);
    xhr.setRequestHeader("Content-Type", "application/octet-stream");
    xhr.upload.onprogress = (e) => e.lengthComputable && onProgress(e.loaded / e.total);
    xhr.onload = () => {
      let data: { error?: string; message?: string; effects?: Effect[] } = {};
      try {
        data = JSON.parse(xhr.responseText);
      } catch {
        /* sin cuerpo */
      }
      if (xhr.status >= 200 && xhr.status < 300) resolve({ effects: data.effects ?? [] });
      else reject(new ApiError(xhr.status, data.error ?? "unknown", data.message ?? "No se pudo subir."));
    };
    xhr.onerror = () => reject(new ApiError(0, "offline", "Se cortó la conexión con el panel durante la subida."));
    xhr.send(file);
  });
}

/** Nombre por defecto, como WinRAR: un elemento → su nombre; varios → la carpeta donde están. */
const archiveName = (names: string[], dir: string, server: string) => {
  if (names.length === 1) return names[0].replace(/\.(tar\.gz|jar\.disabled|[^.]+)$/i, "") || names[0];
  return dir ? dir.split("/").pop()! : server;
};

function CompressDialog({ x, base, onClose, onDone }: { x: { dir: string; names: string[]; server: string } | null; base: string; onClose: () => void; onDone: () => void }) {
  const [name, setName] = useState("");
  const [fmt, setFmt] = useState<"zip" | "tar.gz">("zip");
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const last = useRef(x);
  if (x) last.current = x;
  const cur = last.current;
  useEffect(() => {
    if (x) (setName(archiveName(x.names, x.dir, x.server)), setErr(null));
  }, [x]);
  const what = cur ? (cur.names.length === 1 ? cur.names[0] : `${cur.names.length} elementos`) : "";
  const go = async () => {
    if (!cur) return;
    const n = name.trim();
    if (!n) return setErr("Ponle un nombre.");
    setBusy(true);
    setErr(null);
    let job: string;
    try {
      ({ job } = await api.post<{ job: string }>(`${base}/compress`, { dir: cur.dir, names: cur.names, name: n, format: fmt }));
    } catch (e) {
      setBusy(false);
      return setErr(messageOf(e));
    }
    setBusy(false);
    onClose();
    const file = `${n.replace(/\.(zip|tar\.gz)$/i, "")}.${fmt}`;
    const key = toast(`Comprimiendo ${what}`, { description: `En ${file}. Puede tardar un rato; sigue en segundo plano.`, isLoading: true, timeout: 0 });
    try {
      for (;;) {
        await new Promise((r) => setTimeout(r, 1500));
        const j = await api.get<{ done: boolean; error?: string; result?: { name?: string; size?: number } }>(`/api/jobs/${encodeURIComponent(job)}`);
        if (!j.done) continue;
        toast.close(key);
        if (j.error) throw new Error(j.error);
        toast.success(`${j.result?.name ?? file} listo`, { description: sizeOf(j.result?.size ?? 0) });
        onDone();
        return;
      }
    } catch (e) {
      toast.close(key);
      toast.danger("No se comprimió", { description: messageOf(e) });
    }
  };
  return (
    <AlertDialog.Backdrop isOpen={!!x} onOpenChange={(v) => !v && !busy && onClose()}>
      <AlertDialog.Container>
        <AlertDialog.Dialog className="sm:max-w-[440px]">
          <AlertDialog.Header>
            <AlertDialog.Heading>Comprimir {what}</AlertDialog.Heading>
          </AlertDialog.Header>
          <AlertDialog.Body className="flex flex-col gap-3">
            <div className="flex items-end gap-2">
              <TextField value={name} onChange={(v) => (setName(v), setErr(null))} isInvalid={!!err} isDisabled={busy} autoFocus className="flex-1">
                <Label>Nombre</Label>
                <Input onKeyDown={(e) => e.key === "Enter" && void go()} />
              </TextField>
              <div role="radiogroup" aria-label="Formato" className="flex h-9 overflow-hidden rounded-md border border-line text-[13px]">
                {(["zip", "tar.gz"] as const).map((f) => (
                  <button
                    key={f}
                    role="radio"
                    aria-checked={fmt === f}
                    type="button"
                    onClick={() => setFmt(f)}
                    className={`px-3 font-mono transition-colors ${fmt === f ? "bg-[#1c1c1c] text-foreground" : "text-muted hover:text-foreground"}`}
                  >
                    .{f}
                  </button>
                ))}
              </div>
            </div>
            <p className="text-xs text-subtle">Queda en /{cur?.dir ?? ""}. Lo elegido no se toca.</p>
            {err && <p className="text-[13px] text-danger">{err}</p>}
          </AlertDialog.Body>
          <AlertDialog.Footer>
            <Button variant="secondary" isDisabled={busy} onPress={onClose}>
              Cancelar
            </Button>
            <Button variant="primary" isPending={busy} onPress={() => void go()}>
              {({ isPending }) => (
                <>
                  {isPending && <Spinner color="current" size="sm" />}
                  Comprimir
                </>
              )}
            </Button>
          </AlertDialog.Footer>
        </AlertDialog.Dialog>
      </AlertDialog.Container>
    </AlertDialog.Backdrop>
  );
}

export function Archivos() {
  const { info, state, restart, send } = useServer();
  const base = `/api/servers/${encodeURIComponent(info.id)}/files`;
  const can = useCan(info.id);
  const canEdit = can("archivos.edit");
  const canDel = can("archivos.delete");
  const [loc, setLoc] = useState(readUrl);
  useEffect(() => {
    const on = () => setLoc(readUrl());
    window.addEventListener("popstate", on);
    return () => window.removeEventListener("popstate", on);
  }, []);
  const go = useCallback((dir: string, file = "", opts: { replace?: boolean; hist?: boolean } = {}) => {
    const q = new URLSearchParams();
    if (dir) q.set("ruta", dir);
    if (file) q.set("abrir", file);
    if (file && opts.hist) q.set("historial", "1");
    const s = q.toString();
    navigate(`/archivos${s ? `?${s}` : ""}`, { replace: opts.replace });
  }, []);

  const [list, setList] = useState<Listing | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [sort, setSort] = useState<{ key: SortKey; dir: 1 | -1 }>({ key: "name", dir: 1 });
  const [sel, setSel] = useState<string | null>(null); // donde está el cursor del teclado
  const [picked, setPicked] = useState<Set<string>>(() => new Set()); // lo seleccionado
  const anchor = useRef<string | null>(null); // desde dónde se extiende con Shift
  const [clip, setClipState] = useState<Clip | null>(() => clips.get(info.id) ?? null);
  const setClip = (c: Clip | null) => (c ? clips.set(info.id, c) : clips.delete(info.id), setClipState(c));
  const [pasting, setPasting] = useState<{ move: boolean; detail: string } | null>(null);
  const [renaming, setRenaming] = useState<{ name: string; draft: string; create?: "file" | "dir" } | null>(null);
  const [del, setDel] = useState<Entry[] | null>(null);
  const [zip, setZip] = useState<{ dir: string; names: string[]; server: string } | null>(null);
  const [xfer, setXfer] = useState<string[] | null>(null);
  const [menu, setMenu] = useState<{ x: number; y: number; e: Entry | null } | null>(null);
  const [ups, setUps] = useState<Up[]>([]);
  const [drag, setDrag] = useState(false);
  const [leave, setLeave] = useState<null | (() => void)>(null);
  const dirty = useRef(false);
  const onDirty = useCallback((d: boolean) => void (dirty.current = d), []);
  const picker = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLDivElement>(null);
  const dir = loc.dir;

  const load = useCallback(async () => {
    try {
      const l = await api.get<Listing>(`${base}?path=${encodeURIComponent(dir)}`);
      setList(l);
      setErr(null);
    } catch (e) {
      setErr(messageOf(e));
      setList(null);
    }
  }, [base, dir]);
  useEffect(() => {
    void load();
    const t = window.setInterval(() => !document.hidden && void load(), 8000);
    return () => clearInterval(t);
  }, [load, state]);
  useEffect(() => {
    setSel(null);
    setPicked(new Set());
    anchor.current = null;
  }, [dir]);

  // Avisar antes de salir con cambios sin guardar.
  useEffect(() => {
    const b = (e: BeforeUnloadEvent) => dirty.current && e.preventDefault();
    window.addEventListener("beforeunload", b);
    return () => window.removeEventListener("beforeunload", b);
  }, []);
  /** Cambia de archivo o carpeta; si el editor tiene cambios sin guardar, pregunta primero. */
  const guard = (fn: () => void) => (dirty.current ? setLeave(() => fn) : fn());

  const items = useMemo(() => {
    const es = [...(list?.entries ?? [])];
    es.sort((a, b) => {
      if (a.dir !== b.dir) return a.dir ? -1 : 1;
      const v = sort.key === "name" ? a.name.localeCompare(b.name, "es", { numeric: true, sensitivity: "base" }) : sort.key === "size" ? (a.dir ? (a.items ?? 0) - (b.items ?? 0) : a.size - b.size) : a.mod - b.mod;
      return v * sort.dir;
    });
    if (renaming?.create) es.unshift({ name: renaming.name, dir: renaming.create === "dir", size: 0, mod: Date.now() });
    return es;
  }, [list, sort, renaming]);

  const chosen = items.filter((x) => picked.has(x.name));
  const online = list?.online ?? state !== "offline";
  /** Clic: selecciona uno. Ctrl/⌘+clic: suma o quita. Shift+clic: rango desde el último elegido. */
  const pick = (n: Entry, ev: { ctrlKey: boolean; metaKey: boolean; shiftKey: boolean }) => {
    const add = MAC ? ev.metaKey : ev.ctrlKey;
    if (ev.shiftKey && anchor.current) {
      const a = items.findIndex((x) => x.name === anchor.current);
      const b = items.findIndex((x) => x.name === n.name);
      if (a >= 0 && b >= 0) {
        const range = items.slice(Math.min(a, b), Math.max(a, b) + 1).map((x) => x.name);
        setPicked(new Set(add ? [...picked, ...range] : range));
        setSel(n.name);
        return;
      }
    }
    if (add) {
      const next = new Set(picked);
      if (next.has(n.name)) next.delete(n.name);
      else next.add(n.name);
      setPicked(next);
    } else setPicked(new Set([n.name]));
    anchor.current = n.name;
    setSel(n.name);
  };
  const toggle = (n: Entry) => {
    const next = new Set(picked);
    if (next.has(n.name)) next.delete(n.name);
    else next.add(n.name);
    setPicked(next);
    anchor.current = n.name;
    setSel(n.name);
  };
  /** A qué se aplica una acción sobre e: a toda la selección si e es parte de ella; si no, solo a e. */
  const targets = (e: Entry | null) => (e ? (picked.has(e.name) && picked.size > 1 ? chosen : [e]) : chosen);
  const nameOf = (ns: string[]) => (ns.length === 1 ? ns[0] : `${ns.length} elementos`);

  const toClip = (es: Entry[], move: boolean) => {
    if (!es.length) return;
    if (move && online) {
      toast.warning("Mover necesita el servidor apagado", { description: "Copiar sí funciona con el servidor encendido." });
      return;
    }
    const names = es.map((x) => x.name);
    setClip({ from: dir, names, move });
    toast(move ? `${nameOf(names)} listo para mover` : `${nameOf(names)} copiado`, { timeout: 2500 });
  };
  const paste = async (into = dir, c: Clip | null = clip) => {
    if (!c || pasting) return;
    if (c.move && online) {
      toast.warning("Mover necesita el servidor apagado", { description: "Apágalo o copia en lugar de mover." });
      return;
    }
    if (c.move && c.from === into) return setClip(null);
    setPasting({ move: c.move, detail: "" });
    try {
      const { job } = await api.post<{ job: string }>(`${base}/paste`, { paths: c.names.map((n) => join(c.from, n)), dest: into, move: c.move });
      const j = await pollJob(job, (j) => setPasting({ move: c.move, detail: j.stages?.[0]?.detail ?? "" }));
      if (j.error) toast.danger(c.move ? "No se movió todo" : "No se copió todo", { description: j.error });
      else {
        const names = (j.result?.names as string[] | undefined) ?? [];
        const fx = (j.result?.effects as Effect[] | undefined) ?? [];
        const t = c.move ? `${nameOf(names)} movido a /${into}` : `${nameOf(names)} pegado en /${into}`;
        const link = fx.find((f) => f.to);
        if (fx.length) toast.warning(t, { description: fx.map((f) => f.text).join(" "), actionProps: link ? { children: `Ir a ${link.module}`, onPress: () => navigate(link.to!) } : undefined });
        else toast.success(t);
        if (c.move) setClip(null);
        if (into === dir && names.length) {
          setPicked(new Set(names));
          setSel(names[0]);
          anchor.current = names[0];
        }
      }
    } catch (e) {
      toast.danger(c.move ? "No se movió" : "No se copió", { description: messageOf(e) });
    }
    setPasting(null);
    void load();
  };
  const duplicate = (es: Entry[]) => {
    if (es.length) void paste(dir, { from: dir, names: es.map((x) => x.name), move: false });
  };

  const open = (e: Entry, hist = false) => {
    if (e.dir) return guard(() => go(join(dir, e.name)));
    if (!e.text) {
      toast(`${e.name} no se abre en el editor`, { description: e.size > 2 << 20 ? "Pesa más de 2 MB." : "No es un archivo de texto.", actionProps: { children: "Descargar", onPress: () => download(e) } });
      return;
    }
    guard(() => go(dir, join(dir, e.name), { hist }));
  };
  const download = (e: Entry | null) => {
    const a = document.createElement("a");
    a.href = `${base}/download?path=${encodeURIComponent(e ? join(dir, e.name) : dir)}`;
    a.download = "";
    document.body.appendChild(a);
    a.click();
    a.remove();
  };
  const copy = (e: Entry) => {
    const p = "/" + join(dir, e.name);
    navigator.clipboard?.writeText(p);
    toast.success("Ruta copiada", { description: p });
  };
  const copyLink = (e: Entry | null) => {
    const q = new URLSearchParams();
    if (e && !e.dir) {
      if (dir) q.set("ruta", dir);
      q.set("abrir", join(dir, e.name));
    } else if (e || dir) q.set("ruta", e ? join(dir, e.name) : dir);
    const url = `${location.origin}${location.pathname}${q.toString() ? `?${q}` : ""}`;
    navigator.clipboard?.writeText(url);
    toast.success("Enlace copiado", { description: "Solo lo abre quien tenga acceso a este servidor en el panel." });
  };
  const startCreate = (kind: "file" | "dir") => {
    const base0 = kind === "dir" ? "nueva-carpeta" : "nuevo-archivo.yml";
    let name = base0;
    for (let k = 2; list?.entries.some((c) => c.name === name); k++) name = kind === "dir" ? `${base0}-${k}` : base0.replace(".yml", `-${k}.yml`);
    setRenaming({ name, draft: name, create: kind });
  };
  const commitRename = async () => {
    if (!renaming) return;
    const r = renaming;
    setRenaming(null);
    const v = r.draft.trim();
    if (!v || (v === r.name && !r.create)) return;
    try {
      if (r.create === "dir") await api.post(`${base}/mkdir`, { path: join(dir, v) });
      else if (r.create === "file") {
        await api.post(`${base}/write`, { path: join(dir, v), text: "", new: true });
        go(dir, join(dir, v));
      } else {
        await renameTo(r.name, v);
      }
      setSel(v);
    } catch (e) {
      toast.danger(r.create ? `No se creó ${v}` : `No se renombró ${r.name}`, { description: messageOf(e) });
    }
    void load();
  };
  /** Renombra o mueve. Los .jar de plugins pasan por lo mismo que Plugins: lo cargado cambia al reiniciar. */
  const renameTo = async (from: string, to: string) => {
    const r = await api.post<{ effects?: Effect[] }>(`${base}/rename`, { from: join(dir, from), to: join(dir, to) });
    if (loc.file === join(dir, from)) go(dir, join(dir, to), { replace: true });
    const fx = r.effects ?? [];
    if (fx.length) {
      const link = fx.find((f) => f.to);
      toast.warning(fx[0].text, { actionProps: link ? { children: `Ir a ${link.module}`, onPress: () => navigate(link.to!) } : undefined });
    }
  };
  const toggleJar = async (e: Entry) => {
    const off = /\.disabled$/i.test(e.name);
    const next = off ? e.name.replace(/\.disabled$/i, "") : `${e.name}.disabled`;
    try {
      await renameTo(e.name, next);
      if (!list?.online) toast.success(off ? `${next} activado` : `${e.name} desactivado`);
      setSel(next);
    } catch (x) {
      toast.danger(off ? `No se activó ${e.name}` : `No se desactivó ${e.name}`, { description: messageOf(x) });
    }
    void load();
  };
  const remove = async (es: Entry[]) => {
    const done: { e: Entry; trash: string }[] = [];
    const fx: Effect[] = [];
    for (const e of es) {
      const p = join(dir, e.name);
      try {
        const r = await api.post<{ trash: string; effects?: Effect[] }>(`${base}/delete`, { path: p });
        done.push({ e, trash: r.trash });
        fx.push(...(r.effects ?? []));
        if (loc.file === p || loc.file.startsWith(p + "/")) go(dir, "", { replace: true });
      } catch (x) {
        toast.danger(`No se eliminó ${e.name}`, { description: messageOf(x) });
      }
    }
    setPicked(new Set());
    if (done.length) {
      const staged = done.filter((d) => d.trash.startsWith("plugin-staged:"));
      const plugin = done.some((d) => d.trash.startsWith("plugin:"));
      const title = done.length === 1 ? (staged.length ? `${done[0].e.name} se elimina al reiniciar` : `${done[0].e.name} movido a la papelera`) : `${done.length} elementos eliminados`;
      const texts = [...new Set(fx.map((f) => f.text))];
      toast(title, {
        description: texts.length ? texts.join(" ") : plugin ? "Los plugins quedan 30 días en la papelera de Plugins; lo demás, 7 días." : "Se guardan 7 días en la papelera.",
        actionProps: {
          children: "Deshacer",
          onPress: async () => {
            let ok = 0;
            for (const d of done) {
              try {
                await api.post(`${base}/restore`, { trash: d.trash });
                ok++;
              } catch (x) {
                toast.danger(`No se pudo devolver ${d.e.name}`, { description: messageOf(x) });
              }
            }
            if (ok) toast.success(ok === 1 ? `${done[0].e.name} devuelto` : `${ok} elementos devueltos`);
            void load();
          },
        },
      });
    }
    void load();
  };

  const upload = async (files: File[], overwrite = false) => {
    const target = dir;
    for (const f of files) {
      const id = Math.random();
      setUps((u) => [...u, { id, name: f.name, p: 0 }]);
      try {
        const r = await uploadOne(`${base}/upload?dir=${encodeURIComponent(target)}&name=${encodeURIComponent(f.name)}${overwrite ? "&overwrite=1" : ""}`, f, (p) => setUps((u) => u.map((x) => (x.id === id ? { ...x, p } : x))));
        if (r.effects.length) effectToast(f.name, r.effects, send);
        else toast.success(`${f.name} subido`);
      } catch (e) {
        if (e instanceof ApiError && e.code === "exists") toast.warning(e.message, { description: "¿Reemplazarlo?", actionProps: { children: "Reemplazar", onPress: () => void upload([f], true) } });
        else toast.danger(`${f.name} no se subió`, { description: messageOf(e) });
      }
      setUps((u) => u.filter((x) => x.id !== id));
    }
    void load();
  };

  // Solo al entrar a la página sin nada en la URL: el archivo principal de configuración. Después nunca más,
  // aunque la lista se refresque o cierres el editor.
  const autoOpen = useRef(!location.search);
  useEffect(() => {
    if (!autoOpen.current || !list) return;
    autoOpen.current = false;
    if (location.search || dir) return;
    const main = ["server.properties", "velocity.toml", "config.yml"].find((n) => list.entries.some((e) => e.name === n && !e.dir));
    if (main) go("", main, { replace: true });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [list]);

  // Atajos del explorador (cuando no se escribe en un campo y no hay menú abierto).
  useEffect(() => {
    const k = (e: KeyboardEvent) => {
      if (typing(e) || menu || del || renaming) return;
      if (SC.upload.test(e)) return canEdit && (e.preventDefault(), picker.current?.click());
      const inList = !!listRef.current?.contains(document.activeElement);
      if (!inList && document.activeElement !== document.body) return;
      const i = items.findIndex((x) => x.name === sel);
      const cur = i >= 0 ? items[i] : null;
      const sel0 = chosen.length ? chosen : cur ? [cur] : [];
      // Copiar, cortar, pegar, duplicar y seleccionar todo solo con el foco en la lista y sin texto seleccionado:
      // en el editor, en el nombre o con texto marcado, el navegador copia y pega texto como siempre.
      if (inList && !window.getSelection()?.toString()) {
        if (SC.copy.test(e)) return sel0.length && (e.preventDefault(), toClip(sel0, false));
        if (SC.cut.test(e)) return canEdit && canDel && sel0.length && (e.preventDefault(), toClip(sel0, true));
        if (SC.paste.test(e)) return canEdit && clip && (e.preventDefault(), void paste());
        if (SC.dup.test(e)) return canEdit && sel0.length && (e.preventDefault(), duplicate(sel0));
        if (SC.all.test(e)) return e.preventDefault(), setPicked(new Set(items.map((x) => x.name)));
      }
      if (e.key === "Escape" && picked.size) return e.preventDefault(), setPicked(new Set());
      if (e.key === "ArrowDown" || (e.key === "ArrowUp" && !e.altKey)) {
        e.preventDefault();
        const n = items[e.key === "ArrowDown" ? Math.min(items.length - 1, i + 1) : Math.max(0, i - 1)];
        if (n) pick(n, { ctrlKey: false, metaKey: false, shiftKey: e.shiftKey });
        return;
      }
      if (SC.up.test(e) || (!MAC && e.key === "Backspace")) return dir && (e.preventDefault(), guard(() => go(parent(dir))));
      if (!cur) return;
      if (e.key === " " && inList) return e.preventDefault(), toggle(cur);
      if (SC.open.test(e)) return e.preventDefault(), open(cur);
      if (SC.rename.test(e)) return canEdit && (e.preventDefault(), setRenaming({ name: cur.name, draft: cur.name }));
      if (SC.del.test(e)) return canDel && (e.preventDefault(), setDel(sel0));
    };
    window.addEventListener("keydown", k);
    return () => window.removeEventListener("keydown", k);
  });

  const pasteBlocked = !clip || (clip.move && online);
  // Lo que pide editar o borrar no aparece sin ese permiso (el servidor lo rechaza igual).
  const needs: Record<string, "edit" | "del" | "both"> = { paste: "edit", pastein: "edit", zip: "edit", newfile: "edit", newdir: "edit", upload: "edit", dup: "edit", xfer: "edit", rename: "edit", toggle: "edit", del: "del", cut: "both" };
  const permitted = (list: MenuItem[]) => {
    const out = list.filter((m) => {
      if (m === "sep") return true;
      const n = needs[m.id];
      return !n || (n === "edit" ? canEdit : n === "del" ? canDel : canEdit && canDel);
    });
    return out.filter((m, i) => m !== "sep" || (i > 0 && out[i - 1] !== "sep" && i < out.length - 1));
  };
  const menuItems = (e: Entry | null): MenuItem[] => permitted(allMenuItems(e));
  const allMenuItems = (e: Entry | null): MenuItem[] => {
    if (!e)
      return [
        { id: "paste", label: clip ? `Pegar ${nameOf(clip.names)}` : "Pegar", icon: <IconClipboard />, sc: SC.paste, disabled: pasteBlocked, note: clip?.move && online ? "Servidor encendido" : undefined },
        { id: "all", label: "Seleccionar todo", icon: <IconCheck />, sc: SC.all, disabled: !items.length },
        "sep",
        { id: "newfile", label: "Nuevo archivo", icon: <IconFilePlus /> },
        { id: "newdir", label: "Nueva carpeta", icon: <IconFolderPlus /> },
        { id: "upload", label: "Subir archivos", icon: <IconUpload />, sc: SC.upload },
        "sep",
        { id: "link", label: "Copiar enlace a esta carpeta", icon: <IconLink /> },
        { id: "dlall", label: "Descargar carpeta como .zip", icon: <IconDownload /> },
        { id: "refresh", label: "Actualizar", icon: <IconRefresh /> },
        ...(dir ? (["sep", { id: "up", label: "Subir un nivel", icon: <IconArrowUp />, sc: SC.up }] as MenuItem[]) : []),
      ];
    const ts = targets(e);
    const many = ts.length > 1;
    const jar = !many && dir === "plugins" && /\.jar(\.disabled)?$/i.test(e.name);
    return [
      ...(!many
        ? ([
            { id: "open", label: e.dir ? "Abrir" : e.text ? "Editar" : "Abrir", icon: e.dir ? <IconFolder /> : <IconPencil />, sc: SC.open, disabled: !e.dir && !e.text },
            ...(!e.dir && e.text ? [{ id: "hist", label: "Ver historial", icon: <IconHistory />, sc: SC.history }] : []),
            ...(jar
              ? [
                  /\.disabled$/i.test(e.name) ? { id: "toggle", label: "Activar plugin", icon: <IconPlayerPlay /> } : { id: "toggle", label: "Desactivar plugin", icon: <IconPlayerPause /> },
                  { id: "plugins", label: "Ver en Plugins", icon: <IconPuzzle /> },
                ]
              : []),
            "sep",
          ] as MenuItem[])
        : []),
      { id: "cp", label: many ? `Copiar ${ts.length} elementos` : "Copiar", icon: <IconCopy />, sc: SC.copy },
      { id: "cut", label: many ? `Cortar ${ts.length} elementos` : "Cortar", icon: <IconScissors />, sc: SC.cut, disabled: online, note: online ? "Servidor encendido" : undefined },
      ...(!many && e.dir && clip ? [{ id: "pastein", label: `Pegar dentro de ${e.name}`, icon: <IconClipboard />, disabled: pasteBlocked } as MenuItem] : []),
      { id: "dup", label: "Duplicar", icon: <IconCopyPlus />, sc: SC.dup },
      { id: "zip", label: many ? `Comprimir ${ts.length} elementos` : "Comprimir", icon: <IconFileZip /> },
      { id: "xfer", label: many ? `Transferir ${ts.length} elementos` : "Transferir a otro servidor", icon: <IconSend /> },
      "sep",
      ...(!many
        ? ([
            { id: "dl", label: e.dir ? "Descargar como .zip" : "Descargar", icon: <IconDownload /> },
            { id: "path", label: "Copiar ruta", icon: <IconCursorText /> },
            { id: "link", label: "Copiar enlace", icon: <IconLink /> },
            "sep",
            { id: "rename", label: "Renombrar", icon: <IconPencil />, sc: SC.rename },
          ] as MenuItem[])
        : []),
      { id: "del", label: many ? `Eliminar ${ts.length} elementos` : "Eliminar", icon: <IconTrash />, sc: SC.del, danger: true },
    ];
  };
  const onMenu = (id: string, e: Entry | null) => {
    const ts = targets(e);
    if (id === "open" && e) open(e);
    if (id === "hist" && e) open(e, true);
    if (id === "dl") download(e);
    if (id === "toggle" && e) void toggleJar(e);
    if (id === "plugins") guard(() => navigate("/plugins"));
    if (id === "cp") toClip(ts, false);
    if (id === "cut") toClip(ts, true);
    if (id === "paste") void paste();
    if (id === "pastein" && e) void paste(join(dir, e.name));
    if (id === "dup") duplicate(ts);
    if (id === "xfer") setXfer(ts.map((x) => x.name));
    if (id === "all") setPicked(new Set(items.map((x) => x.name)));
    if (id === "path" && e) copy(e);
    if (id === "link") copyLink(e);
    if (id === "rename" && e) setRenaming({ name: e.name, draft: e.name });
    if (id === "del") setDel(ts);
    if (id === "newfile") startCreate("file");
    if (id === "newdir") startCreate("dir");
    if (id === "upload") picker.current?.click();
    if (id === "dlall") download(null);
    if (id === "zip") setZip({ dir, names: ts.map((x) => x.name), server: info.name });
    if (id === "refresh") void load();
    if (id === "up") guard(() => go(parent(dir)));
  };

  const crumbs = dir ? dir.split("/") : [];
  const cols = "grid-cols-[16px_minmax(0,1fr)_96px_120px_32px]";
  const showChecks = picked.size > 0;
  const allPicked = items.length > 0 && chosen.length === items.length;
  const sortBtn = (key: SortKey, label: string, right = false) => {
    const on = sort.key === key;
    return (
      <button
        onClick={() => setSort((s) => ({ key, dir: s.key === key ? (s.dir === 1 ? -1 : 1) : key === "name" ? 1 : -1 }))}
        aria-sort={on ? (sort.dir === 1 ? "ascending" : "descending") : "none"}
        className={`flex items-center gap-1 hover:text-foreground ${right ? "justify-end" : ""} ${on ? "text-muted" : ""}`}
      >
        {label}
        {on && (sort.dir === 1 ? <IconArrowUp className="size-3" /> : <IconArrowDown className="size-3" />)}
      </button>
    );
  };
  const pending = list?.pending ?? [];

  return (
    <motion.div className="flex h-[calc(100dvh-3.5rem)] flex-col gap-4 px-6 pt-5 pb-6" initial="initial" animate="animate" variants={stagger.container}>
      <motion.div variants={stagger.item} className="flex items-center gap-3">
        <h1 className="text-xl font-semibold tracking-tight">Archivos</h1>
        <nav className="ms-2 flex min-w-0 items-center gap-1 overflow-x-auto font-mono text-[13px]" aria-label="Ruta">
          {[info.name, ...crumbs].map((p, i, arr) => (
            <span key={i} className="flex shrink-0 items-center gap-1">
              {i > 0 && <IconChevronRight className="size-3.5 text-[#3a3a3a]" />}
              <button
                onClick={() => guard(() => go(crumbs.slice(0, i).join("/")))}
                aria-current={i === arr.length - 1 ? "page" : undefined}
                className={`rounded px-1.5 py-0.5 transition-colors ${i === arr.length - 1 ? "text-foreground" : "text-muted hover:bg-[#161616] hover:text-foreground"}`}
              >
                {p}
              </button>
            </span>
          ))}
        </nav>
        <div className="ms-auto flex shrink-0 gap-2">
          {canEdit && (
          <>
          <Hint label="Nuevo archivo">
            <Button size="sm" variant="ghost" onPress={() => startCreate("file")}>
              <IconFilePlus /> Archivo
            </Button>
          </Hint>
          <Hint label="Nueva carpeta">
            <Button size="sm" variant="ghost" onPress={() => startCreate("dir")}>
              <IconFolderPlus /> Carpeta
            </Button>
          </Hint>
          <Hint label="Subir archivos" sc={SC.upload}>
            <Button size="sm" variant="secondary" onPress={() => picker.current?.click()} aria-keyshortcuts={SC.upload.aria}>
              <IconUpload /> Subir
            </Button>
          </Hint>
          </>
          )}
          <input
            ref={picker}
            type="file"
            multiple
            className="sr-only"
            tabIndex={-1}
            onChange={(e) => {
              const fs = [...(e.target.files ?? [])];
              e.target.value = "";
              if (fs.length) void upload(fs);
            }}
          />
        </div>
      </motion.div>

      <motion.div variants={stagger.item} className={`grid min-h-0 flex-1 grid-rows-[minmax(0,1fr)] gap-4 ${loc.file ? "grid-cols-[minmax(340px,2fr)_minmax(0,3fr)]" : "grid-cols-1"}`}>
        <section
          className={`relative flex h-full min-h-0 flex-col overflow-hidden rounded-xl border bg-surface transition-colors ${drag ? "border-accent" : "border-line"}`}
          onDragOver={(e) => {
            if (!canEdit || !e.dataTransfer.types.includes("Files")) return;
            e.preventDefault();
            setDrag(true);
          }}
          onDragLeave={(e) => !e.currentTarget.contains(e.relatedTarget as Node) && setDrag(false)}
          onDrop={(e) => {
            e.preventDefault();
            setDrag(false);
            if (!canEdit) return;
            const fs: File[] = [];
            let folders = 0;
            for (const it of [...e.dataTransfer.items]) {
              const en = it.webkitGetAsEntry?.();
              if (en?.isDirectory) folders++;
              else {
                const f = it.getAsFile();
                if (f) fs.push(f);
              }
            }
            if (folders) toast.warning("Las carpetas no se suben", { description: "Comprímela en .zip o sube sus archivos." });
            if (fs.length) void upload(fs);
          }}
          onContextMenu={(e) => {
            e.preventDefault();
            setMenu({ x: e.clientX, y: e.clientY, e: null });
          }}
        >
          <div className={`grid shrink-0 ${cols} gap-3 border-b border-line px-4 py-2.5 text-xs text-subtle`}>
            <Check
              on={allPicked}
              partial={!allPicked && chosen.length > 0}
              show={showChecks}
              label={allPicked ? "Quitar la selección" : "Seleccionar todo"}
              onToggle={() => setPicked(allPicked ? new Set() : new Set(items.map((x) => x.name)))}
            />
            {sortBtn("name", "Nombre")}
            {sortBtn("size", "Tamaño", true)}
            {sortBtn("mod", "Modificado")}
            <span />
          </div>
          <div
            ref={listRef}
            tabIndex={0}
            role="listbox"
            aria-multiselectable
            aria-label={`Contenido de /${dir}`}
            onClick={(e) => {
              const t = e.target as HTMLElement;
              if (t === e.currentTarget || t.tagName === "UL") setPicked(new Set());
            }}
            className="min-h-0 flex-1 overflow-y-auto outline-none"
          >
            {err ? (
              <div className="flex flex-col items-center gap-3 py-14 text-center text-[13px]">
                <span className="text-danger">{err}</span>
                {dir && (
                  <Button size="sm" variant="secondary" onPress={() => go("")}>
                    Ir a la carpeta del servidor
                  </Button>
                )}
              </div>
            ) : !list ? (
              <p className="py-14 text-center text-[13px] text-subtle">Leyendo la carpeta…</p>
            ) : (
              <ul>
                {dir && (
                  <li>
                    <button onClick={() => guard(() => go(parent(dir)))} className="flex h-10 w-full items-center gap-3 px-4 text-left font-mono text-[13px] text-muted hover:bg-[#141414]">
                      <span className="w-4 shrink-0" />
                      <IconFolder className="size-4 text-subtle" /> ..
                    </button>
                  </li>
                )}
                {items.map((n) => {
                  const p = join(dir, n.name);
                  const on = loc.file === p;
                  const isSel = sel === n.name;
                  const isPicked = picked.has(n.name);
                  const isCut = !!clip?.move && clip.from === dir && clip.names.includes(n.name);
                  if (renaming?.name === n.name)
                    return (
                      <li key={`r-${n.name}`} className={`grid h-10 ${cols} items-center gap-3 bg-[#171717] px-4 text-[13px]`}>
                        <span />
                        <span className="col-span-4 flex min-w-0 items-center gap-3">
                          {iconFor(n)}
                          <input
                            autoFocus
                            value={renaming.draft}
                            onChange={(e) => setRenaming({ ...renaming, draft: e.target.value })}
                            onFocus={(e) => {
                              const dot = renaming.draft.lastIndexOf(".");
                              e.currentTarget.setSelectionRange(0, n.dir || dot <= 0 ? renaming.draft.length : dot);
                            }}
                            onBlur={() => void commitRename()}
                            onKeyDown={(e) => {
                              if (e.key === "Enter") void commitRename();
                              if (e.key === "Escape") setRenaming(null);
                            }}
                            aria-label={renaming.create ? "Nombre" : `Nuevo nombre para ${n.name}`}
                            className="h-7 min-w-0 flex-1 rounded border border-accent bg-[#0f0f0f] px-2 font-mono text-[13px] outline-none"
                          />
                        </span>
                      </li>
                    );
                  return (
                    <li
                      key={n.name}
                      role="option"
                      aria-selected={isPicked}
                      onClick={(ev) => (COARSE && !picked.size ? open(n) : pick(n, ev))}
                      onDoubleClick={() => open(n)}
                      onContextMenu={(e) => {
                        e.preventDefault();
                        e.stopPropagation();
                        if (!picked.has(n.name)) {
                          setPicked(new Set([n.name]));
                          anchor.current = n.name;
                        }
                        setSel(n.name);
                        setMenu({ x: e.clientX, y: e.clientY, e: n });
                      }}
                      className={`group grid h-10 ${cols} cursor-default items-center gap-3 px-4 text-[13px] select-none ${isPicked ? "bg-[#3987e5]/12" : on ? "bg-[#171717]" : "hover:bg-[#141414]"} ${isSel ? "shadow-[inset_2px_0_0_#3987e5]" : ""} ${isCut ? "opacity-50" : ""}`}
                    >
                      <Check on={isPicked} show={showChecks} label={`Seleccionar ${n.name}`} onToggle={() => toggle(n)} />
                      <button type="button" onFocus={() => setSel(n.name)} className="flex min-w-0 items-center gap-3 text-left outline-none">
                        {iconFor(n)}
                        <span className={`truncate font-mono ${on ? "text-foreground" : ""} ${!n.dir && !n.text ? "text-muted" : ""}`}>{n.name}</span>
                        {n.link && <IconExternalLink className="size-3 shrink-0 text-subtle" aria-label="Enlace" />}
                        {pending.includes(p) && <span className="shrink-0 text-[11px] text-warning">al reiniciar</span>}
                      </button>
                      <span className="num text-right text-xs text-subtle">{n.dir ? `${n.items ?? 0} ${n.items === 1 ? "elemento" : "elementos"}` : size(n.size)}</span>
                      <span className="truncate text-xs text-subtle" title={full(n.mod)}>
                        {when(n.mod)}
                      </span>
                      <button
                        type="button"
                        aria-label={`Opciones de ${n.name}`}
                        onDoubleClick={(e) => e.stopPropagation()}
                        onClick={(e) => {
                          e.stopPropagation();
                          const r = e.currentTarget.getBoundingClientRect();
                          if (!picked.has(n.name)) {
                            setPicked(new Set([n.name]));
                            anchor.current = n.name;
                          }
                          setSel(n.name);
                          setMenu({ x: r.right - 224, y: r.bottom + 4, e: n });
                        }}
                        className="grid size-7 place-items-center rounded-md text-subtle opacity-0 transition group-hover:opacity-100 hover:bg-[#1f1f1f] hover:text-foreground focus-visible:opacity-100"
                      >
                        <IconDots className="size-4" />
                      </button>
                    </li>
                  );
                })}
                {items.length === 0 && <li className="py-14 text-center text-[13px] text-subtle">Carpeta vacía</li>}
              </ul>
            )}
          </div>
          <AnimatePresence>
            {ups.length > 0 && (
              <motion.div initial={{ opacity: 0, height: 0 }} animate={{ opacity: 1, height: "auto" }} exit={{ opacity: 0, height: 0 }} className="shrink-0 border-t border-line px-4 py-2">
                {ups.map((u) => (
                  <div key={u.id} className="flex items-center gap-3 py-1 text-xs text-muted">
                    <Spinner size="sm" className="size-3" />
                    <span className="truncate font-mono">{u.name}</span>
                    <span className="h-1 flex-1 overflow-hidden rounded-full bg-[#1f1f1f]">
                      <span className="block h-full bg-accent transition-[width]" style={{ width: `${u.p * 100}%` }} />
                    </span>
                    <span className="num w-10 text-right">{u.p < 1 ? `${Math.round(u.p * 100)}%` : "…"}</span>
                  </div>
                ))}
              </motion.div>
            )}
          </AnimatePresence>
          <AnimatePresence initial={false}>
            {(clip || pasting) && (
              <motion.div
                initial={{ opacity: 0, height: 0 }}
                animate={{ opacity: 1, height: "auto" }}
                exit={{ opacity: 0, height: 0 }}
                transition={{ duration: 0.2, ease: EASE }}
                className="shrink-0 overflow-hidden border-t border-line bg-[#101010]"
              >
                <div className="flex h-11 items-center gap-3 px-4 text-xs">
                  {pasting ? (
                    <>
                      <Spinner size="sm" className="size-3" />
                      <span className="text-muted">{pasting.move ? "Moviendo" : "Copiando"}</span>
                      {pasting.detail && <span className="num text-subtle">{pasting.detail}</span>}
                    </>
                  ) : (
                    clip && (
                      <>
                        {clip.move ? <IconScissors className="size-3.5 shrink-0 text-subtle" /> : <IconCopy className="size-3.5 shrink-0 text-subtle" />}
                        <span className="min-w-0 truncate text-muted">
                          <span className={clip.names.length === 1 ? "font-mono text-foreground" : "text-foreground"}>{nameOf(clip.names)}</span> {clip.move ? "para mover" : "copiado"} desde /{clip.from}
                        </span>
                        {clip.move && online && <span className="shrink-0 text-warning">Apaga el servidor para moverlo</span>}
                        <span className="ms-auto flex shrink-0 gap-1.5">
                          <Hint label={`Pegar en /${dir}`} sc={SC.paste}>
                            <Button size="sm" variant="secondary" isDisabled={pasteBlocked || !canEdit} onPress={() => void paste()} aria-keyshortcuts={SC.paste.aria}>
                              <IconClipboard /> Pegar aquí
                            </Button>
                          </Hint>
                          <Button size="sm" variant="ghost" onPress={() => setClip(null)}>
                            Vaciar
                          </Button>
                        </span>
                      </>
                    )
                  )}
                </div>
              </motion.div>
            )}
          </AnimatePresence>
          <footer className="flex h-11 shrink-0 items-center gap-3 border-t border-line px-4 text-xs text-subtle">
            {chosen.length > 0 ? (
              <>
                <span className="text-muted">
                  <span className="num">{chosen.length}</span> {chosen.length === 1 ? "seleccionado" : "seleccionados"}
                </span>
                <span className="ms-auto flex gap-1">
                  <Hint label="Copiar" sc={SC.copy}>
                    <Button size="sm" variant="ghost" isIconOnly aria-label="Copiar" aria-keyshortcuts={SC.copy.aria} onPress={() => toClip(chosen, false)}>
                      <IconCopy />
                    </Button>
                  </Hint>
                  {canEdit && canDel && (
                  <Hint label={online ? "Cortar · apaga el servidor para mover" : "Cortar"} sc={SC.cut}>
                    <Button size="sm" variant="ghost" isIconOnly aria-label="Cortar" aria-keyshortcuts={SC.cut.aria} isDisabled={online} onPress={() => toClip(chosen, true)}>
                      <IconScissors />
                    </Button>
                  </Hint>
                  )}
                  {canEdit && (
                  <>
                  <Hint label="Duplicar" sc={SC.dup}>
                    <Button size="sm" variant="ghost" isIconOnly aria-label="Duplicar" aria-keyshortcuts={SC.dup.aria} isDisabled={!!pasting} onPress={() => duplicate(chosen)}>
                      <IconCopyPlus />
                    </Button>
                  </Hint>
                  <Hint label="Transferir a otro servidor">
                    <Button size="sm" variant="ghost" isIconOnly aria-label="Transferir a otro servidor" onPress={() => setXfer(chosen.map((x) => x.name))}>
                      <IconSend />
                    </Button>
                  </Hint>
                  </>
                  )}
                  {canEdit && (
                  <Hint label="Comprimir">
                    <Button size="sm" variant="ghost" isIconOnly aria-label="Comprimir" onPress={() => setZip({ dir, names: chosen.map((x) => x.name), server: info.name })}>
                      <IconFileZip />
                    </Button>
                  </Hint>
                  )}
                  {canDel && (
                  <Hint label="Eliminar" sc={SC.del}>
                    <Button size="sm" variant="ghost" isIconOnly aria-label="Eliminar" aria-keyshortcuts={SC.del.aria} onPress={() => setDel(chosen)}>
                      <IconTrash />
                    </Button>
                  </Hint>
                  )}
                  <Hint label="Quitar la selección" sc={SC.close}>
                    <Button size="sm" variant="ghost" isIconOnly aria-label="Quitar la selección" onPress={() => setPicked(new Set())}>
                      <IconX />
                    </Button>
                  </Hint>
                </span>
              </>
            ) : (
              <>
                <span>
                  <span className="num">{list?.entries.length ?? 0}</span> elementos
                </span>
                {list && list.entries.some((e) => !e.dir) && <span className="num">{size(list.entries.reduce((a, e) => a + (e.dir ? 0 : e.size), 0))}</span>}
              </>
            )}
            {drag && <span className="ms-auto text-accent-text">Suelta para subir a /{dir}</span>}
          </footer>
        </section>
        <AnimatePresence mode="wait">
          {loc.file && (
            <Editor
              key={`${loc.file}-${loc.hist}`}
              path={loc.file}
              startHist={loc.hist}
              onClose={() => guard(() => go(dir))}
              onDirty={onDirty}
              readOnly={!canEdit}
              onSaved={() => void load()}
            />
          )}
        </AnimatePresence>
      </motion.div>

      <AnimatePresence>{menu && <ContextMenu at={menu} items={menuItems(menu.e)} onAction={(id) => onMenu(id, menu.e)} onClose={() => setMenu(null)} />}</AnimatePresence>

      <AnimatePresence>
        {pending.length > 0 && state === "online" && (
          <motion.div
            initial={{ y: 24, opacity: 0, x: "-50%" }}
            animate={{ y: 0, opacity: 1, x: "-50%" }}
            exit={{ y: 24, opacity: 0, x: "-50%" }}
            transition={{ duration: 0.28, ease: EASE }}
            className="fixed bottom-6 left-[calc(50%+124px)] z-30 flex items-center gap-4 rounded-xl border border-line-strong bg-[#161616] py-2 pr-2 pl-4 text-[13px] whitespace-nowrap shadow-[0_16px_40px_-12px_rgb(0_0_0/0.9)]"
          >
            <span title={pending.join("\n")}>
              <span className="num">{pending.length}</span> {pending.length === 1 ? "archivo cambiado se aplica" : "archivos cambiados se aplican"} al reiniciar
            </span>
            <Button size="sm" variant="primary" onPress={restart}>
              <IconRefresh /> Reiniciar ahora
            </Button>
          </motion.div>
        )}
      </AnimatePresence>

      <TransferModal
        from={info}
        dir={dir}
        names={xfer ?? []}
        online={online}
        open={!!xfer}
        onClose={() => setXfer(null)}
        onDone={(moved) => {
          if (moved) setPicked(new Set());
          void load();
        }}
      />
      <CompressDialog x={zip} base={base} onClose={() => setZip(null)} onDone={() => void load()} />
      <AlertDialog.Backdrop isOpen={!!del} onOpenChange={(v) => !v && setDel(null)}>
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[420px]">
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>¿Eliminar {del && (del.length === 1 ? del[0].name : `${del.length} elementos`)}?</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body>
              <p className="text-sm text-muted">
                {!del ? null : del.length > 1 ? "Se mueven a la papelera y se pueden devolver." : del[0].dir ? `Se mueve la carpeta con sus ${del[0].items ?? 0} elementos a la papelera. Se puede devolver durante 7 días.` : "Se mueve el archivo a la papelera. Se puede devolver durante 7 días."}
              </p>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                Cancelar
              </Button>
              <Button slot="close" variant="danger" onPress={() => del && void remove(del)}>
                Eliminar
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>

      <AlertDialog.Backdrop isOpen={!!leave} onOpenChange={(v) => !v && setLeave(null)}>
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[420px]">
            <AlertDialog.Header>
              <AlertDialog.Icon status="warning" />
              <AlertDialog.Heading>Hay cambios sin guardar</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body>
              <p className="text-sm text-muted">Si sigues, se pierden los cambios de {baseName(loc.file)}.</p>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                Seguir editando
              </Button>
              <Button
                slot="close"
                variant="danger"
                onPress={() => {
                  dirty.current = false;
                  leave?.();
                }}
              >
                Descartar y salir
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </motion.div>
  );
}
