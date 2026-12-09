import { Button, SearchField, ToggleButton, ToggleButtonGroup, toast, type Key } from "@heroui/react";
import { IconAlertOctagon, IconChevronDown, IconChevronUp, IconDownload, IconFileText, IconFileZip } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useEffect, useMemo, useRef, useState } from "react";
import { api } from "../api";
import { EASE } from "../../ui";
import { stagger } from "../common";
import { parseLine, useServer, type Level } from "../server";

type LogFile = { id: string; name: string; group: "logs" | "crash"; size: string; when: string; errors: number; warns: number };
type ApiLog = { name: string; group: "logs" | "crash"; size: number; at: number; errors: number; warns: number };
type L = { t: string; level: Level; msg: string };

const kb = (n: number) => (n < 1024 ? `${n} B` : n < 1024 * 1024 ? `${Math.round(n / 1024)} KB` : `${(n / 1024 / 1024).toFixed(1)} MB`);
function when(at: number) {
  const d = new Date(at);
  const today = new Date();
  const days = Math.round((new Date(today.toDateString()).getTime() - new Date(d.toDateString()).getTime()) / 86_400_000);
  const hm = d.toLocaleTimeString("es", { hour: "2-digit", minute: "2-digit" });
  if (days === 0) return `Hoy, ${hm}`;
  if (days === 1) return `Ayer, ${hm}`;
  return d.toLocaleDateString("es", { day: "numeric", month: "short" }) + `, ${hm}`;
}
const base = (id: string) => `/api/servers/${encodeURIComponent(id)}/logs`;
const fileUrl = (id: string, f: Pick<LogFile, "group" | "name">) => `${base(id)}/${f.group}/${encodeURIComponent(f.name)}`;

