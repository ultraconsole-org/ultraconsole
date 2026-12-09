import { Button, Dropdown, Label, SearchField, Spinner, ToggleButton, ToggleButtonGroup, toast, type Key } from "@heroui/react";
import { IconAlertTriangle, IconArrowUpCircle, IconDots, IconExternalLink, IconFileText, IconFolder, IconRefresh, IconTrash, IconUpload, IconWorldWww } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useCallback, useEffect, useRef, useState } from "react";
import { EASE } from "../../ui";
import { api, messageOf } from "../api";
import { Dot, Page, PageHeader, Toggle, stagger } from "../common";
import { navigate } from "../router";
import { ago, useServer } from "../server";
import { useCan } from "../team";
import { upload } from "../setup/data";

type Update = { version: string; source: string; page?: string; download: boolean };
type Plugin = {
  id: string;
  file: string;
  name: string;
  version: string;
  authors?: string[];
  desc?: string;
  website?: string;
  kind: string;
  folia: boolean;
  enabled: boolean;
  state: "running" | "failed" | "disabled" | "off" | "starting" | "pending" | "unknown";
  error?: string;
  warn?: string;
  missing?: string[];
  pending?: "enable" | "disable" | "install" | "update" | "delete";
  next?: string;
  size: number;
  config?: string;
  update?: Update;
};
type Res = { supported: boolean; reason?: string; platform: string; software: string; version: string; online: boolean; plugins: Plugin[]; checked?: number };
type Stage = { key: string; label: string; state: string; detail?: string };
type Job = { id: string; stages: Stage[]; done: boolean; error?: string; result?: Record<string, unknown> };

type F = "all" | "on" | "off" | "issues";

const PAL = ["#3987E5", "#199E70", "#F2B72C", "#D95926", "#8EB8F2", "#5FD1A8", "#C77DFF", "#E5484D"];
function colorOf(name: string) {
  let h = 0;
  for (const c of name) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  return PAL[h % PAL.length];
}
function size(b: number) {
  if (b >= 1 << 20) return `${(b / (1 << 20)).toFixed(1)} MB`;
  return `${Math.max(1, Math.round(b / 1024))} KB`;
}
const needsCare = (p: Plugin) => !!(p.error || p.warn || p.missing?.length || p.update);

const STATE: Record<Plugin["state"], { label: string; cls: string }> = {
  running: { label: "Activo", cls: "text-success" },
  failed: { label: "No cargó", cls: "text-danger" },
  disabled: { label: "Desactivado", cls: "text-subtle" },
  off: { label: "Servidor apagado", cls: "text-subtle" },
  starting: { label: "Cargando…", cls: "text-muted" },
  pending: { label: "Al reiniciar", cls: "text-warning" },
  unknown: { label: "Sin confirmar", cls: "text-subtle" },
};
const PENDING: Record<string, string> = {
  enable: "Se activa al reiniciar",
  disable: "Se desactiva al reiniciar",
  install: "Se carga al reiniciar",
  update: "La versión nueva se carga al reiniciar",
  delete: "Se elimina al reiniciar",
  rename: "Se renombra al reiniciar",
};

async function pollJob(id: string, onTick?: (j: Job) => void): Promise<Job> {
  for (;;) {
    try {
      const j = await api.get<Job>(`/api/jobs/${encodeURIComponent(id)}`);
      onTick?.(j);
      if (j.done) return j;
    } catch {
      /* se reintenta */
    }
    await new Promise((r) => setTimeout(r, 800));
  }
}

/** Revisa en el navegador antes de subir; el panel vuelve a revisar todo al instalar. */
async function looksLikeJar(f: File) {
  if (!f.name.toLowerCase().endsWith(".jar")) return "Solo se aceptan archivos .jar.";
  if (f.size > 64 << 20) return "El .jar pasa de 64 MB.";
  const head = new Uint8Array(await f.slice(0, 4).arrayBuffer());
  if (head[0] !== 0x50 || head[1] !== 0x4b || head[2] !== 0x03 || head[3] !== 0x04) return "Ese archivo no es un .jar de verdad.";
  return null;
}

