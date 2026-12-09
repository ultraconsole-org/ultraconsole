import { Button, Spinner, toast } from "@heroui/react";
import { IconAlertTriangle, IconCheck, IconCopy, IconExternalLink, IconX } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useCallback, useEffect, useRef, useState } from "react";
import { EASE } from "../../ui";
import { api, messageOf } from "../api";

type Info = { version: string; build: number; commit?: string; date?: string };
type Asset = { name: string; url: string; size: number; sha256: string };
type Change = { type: string; text: string; pr?: number };
type Check = { name: string; status: "ok" | "warn" | "fail" | "skipped"; summary: string; url?: string; report?: string };
type Manifest = Info & {
  channel: string;
  releaseUrl: string;
  runUrl?: string;
  attestation?: string;
  breaking?: string[];
  changes: Change[];
  notes?: string;
  assets: Record<string, Asset>;
  checks?: Check[];
};
type Step = { key: string; label: string; state: "pending" | "running" | "ok" | "failed" | "skipped"; detail?: string; frac?: number };
type Status = { id: string; kind: "update" | "rollback"; from: Info; to: Info; steps: Step[]; done: boolean; ok: boolean; error?: string; started: number; finished?: number };
type Entry = { id: string; kind: "update" | "rollback"; from: Info; to: Info; ok: boolean; error?: string; by?: string; at: number };
type View = {
  current: Info;
  dev: boolean;
  last?: { checked: number; manifest?: Manifest; available: boolean; error?: string };
  progress?: Status;
  history: Entry[];
  commands?: Commands | null;
  rollback: { available: boolean; command: string };
  repo: string;
};

const fmtInfo = (i: Info) => (i.build ? i.version : `${i.version} (desarrollo)`);
const fmtDate = (ms: number) => new Date(ms).toLocaleString("es", { dateStyle: "medium", timeStyle: "short" });
const ago = (ms: number) => {
  const m = Math.round((Date.now() - ms) / 60000);
  if (m < 1) return "hace un momento";
  if (m < 60) return `hace ${m} min`;
  const h = Math.round(m / 60);
  return h < 24 ? `hace ${h} h` : fmtDate(ms);
};

const CHANGE: Record<string, string> = { breaking: "Incompatible", security: "Seguridad", feature: "Nuevo", fix: "Corrección", perf: "Rendimiento", other: "Otros" };
const ORDER = ["breaking", "security", "feature", "fix", "perf", "other"];

function Row({ title, desc, children }: { title: React.ReactNode; desc?: React.ReactNode; children?: React.ReactNode }) {
  return (
    <div className="flex min-h-[68px] items-center justify-between gap-8 border-b border-line px-5 py-3.5 last:border-b-0">
      <div className="min-w-0">
        <div className="text-[13.5px]">{title}</div>
        {desc && <div className="mt-0.5 text-xs text-subtle">{desc}</div>}
      </div>
      {children}
    </div>
  );
}

function arch(m: Manifest) {
  // El de esta máquina no se sabe desde el navegador: amd64 es el habitual; se muestran todos.
  return Object.entries(m.assets).sort(([a], [b]) => a.localeCompare(b));
}

function Sha({ a }: { a: Asset }) {
  return (
    <div className="flex items-center gap-2">
      <span className="w-[88px] shrink-0 text-xs text-subtle">{a.name.replace(/^ultraconsole-/, "")}</span>
      <code className="min-w-0 flex-1 truncate font-mono text-[11.5px] text-muted" title={a.sha256}>
        {a.sha256}
      </code>
      <button
        aria-label="Copiar SHA-256"
        onClick={() => (navigator.clipboard?.writeText(a.sha256), toast.success("SHA-256 copiado"))}
        className="rounded-md p-1 text-subtle transition-colors hover:bg-[#1c1c1c] hover:text-foreground"
      >
        <IconCopy className="size-3.5" />
      </button>
    </div>
  );
}

const CHECK_ICON = {
  ok: <IconCheck className="size-3.5 text-success" />,
  warn: <IconAlertTriangle className="size-3.5 text-warning" />,
  fail: <IconX className="size-3.5 text-danger" />,
  skipped: <span className="size-3.5 text-center text-subtle">–</span>,
};