/** Las líneas sin hora (trazas de error, informes de fallo) toman el nivel de la anterior. */
function toLines(raw: string[], crash: boolean): L[] {
  let prev: Level = "info";
  return raw.map((r) => {
    if (crash) {
      const level: Level = /Exception|Error|^Description:|^Caused by|^---- /.test(r) ? "error" : /^\s+at /.test(r) ? "warn" : "info";
      return { t: "", level, msg: r };
    }
    const l = parseLine(r);
    const timed = /^\[\d{2}:\d{2}:\d{2}/.test(r);
    if (!timed) return { t: "", level: l.level === "error" ? "error" : prev, msg: r };
    prev = l.level;
    return { t: l.t, level: l.level, msg: l.msg };
  });
}

function useFileLines(serverId: string, file: LogFile) {
  const [data, setData] = useState<{ lines: L[]; truncated: boolean; loaded: boolean; error?: string }>({ lines: [], truncated: false, loaded: false });
  useEffect(() => {
    let live = true;
    const load = () =>
      api
        .get<{ lines: string[]; truncated: boolean }>(fileUrl(serverId, file))
        .then((r) => live && setData({ lines: toLines(r.lines, file.group === "crash"), truncated: r.truncated, loaded: true }))
        .catch((e) => live && setData({ lines: [], truncated: false, loaded: true, error: e instanceof Error ? e.message : "No se pudo leer" }));
    void load();
    // latest.log sigue creciendo mientras el servidor está encendido.
    const t = file.name === "latest.log" ? window.setInterval(load, 10_000) : 0;
    return () => {
      live = false;
      clearInterval(t);
    };
  }, [serverId, file.group, file.name]);
  return data;
}

const CLS: Record<Level, string> = { info: "text-[#cfcfcf]", ok: "text-[#cfcfcf]", chat: "text-[#d6d5d0]", cmd: "", warn: "text-[#f3d68c]", error: "text-[#f0a8aa]" };
const TAG: Record<Level, string> = { info: "text-accent-text", ok: "text-success", chat: "text-[#b48ef2]", cmd: "", warn: "text-warning", error: "text-danger" };

function Viewer({ file }: { file: LogFile }) {
  const { info } = useServer();
  const data = useFileLines(info.id, file);
  const all = data.lines;
  const [f, setF] = useState<Set<Key>>(new Set(["all"]));
  const [q, setQ] = useState("");
  const [cur, setCur] = useState(-1);
  const ref = useRef<HTMLDivElement>(null);
  const sel = [...f][0] as string;
  const list = all.filter((l) => (sel === "all" || l.level === sel) && (!q || l.msg.toLowerCase().includes(q.toLowerCase())));
  const errIdx = list.map((l, i) => (l.level === "error" ? i : -1)).filter((i) => i >= 0);
  const jump = (dir: 1 | -1) => {
    if (!errIdx.length) return;
    const next = dir === 1 ? (errIdx.find((i) => i > cur) ?? errIdx[0]) : ([...errIdx].reverse().find((i) => i < cur) ?? errIdx[errIdx.length - 1]);
    setCur(next);
    ref.current?.querySelector(`[data-i="${next}"]`)?.scrollIntoView({ block: "center", behavior: "smooth" });
  };
  const crash = file.group === "crash";

  return (
    <motion.section
      key={file.id}
      initial={{ opacity: 0, y: 8 }}
      animate={{ opacity: 1, y: 0 }}
      exit={{ opacity: 0, y: -4 }}
      transition={{ duration: 0.22, ease: EASE }}
      className="flex min-h-0 flex-col overflow-hidden rounded-xl border border-line bg-[#0c0c0c]"
    >
      <header className="flex shrink-0 items-center gap-3 border-b border-line px-4 py-3">
        <div className="min-w-0">
          <p className="truncate font-mono text-[13px] font-medium">{file.name}</p>
          <p className="text-xs text-subtle">
            {file.size} · {data.loaded ? <><span className="num">{all.length}</span> {data.truncated ? "últimas líneas" : "líneas"}</> : "leyendo…"}
          </p>
        </div>
        <div className="ms-auto flex items-center gap-2">
          <span className="flex items-center rounded-md border border-line-strong">
            <span className="num flex items-center gap-1.5 px-2.5 text-xs text-danger">
              <IconAlertOctagon className="size-3.5" />
              {errIdx.length}
            </span>
            <button aria-label="Error anterior" onClick={() => jump(-1)} className="grid size-7 place-items-center border-l border-line-strong text-muted hover:text-foreground">
              <IconChevronUp className="size-4" />
            </button>
            <button aria-label="Error siguiente" onClick={() => jump(1)} className="grid size-7 place-items-center border-l border-line-strong text-muted hover:text-foreground">
              <IconChevronDown className="size-4" />
            </button>
          </span>
          <Button size="sm" variant="secondary" onPress={() => {
              const a = document.createElement("a");
              a.href = `${fileUrl(info.id, file)}?download=1`;
              a.download = file.name;
              a.click();
              toast(`Descargando ${file.name}`);
            }}>
            <IconDownload /> Descargar
          </Button>
        </div>
      </header>
      {!crash && (
        <div className="flex shrink-0 items-center gap-3 border-b border-line px-4 py-2">
          <ToggleButtonGroup size="sm" selectionMode="single" disallowEmptySelection selectedKeys={f} onSelectionChange={(k) => setF(new Set(k))} aria-label="Nivel">
            <ToggleButton id="all">Todo</ToggleButton>
            <ToggleButton id="warn">
              <ToggleButtonGroup.Separator />
              Avisos
            </ToggleButton>
            <ToggleButton id="error">
              <ToggleButtonGroup.Separator />
              Errores
            </ToggleButton>
            <ToggleButton id="chat">
              <ToggleButtonGroup.Separator />
              Chat
            </ToggleButton>
          </ToggleButtonGroup>
          <SearchField value={q} onChange={setQ} aria-label="Buscar en el registro" className="ms-auto">
            <SearchField.Group>
              <SearchField.SearchIcon />
              <SearchField.Input className="w-[220px]" placeholder="Buscar" />
              <SearchField.ClearButton />
            </SearchField.Group>
          </SearchField>
        </div>
      )}
      <div ref={ref} className="min-h-0 flex-1 overflow-auto py-2 font-mono text-[12.5px] leading-[1.75]">
        {list.map((l, i) => (
          <div key={i} data-i={i} className={`flex gap-3 px-4 transition-colors ${i === cur ? "bg-[#e5484d]/15" : l.level === "error" ? "bg-[#e5484d]/[0.05]" : ""}`}>
            <span className="w-8 shrink-0 text-right text-[#3f3f3c] select-none">{i + 1}</span>
            {!crash && <span className="shrink-0 text-[#55554f]">{l.t}</span>}
            {!crash && <span className={`w-[5ch] shrink-0 ${TAG[l.level]}`}>{l.level === "ok" ? "INFO" : l.level.toUpperCase()}</span>}
            <span className={`whitespace-pre ${CLS[l.level]}`}>{l.msg}</span>
          </div>
        ))}
        {list.length === 0 && <p className="py-16 text-center font-sans text-[13px] text-subtle">{!data.loaded ? "Leyendo…" : data.error ? data.error : all.length === 0 ? "El archivo está vacío." : "Ninguna línea coincide."}</p>}
      </div>
    </motion.section>
  );
}

export function Registros() {
  const { info, state } = useServer();
  const [api_, setApi] = useState<{ list: ApiLog[]; loaded: boolean; error?: string }>({ list: [], loaded: false });
  useEffect(() => {
    let live = true;
    const load = () =>
      api
        .get<ApiLog[]>(base(info.id))
        .then((list) => live && setApi({ list, loaded: true }))
        .catch((e) => live && setApi((x) => ({ ...x, loaded: true, error: e instanceof Error ? e.message : "No se pudieron leer los registros" })));
    void load();
    const t = window.setInterval(load, 30_000);
    return () => {
      live = false;
      clearInterval(t);
    };
  }, [info.id, state]);
  const FILES: LogFile[] = useMemo(
    () => api_.list.map((f) => ({ id: `${f.group}/${f.name}`, name: f.name, group: f.group, size: kb(f.size), when: when(f.at), errors: f.errors, warns: f.warns })),
    [api_.list],
  );
  const [cur, setCur] = useState("logs/latest.log");
  const file = FILES.find((f) => f.id === cur) ?? FILES[0];
  return (
    <motion.div className="flex h-[calc(100dvh-3.5rem)] flex-col gap-4 px-6 pt-5 pb-6" initial="initial" animate="animate" variants={stagger.container}>
      <motion.div variants={stagger.item} className="flex items-center gap-3">
        <h1 className="text-xl font-semibold tracking-tight">Registros</h1>
        <span className="text-[13px] text-subtle">{api_.loaded ? `${FILES.length} ${FILES.length === 1 ? "archivo" : "archivos"}` : ""}</span>
      </motion.div>
      <motion.div variants={stagger.item} className="grid min-h-0 flex-1 grid-cols-[300px_minmax(0,1fr)] gap-4">
        <nav className="flex min-h-0 flex-col gap-4 overflow-y-auto">
          {(["logs", "crash"] as const).filter((g) => FILES.some((f) => f.group === g)).map((g) => (
            <div key={g}>
              <p className="px-1 pb-2 text-xs text-subtle">{g === "logs" ? "Registros" : "Informes de fallo"}</p>
              <ul className="flex flex-col gap-1">
                {FILES.filter((f) => f.group === g).map((f) => {
                  const on = f.id === cur;
                  return (
                    <li key={f.id}>
                      <button onClick={() => setCur(f.id)} className={`relative flex w-full items-center gap-3 rounded-lg px-3 py-2.5 text-left ${on ? "" : "hover:bg-[#121212]"}`}>
                        {on && <motion.span layoutId="log-sel" className="absolute inset-0 rounded-lg border border-line-strong bg-[#151515]" transition={{ duration: 0.22, ease: EASE }} />}
                        <span className="relative">
                          {g === "crash" ? <IconAlertOctagon className="size-4 text-danger" /> : f.name.endsWith(".gz") ? <IconFileZip className="size-4 text-subtle" /> : <IconFileText className="size-4 text-accent-text" />}
                        </span>
                        <span className="relative min-w-0 flex-1">
                          <span className="block truncate font-mono text-[12.5px]">{f.name}</span>
                          <span className="block text-xs text-subtle">
                            {f.when} · {f.size}
                          </span>
                        </span>
                        <span className="relative flex flex-col items-end gap-0.5 text-[11px]">
                          {f.errors > 0 && <span className="num text-danger">{f.errors} E</span>}
                          {f.warns > 0 && <span className="num text-warning">{f.warns} W</span>}
                        </span>
                      </button>
                    </li>
                  );
                })}
              </ul>
            </div>
          ))}
        </nav>
        <AnimatePresence mode="wait" initial={false}>
          {file ? (
            <Viewer key={file.id} file={file} />
          ) : (
            <section key="none" className="grid place-items-center rounded-xl border border-line bg-[#0c0c0c] text-[13px] text-subtle">
              {!api_.loaded ? "Leyendo registros…" : api_.error ?? "Este servidor todavía no ha escrito registros."}
            </section>
          )}
        </AnimatePresence>
      </motion.div>
    </motion.div>
  );
}