function PluginCard({ p, busy, onToggle, onUpdate, onDelete, readOnly }: { p: Plugin; busy: boolean; onToggle: (v: boolean) => void; onUpdate: () => void; onDelete: () => void; readOnly?: boolean }) {
  const color = colorOf(p.name);
  const alert = p.error ?? p.warn ?? (p.missing?.length ? `Necesita ${p.missing.join(", ")}, que no está instalado o está desactivado.` : null);
  const st = STATE[p.state];
  return (
    <motion.article
      layout
      initial={{ opacity: 0, scale: 0.98 }}
      animate={{ opacity: 1, scale: 1 }}
      exit={{ opacity: 0, scale: 0.98 }}
      transition={{ duration: 0.22, ease: EASE }}
      className={`flex flex-col rounded-xl border bg-surface p-4 transition-colors ${p.state === "failed" || p.warn ? "border-[#e5484d]/35" : "border-line hover:border-line-strong"}`}
    >
      <div className="flex items-start gap-3">
        <span className="grid size-10 shrink-0 place-items-center rounded-lg font-mono text-[15px] font-semibold" style={{ background: `color-mix(in srgb, ${color} 16%, #111)`, color }}>
          {p.name[0]?.toUpperCase()}
        </span>
        <div className="min-w-0 flex-1">
          <p className={`truncate text-[14px] font-semibold ${p.enabled ? "" : "text-muted"}`}>{p.name}</p>
          <p className="truncate text-xs text-subtle">
            <span className="font-mono">{p.version || "sin versión"}</span>
            {p.authors?.length ? ` · ${p.authors.join(", ")}` : ""}
          </p>
        </div>
        <Toggle label={`Activar ${p.name}`} on={p.enabled} onChange={onToggle} disabled={busy || readOnly} />
      </div>
      <p className="mt-3 line-clamp-2 min-h-[2.5em] text-[13px] text-muted">{p.desc || <span className="text-subtle">{p.file}</span>}</p>
      {alert && (
        <p className="mt-3 flex items-start gap-2 rounded-md bg-[#e5484d]/[0.08] px-2.5 py-1.5 text-xs text-[#f0a8aa]">
          <IconAlertTriangle className="mt-px size-3.5 shrink-0" /> <span className="line-clamp-3">{alert}</span>
        </p>
      )}
      {p.pending && <p className="mt-3 text-xs text-warning">{p.pending === "update" && p.next ? `Se actualiza a ${p.next} al reiniciar` : PENDING[p.pending]}</p>}
      <span className="flex-1" />
      <div className="mt-4 flex items-center gap-2 border-t border-line pt-3">
        {busy ? (
          <span className="flex items-center gap-1.5 text-xs text-muted">
            <Spinner size="sm" className="size-3" /> Actualizando
          </span>
        ) : p.update ? (
          p.update.download && !readOnly ? (
            <button onClick={onUpdate} className="flex items-center gap-1.5 text-xs text-accent-text hover:underline">
              <IconArrowUpCircle className="size-3.5" /> Actualizar a {p.update.version}
            </button>
          ) : (
            <a href={p.update.page} target="_blank" rel="noreferrer" className="flex items-center gap-1.5 text-xs text-accent-text hover:underline">
              <IconExternalLink className="size-3.5" /> {p.update.version} en {p.update.source}
            </a>
          )
        ) : (
          <span className={`text-xs ${st.cls}`}>{st.label}</span>
        )}
        {p.folia && <span className="text-[11px] text-subtle">Folia</span>}
        <span className="num ms-auto text-xs text-subtle">{size(p.size)}</span>
        <Dropdown>
          <Dropdown.Trigger aria-label={`Más opciones de ${p.name}`} className="grid size-7 place-items-center rounded-md text-subtle transition-colors hover:bg-[#1a1a1a] hover:text-foreground">
            <IconDots className="size-4" />
          </Dropdown.Trigger>
          <Dropdown.Popover className="min-w-52">
            <Dropdown.Menu
              onAction={(k) => {
                if (k === "update") onUpdate();
                if (k === "page" && p.update?.page) window.open(p.update.page, "_blank", "noreferrer");
                if (k === "web" && p.website) window.open(p.website, "_blank", "noreferrer");
                if (k === "folder") navigate("/archivos");
                if (k === "log") navigate("/registros");
                if (k === "delete") onDelete();
              }}
            >
              {p.update?.download && !readOnly ? (
                <Dropdown.Item id="update" textValue="Actualizar">
                  <IconArrowUpCircle className="size-4 text-accent-text" />
                  <Label>Actualizar a {p.update.version}</Label>
                </Dropdown.Item>
              ) : null}
              {p.update?.page ? (
                <Dropdown.Item id="page" textValue="Ver en la tienda">
                  <IconExternalLink className="size-4 text-muted" />
                  <Label>Ver en {p.update.source}</Label>
                </Dropdown.Item>
              ) : null}
              {p.website ? (
                <Dropdown.Item id="web" textValue="Sitio del plugin">
                  <IconWorldWww className="size-4 text-muted" />
                  <Label>Sitio del plugin</Label>
                </Dropdown.Item>
              ) : null}
              {p.config ? (
                <Dropdown.Item id="folder" textValue="Abrir carpeta">
                  <IconFolder className="size-4 text-muted" />
                  <Label>Abrir carpeta de configuración</Label>
                </Dropdown.Item>
              ) : null}
              <Dropdown.Item id="log" textValue="Ver registro">
                <IconFileText className="size-4 text-muted" />
                <Label>Ver en registros</Label>
              </Dropdown.Item>
              {!readOnly ? (
                <Dropdown.Item id="delete" textValue="Eliminar" variant="danger">
                  <IconTrash className="size-4 text-danger" />
                  <Label>Eliminar</Label>
                </Dropdown.Item>
              ) : null}
            </Dropdown.Menu>
          </Dropdown.Popover>
        </Dropdown>
      </div>
    </motion.article>
  );
}