/** Notas, integridad y revisiones de una versión. */
function Release({ m }: { m: Manifest }) {
  const groups = ORDER.map((t) => [t, m.changes.filter((c) => (ORDER.includes(c.type) ? c.type : "other") === t)] as const).filter(([, l]) => l.length);
  return (
    <div className="flex flex-col gap-5 border-b border-line px-5 py-4 text-[13px] last:border-b-0">
      {!!m.breaking?.length && (
        <div className="rounded-lg border border-warning/30 bg-warning/5 px-3.5 py-3">
          <p className="flex items-center gap-2 font-medium text-warning">
            <IconAlertTriangle className="size-4" />
            Cambios incompatibles
          </p>
          <ul className="mt-1.5 list-disc space-y-0.5 pl-5 text-muted">
            {m.breaking.map((b) => (
              <li key={b}>{b}</li>
            ))}
          </ul>
          <p className="mt-2 text-xs text-subtle">Esta versión no se instala sola aunque las actualizaciones automáticas estén activas.</p>
        </div>
      )}
      {m.notes && <p className="whitespace-pre-line text-muted">{m.notes}</p>}
      {groups.map(([t, list]) => (
        <div key={t}>
          <p className="mb-1 text-xs text-subtle">{CHANGE[t]}</p>
          <ul className="list-disc space-y-0.5 pl-5 text-muted">
            {list.map((c, i) => (
              <li key={i}>
                {c.text}
                {c.pr ? (
                  <a className="ml-1.5 text-subtle hover:text-foreground" href={`${m.releaseUrl.replace(/\/releases\/.*$/, "")}/pull/${c.pr}`} target="_blank" rel="noreferrer">
                    #{c.pr}
                  </a>
                ) : null}
              </li>
            ))}
          </ul>
        </div>
      ))}
      <div>
        <p className="mb-1.5 text-xs text-subtle">Integridad</p>
        <p className="mb-2 flex items-center gap-2 text-muted">
          <IconCheck className="size-3.5 text-success" />
          Manifiesto firmado con Ed25519 y verificado con la clave incluida en este panel
        </p>
        <div className="flex flex-col gap-1">
          {arch(m).map(([k, a]) => (
            <Sha key={k} a={a} />
          ))}
        </div>
        <p className="mt-2 text-xs text-subtle">El SHA-256 de cada binario se vuelve a comprobar antes de instalarlo, primero aquí y después como root.</p>
      </div>
      {!!m.checks?.length && (
        <div>
          <p className="mb-1.5 text-xs text-subtle">Revisiones del build</p>
          <ul className="flex flex-col gap-1.5">
            {m.checks.map((c) => (
              <li key={c.name} className="flex items-start gap-2">
                <span className="mt-0.5 grid size-3.5 shrink-0 place-items-center">{CHECK_ICON[c.status] ?? CHECK_ICON.skipped}</span>
                <span className="min-w-0 text-muted">
                  <span className="text-foreground">{c.name}</span> · {c.summary}
                  {c.url && (
                    <a className="ml-1.5 inline-flex items-center gap-0.5 text-subtle hover:text-foreground" href={c.url} target="_blank" rel="noreferrer">
                      informe <IconExternalLink className="size-3" />
                    </a>
                  )}
                </span>
              </li>
            ))}
          </ul>
        </div>
      )}
      <div className="flex flex-wrap gap-x-5 gap-y-1 text-xs">
        <a className="inline-flex items-center gap-1 text-muted hover:text-foreground" href={m.releaseUrl} target="_blank" rel="noreferrer">
          Release en GitHub <IconExternalLink className="size-3" />
        </a>
        {m.runUrl && (
          <a className="inline-flex items-center gap-1 text-muted hover:text-foreground" href={m.runUrl} target="_blank" rel="noreferrer">
            Build de GitHub Actions <IconExternalLink className="size-3" />
          </a>
        )}
        {m.attestation && (
          <a className="inline-flex items-center gap-1 text-muted hover:text-foreground" href={m.attestation} target="_blank" rel="noreferrer">
            Atestación de origen <IconExternalLink className="size-3" />
          </a>
        )}
        {m.commit && <span className="font-mono text-subtle">{m.commit.slice(0, 10)}</span>}
      </div>
    </div>
  );
}

function StepIcon({ s }: { s: Step["state"] }) {
  if (s === "running") return <Spinner size="sm" />;
  if (s === "ok") return <IconCheck className="size-4 text-success" />;
  if (s === "failed") return <IconX className="size-4 text-danger" />;
  return <span className="size-1.5 rounded-full bg-[#3a3a3a]" />;
}

function Progress({ p }: { p: Status }) {
  const title = p.done
    ? p.ok
      ? p.kind === "rollback"
        ? `Se volvió a ${fmtInfo(p.to)}`
        : `${fmtInfo(p.to)} instalada`
      : p.kind === "rollback"
        ? "La vuelta atrás no se completó"
        : "La actualización no se completó"
    : p.kind === "rollback"
      ? `Volviendo a ${fmtInfo(p.to)}`
      : `Instalando ${fmtInfo(p.to)}`;
  return (
    <div className="border-b border-line px-5 py-4 last:border-b-0">
      <p className="text-[13.5px]">{title}</p>
      {p.done && p.error && <p className="mt-0.5 text-xs text-danger">{p.error}</p>}
      <ul className="mt-3 flex flex-col gap-2">
        {p.steps.map((s) => (
          <li key={s.key} className="flex items-center gap-3 text-[13px]">
            <span className="grid size-4 place-items-center">
              <StepIcon s={s.state} />
            </span>
            <span className={s.state === "pending" ? "text-subtle" : "text-muted"}>{s.label}</span>
            {s.detail && <span className="truncate text-xs text-subtle">{s.detail}</span>}
          </li>
        ))}
      </ul>
    </div>
  );
}

export function Command({ text, label }: { text: string; label: string }) {
  return (
    <div className="relative rounded-lg border border-line bg-[#0f0f0f]">
      <pre className="overflow-x-auto px-3.5 py-3 pr-11 font-mono text-[12px] leading-relaxed break-all whitespace-pre-wrap text-foreground">{text}</pre>
      <button
        aria-label={`Copiar ${label}`}
        onClick={() => (navigator.clipboard?.writeText(text), toast.success("Comando copiado"))}
        className="absolute top-2 right-2 rounded-md p-1.5 text-subtle transition-colors hover:bg-[#1c1c1c] hover:text-foreground"
      >
        <IconCopy className="size-4" />
      </button>
    </div>
  );
}

export type Commands = { arch: string; asset: string; sha256: string; download: string; install: string };

/** Los dos pasos para instalar una versión en una máquina. */
export function InstallSteps({ c }: { c: Commands }) {
  return (
    <ol className="flex flex-col gap-4">
      <li>
        <p className="mb-2 text-xs text-muted">1. Descarga el binario ({c.arch})</p>
        <Command text={c.download} label="comando de descarga" />
      </li>
      <li>
        <p className="mb-2 text-xs text-muted">2. Ejecútalo: detecta la versión instalada, te muestra los cambios y pregunta si actualizar</p>
        <Command text={c.install} label="comando de instalación" />
      </li>
      <li className="flex items-center gap-2 text-xs text-subtle">
        <span className="shrink-0">SHA-256:</span>
        <code className="min-w-0 truncate font-mono text-[11px]" title={c.sha256}>
          {c.sha256}
        </code>
        <button
          aria-label="Copiar SHA-256"
          onClick={() => (navigator.clipboard?.writeText(c.sha256), toast.success("SHA-256 copiado"))}
          className="rounded-md p-1 text-subtle transition-colors hover:bg-[#1c1c1c] hover:text-foreground"
        >
          <IconCopy className="size-3.5" />
        </button>
      </li>
    </ol>
  );
}