export function Plugins() {
  const { info, state, restart } = useServer();
  const can = useCan(info.id);
  const canEdit = can("plugins.edit");
  const base = `/api/servers/${encodeURIComponent(info.id)}/plugins`;
  const [data, setData] = useState<Res | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [f, setF] = useState<Set<Key>>(new Set(["all"]));
  const [q, setQ] = useState("");
  const [drag, setDrag] = useState(false);
  const [up, setUp] = useState<{ name: string; p: number } | null>(null);
  const [check, setCheck] = useState<string | null>(null);
  const [updating, setUpdating] = useState<Set<string>>(new Set());
  // Lo que se cambió desde esta pantalla, para poder deshacerlo antes de reiniciar.
  const toggled = useRef(new Map<string, boolean>());
  const sel = [...f][0] as F;

  const load = useCallback(async () => {
    try {
      setData(await api.get<Res>(base));
      setErr(null);
    } catch (e) {
      setErr(messageOf(e));
    }
  }, [base]);
  useEffect(() => {
    void load();
    const t = window.setInterval(load, 10_000);
    return () => clearInterval(t);
  }, [load, state]);

  const plugins = data?.plugins ?? [];
  const list = plugins.filter((p) => {
    if (sel === "on" && !p.enabled) return false;
    if (sel === "off" && p.enabled) return false;
    if (sel === "issues" && !needsCare(p)) return false;
    const s = q.toLowerCase();
    return p.name.toLowerCase().includes(s) || p.file.toLowerCase().includes(s);
  });
  const pending = plugins.filter((p) => p.pending);
  const updates = plugins.filter((p) => p.update).length;
  const active = data?.online ? plugins.filter((p) => p.state === "running").length : plugins.filter((p) => p.enabled).length;

  const toggle = async (p: Plugin, on: boolean) => {
    setData((d) => d && { ...d, plugins: d.plugins.map((x) => (x.id === p.id ? { ...x, enabled: on } : x)) });
    try {
      await api.post(`${base}/${encodeURIComponent(p.id)}/toggle`, { on });
      if (toggled.current.has(p.id)) toggled.current.delete(p.id);
      else toggled.current.set(p.id, !on);
      if (!data?.online) toast(`${p.name} ${on ? "activado" : "desactivado"}`, { description: "Se aplica al encender el servidor." });
    } catch (e) {
      toast.danger(`No se pudo ${on ? "activar" : "desactivar"} ${p.name}`, { description: messageOf(e) });
    }
    void load();
  };
  const undo = async () => {
    const back = [...toggled.current.entries()];
    toggled.current.clear();
    try {
      await api.post(`${base}/unstage`, { plugin: "" });
    } catch (e) {
      toast.danger("No se pudo deshacer", { description: messageOf(e) });
    }
    for (const [id, on] of back) {
      try {
        await api.post(`${base}/${encodeURIComponent(id)}/toggle`, { on });
      } catch (e) {
        toast.danger("No se pudo deshacer", { description: messageOf(e) });
      }
    }
    void load();
  };
  const remove = async (p: Plugin) => {
    try {
      const r = await api.del<{ trash: string; staged: boolean }>(`${base}/${encodeURIComponent(p.id)}`);
      toggled.current.delete(p.id);
      toast(r.staged ? `${p.name} se elimina al reiniciar` : `${p.file} movido a la papelera`, {
        description: r.staged ? "Está cargado: se quita con el servidor apagado y queda en la papelera." : undefined,
        actionProps: {
          children: "Deshacer",
          onPress: async () => {
            try {
              if (r.staged) await api.post(`${base}/unstage`, { plugin: p.id });
              else await api.post(`${base}/restore`, { trash: r.trash });
              toast.success(`${p.name} devuelto`);
            } catch (e) {
              toast.danger("No se pudo devolver", { description: messageOf(e) });
            }
            void load();
          },
        },
      });
    } catch (e) {
      toast.danger(`No se eliminó ${p.name}`, { description: messageOf(e) });
    }
    void load();
  };
  const update = async (p: Plugin) => {
    setUpdating((s) => new Set(s).add(p.id));
    try {
      const { job } = await api.post<{ job: string }>(`${base}/${encodeURIComponent(p.id)}/update`, {});
      const j = await pollJob(job);
      if (j.error) toast.danger(`No se actualizó ${p.name}`, { description: j.error });
      else if (j.result?.staged) toast.success(`${p.name} ${String(j.result?.version ?? p.update?.version)} descargado`, { description: "Reemplaza a la versión actual al reiniciar; la anterior queda en la papelera." });
      else toast.success(`${p.name} ${String(j.result?.version ?? p.update?.version)} instalado`, { description: "La versión anterior quedó en la papelera." });
    } catch (e) {
      toast.danger(`No se actualizó ${p.name}`, { description: messageOf(e) });
    }
    setUpdating((s) => {
      const n = new Set(s);
      n.delete(p.id);
      return n;
    });
    void load();
  };
  const runCheck = async () => {
    setCheck("Empezando");
    try {
      const { job } = await api.post<{ job: string }>(`${base}/check`, {});
      const j = await pollJob(job, (x) => {
        const s = x.stages.find((s) => s.state === "run");
        if (s) setCheck(`${s.label}${s.detail ? ` · ${s.detail}` : ""}`);
      });
      if (j.error) toast.danger("No se pudo buscar", { description: j.error });
      else {
        const n = Number(j.result?.updates ?? 0);
        toast.success(n ? `${n} ${n === 1 ? "plugin tiene" : "plugins tienen"} versión nueva` : "Todo al día", { description: j.stages.map((s) => `${s.label}: ${s.detail ?? "—"}`).join(" · ") });
      }
    } catch (e) {
      toast.danger("No se pudo buscar", { description: messageOf(e) });
    }
    setCheck(null);
    void load();
  };
  const install = async (files: File[]) => {
    for (const file of files) {
      const bad = await looksLikeJar(file);
      if (bad) {
        toast.danger(`${file.name} no se subió`, { description: bad });
        continue;
      }
      setUp({ name: file.name, p: 0 });
      try {
        const u = await upload(file, ".jar", (p) => setUp({ name: file.name, p })).done;
        setUp({ name: file.name, p: 1 });
        const r = await api.post<{ name: string; version: string; replaced?: string; staged?: boolean }>(`${base}/install`, { upload: u.id, name: file.name });
        const when = data?.online ? "Se carga al reiniciar." : "Se carga al encender el servidor.";
        toast.success(`${r.name} ${r.version} ${r.staged ? "listo" : "instalado"}`, {
          description: r.staged ? `Reemplaza a la ${r.replaced} al reiniciar; la anterior queda en la papelera.` : r.replaced ? `Reemplazó a la ${r.replaced} (quedó en la papelera). ${when}` : when,
        });
      } catch (e) {
        toast.danger(`${file.name} no se instaló`, { description: messageOf(e) });
      }
    }
    setUp(null);
    void load();
  };

  if (data && !data.supported) {
    return (
      <Page>
        <PageHeader title="Plugins" />
        <motion.div variants={stagger.item} className="flex flex-col items-center gap-2 rounded-xl border border-dashed border-line-strong px-6 py-14 text-center">
          <p className="text-[13.5px] font-medium">Este servidor no usa plugins</p>
          <p className="max-w-md text-[13px] text-muted">{data.reason}</p>
        </motion.div>
      </Page>
    );
  }

  return (
    <Page>
      <PageHeader
        title="Plugins"
        meta={
          data ? (
            <>
              <span>
                <span className="num text-foreground">{plugins.length}</span> instalados
              </span>
              <Dot />
              <span>
                <span className="num text-foreground">{active}</span> {data.online ? "cargados" : "activos"}
              </span>
              <Dot />
              {updates ? (
                <span className="text-accent-text">
                  {updates} {updates === 1 ? "actualización" : "actualizaciones"}
                </span>
              ) : data.checked ? (
                <span>Todo al día · revisado {ago(data.checked)}</span>
              ) : (
                <span>Sin revisar actualizaciones</span>
              )}
            </>
          ) : undefined
        }
      >
        <Button size="sm" variant="secondary" isDisabled={!data || !plugins.length || !!check} onPress={runCheck} className="min-w-[200px]">
          {check ? (
            <>
              <Spinner size="sm" className="size-3.5" /> <span className="max-w-[220px] truncate">{check}</span>
            </>
          ) : (
            <>
              <IconRefresh /> Buscar actualizaciones
            </>
          )}
        </Button>
      </PageHeader>

      {!data ? (
        <p className="py-16 text-center text-[13px] text-subtle">{err ? <span className="text-danger">{err}</span> : "Leyendo la carpeta de plugins…"}</p>
      ) : (
        <>
          {canEdit && (
          <motion.label
            variants={stagger.item}
            onDragOver={(e) => (e.preventDefault(), setDrag(true))}
            onDragLeave={() => setDrag(false)}
            onDrop={(e) => {
              e.preventDefault();
              setDrag(false);
              if (!up) void install([...e.dataTransfer.files]);
            }}
            className={`relative flex h-20 cursor-pointer items-center justify-center gap-3 overflow-hidden rounded-xl border border-dashed text-[13px] transition-colors ${up ? "pointer-events-none" : ""} ${drag ? "border-accent bg-accent/[0.06] text-foreground" : "border-line-strong text-muted hover:border-[#3a3a3a] hover:text-foreground"}`}
          >
            {up && <span className="absolute inset-y-0 left-0 bg-[#1d2a3b] transition-[width]" style={{ width: `${up.p * 100}%` }} />}
            <span className="relative flex items-center gap-3">
              {up ? (
                <>
                  <Spinner size="sm" className="size-3.5" /> {up.p < 1 ? `Subiendo ${up.name} · ${Math.round(up.p * 100)}%` : `Revisando ${up.name}`}
                </>
              ) : (
                <>
                  <IconUpload className="size-4" />
                  <span>
                    Arrastra un <span className="font-mono">.jar</span> o <span className="text-accent-text">elige un archivo</span>
                  </span>
                </>
              )}
            </span>
            <input
              type="file"
              accept=".jar,application/java-archive"
              multiple
              className="sr-only"
              onChange={(e) => {
                const fs = [...(e.target.files ?? [])];
                e.target.value = "";
                if (fs.length) void install(fs);
              }}
            />
          </motion.label>
          )}

          {plugins.length > 0 && (
            <motion.div variants={stagger.item} className="flex items-center justify-between gap-4">
              <ToggleButtonGroup size="sm" selectionMode="single" disallowEmptySelection selectedKeys={f} onSelectionChange={(k) => setF(new Set(k))} aria-label="Filtrar">
                <ToggleButton id="all">Todos</ToggleButton>
                <ToggleButton id="on">
                  <ToggleButtonGroup.Separator />
                  Activos
                </ToggleButton>
                <ToggleButton id="off">
                  <ToggleButtonGroup.Separator />
                  Desactivados
                </ToggleButton>
                <ToggleButton id="issues">
                  <ToggleButtonGroup.Separator />
                  Requieren atención
                </ToggleButton>
              </ToggleButtonGroup>
              <SearchField value={q} onChange={setQ} aria-label="Buscar plugin">
                <SearchField.Group>
                  <SearchField.SearchIcon />
                  <SearchField.Input className="w-[220px]" placeholder="Buscar plugin" />
                  <SearchField.ClearButton />
                </SearchField.Group>
              </SearchField>
            </motion.div>
          )}

          <motion.div variants={stagger.item} layout className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
            <AnimatePresence mode="popLayout" initial={false}>
              {list.map((p) => (
                <PluginCard key={p.id} p={p} readOnly={!canEdit} busy={updating.has(p.id)} onToggle={(v) => void toggle(p, v)} onUpdate={() => void update(p)} onDelete={() => void remove(p)} />
              ))}
            </AnimatePresence>
          </motion.div>
          {list.length === 0 && <p className="py-14 text-center text-[13px] text-subtle">{plugins.length ? "Ningún plugin coincide." : "Este servidor no tiene plugins."}</p>}
        </>
      )}

      <AnimatePresence>
        {pending.length > 0 && state === "online" && (
          <motion.div
            initial={{ y: 24, opacity: 0, x: "-50%" }}
            animate={{ y: 0, opacity: 1, x: "-50%" }}
            exit={{ y: 24, opacity: 0, x: "-50%" }}
            transition={{ duration: 0.28, ease: EASE }}
            className="fixed bottom-6 left-[calc(50%+124px)] z-30 flex items-center gap-4 rounded-xl border border-line-strong bg-[#161616] py-2 pr-2 pl-4 text-[13px] whitespace-nowrap shadow-[0_16px_40px_-12px_rgb(0_0_0/0.9)]"
          >
            <span>
              <span className="num">{pending.length}</span> {pending.length === 1 ? "cambio se aplica" : "cambios se aplican"} al reiniciar
            </span>
            {canEdit && (toggled.current.size > 0 || pending.some((p) => p.pending === "disable" || p.pending === "delete" || (p.pending === "update" && p.next))) && (
              <Button size="sm" variant="ghost" onPress={() => void undo()}>
                Deshacer
              </Button>
            )}
            {can("resumen.power") && (
              <Button size="sm" variant="primary" onPress={() => (toggled.current.clear(), restart())}>
                <IconRefresh /> Reiniciar ahora
              </Button>
            )}
          </motion.div>
        )}
      </AnimatePresence>
    </Page>
  );
}