/** Ajustes del panel → Actualizaciones. */
export function Updates() {
  const [v, setV] = useState<View | null>(null);
  const [checking, setChecking] = useState(false);
  const [notes, setNotes] = useState(false);
  const [showHistory, setShowHistory] = useState(false);
  const [down, setDown] = useState(false);
  const first = useRef<Info | null>(null);

  const load = useCallback(async () => {
    try {
      const r = await api.get<View>("/api/panel/updates");
      setDown(false);
      setV(r);
      // Se instaló mientras la página estaba abierta: el panel volvió con otra versión.
      if (first.current && (first.current.version !== r.current.version || first.current.build !== r.current.build)) {
        toast.success(`UltraConsole ${fmtInfo(r.current)} instalada`);
      }
      first.current = r.current;
    } catch {
      // Durante el reinicio el panel no responde unos segundos.
      setDown(true);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  // Con una versión por instalar, la página espera a que se instale.
  const waiting = !!v?.commands || (!!v?.progress && !v.progress.done);
  useEffect(() => {
    if (!waiting && !down) return;
    const t = setInterval(() => void load(), 3000);
    return () => clearInterval(t);
  }, [waiting, down, load]);

  if (!v) {
    return (
      <div className="grid h-[68px] place-items-center">
        <Spinner size="sm" />
      </div>
    );
  }

  const check = async () => {
    setChecking(true);
    try {
      await api.post("/api/panel/updates/check");
      await load();
    } catch (e) {
      toast.danger("No se pudo buscar", { description: messageOf(e) });
    }
    setChecking(false);
  };

  const last = v.last;
  const m = last?.manifest;
  const p = v.progress;
  const recent = p && (!p.done || Date.now() - (p.finished ?? 0) < 10 * 60_000);
  const history = showHistory ? v.history : v.history.slice(0, 5);

  let status: React.ReactNode;
  if (last?.available && m) {
    status = (
      <Row
        title={
          <span className="flex items-center gap-2">
            UltraConsole {fmtInfo(m)} disponible
            {!!m.breaking?.length && (
              <span className="inline-flex items-center gap-1 text-xs text-warning">
                <IconAlertTriangle className="size-3.5" />
                cambios incompatibles
              </span>
            )}
          </span>
        }
        desc={`Publicada el ${m.date ? fmtDate(Date.parse(m.date)) : "—"} · tienes ${fmtInfo(v.current)}`}
      >
        <Button size="sm" variant="secondary" onPress={() => setNotes((x) => !x)}>
          {notes ? "Ocultar notas" : "Ver notas"}
        </Button>
      </Row>
    );
  } else if (last?.error && !m) {
    status = <Row title="No se pudo comprobar" desc={`${last.error} · ${ago(last.checked)}`} />;
  } else {
    status = (
      <Row
        title={last ? "Tienes la última versión estable" : "Todavía no se buscaron versiones"}
        desc={last ? `Última comprobación ${ago(last.checked)}${last.error ? ` · la última falló: ${last.error}` : ""}` : "El panel revisa cada 6 horas."}
      >
        {m && (
          <Button size="sm" variant="secondary" onPress={() => setNotes((x) => !x)}>
            {notes ? "Ocultar notas" : "Notas de esta versión"}
          </Button>
        )}
      </Row>
    );
  }

  return (
    <>
      <Row
        title={`Versión ${fmtInfo(v.current)}`}
        desc={
          v.dev
            ? "Versión de desarrollo. Instalar una versión publicada la reemplaza."
            : [v.current.commit && `commit ${v.current.commit.slice(0, 10)}`, v.current.date && `compilada el ${fmtDate(Date.parse(v.current.date))}`].filter(Boolean).join(" · ") || undefined
        }
      >
        <Button size="sm" variant="secondary" isPending={checking} onPress={() => void check()}>
          {({ isPending }) => (
            <>
              {isPending && <Spinner color="current" size="sm" />}
              Buscar ahora
            </>
          )}
        </Button>
      </Row>
      {status}
      <AnimatePresence initial={false}>
        {notes && m && (
          <motion.div initial={{ height: 0, opacity: 0 }} animate={{ height: "auto", opacity: 1 }} exit={{ height: 0, opacity: 0 }} transition={{ duration: 0.22, ease: EASE }} className="overflow-hidden">
            <Release m={m} />
          </motion.div>
        )}
      </AnimatePresence>
      {recent && p && <Progress p={p} />}
      {v.commands && (
        <div className="border-b border-line px-5 py-4 last:border-b-0">
          <p className="text-[13.5px]">Instalar {m && fmtInfo(m)}</p>
          <p className="mt-0.5 mb-4 text-xs text-subtle">En la máquina del panel, con un usuario que tenga sudo. Antes de reemplazar nada respalda binario, configuración y base de datos, y si el panel no arranca vuelve solo a la versión anterior.</p>
          <InstallSteps c={v.commands} />
          <p className="mt-4 flex items-center gap-2 text-xs text-muted">
            <Spinner size="sm" />
            {down ? "El panel se está reiniciando…" : "Cuando lo instales, esta página se actualiza sola."}
          </p>
        </div>
      )}
      {v.rollback.available && (
        <div className="border-b border-line px-5 py-4 last:border-b-0">
          <p className="text-[13.5px]">Volver a una versión anterior</p>
          <p className="mt-0.5 text-xs text-subtle">
            No es lo recomendado y corre por tu cuenta: las versiones anteriores pueden tener fallos de seguridad ya corregidos. Restaura binario, configuración y base de datos del último respaldo; lo que
            cambió en el panel desde entonces se pierde.
          </p>
          <div className="mt-3">
            <Command text={v.rollback.command} label="comando para volver atrás" />
          </div>
          <p className="mt-2 text-xs text-subtle">
            Con <span className="font-mono">--list</span> muestra los respaldos; con <span className="font-mono">--to</span> eliges uno.
          </p>
        </div>
      )}
      {v.history.length > 0 && (
        <div className="px-5 py-4">
          <p className="mb-2 text-xs text-subtle">Historial</p>
          <ul className="flex flex-col">
            {history.map((e) => (
              <li key={e.id} className="border-b border-line py-2.5 text-[13px] last:border-b-0">
                <p className={e.ok ? "" : "text-danger"}>
                  {e.kind === "rollback" ? "Vuelta atrás" : "Actualización"}: {fmtInfo(e.from)} → {fmtInfo(e.to)}
                  {!e.ok && " · falló"}
                </p>
                <p className="mt-0.5 truncate text-xs text-subtle">
                  {fmtDate(e.at)}
                  {e.by && ` · ${e.by}`}
                  {e.error && ` · ${e.error}`}
                </p>
              </li>
            ))}
          </ul>
          {v.history.length > 5 && (
            <button className="mt-2 text-xs text-subtle hover:text-foreground" onClick={() => setShowHistory((x) => !x)}>
              {showHistory ? "Ver menos" : `Ver las ${v.history.length}`}
            </button>
          )}
        </div>
      )}
    </>
  );
}
