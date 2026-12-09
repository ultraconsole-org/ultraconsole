import { Button, Spinner, Tooltip, toast } from "@heroui/react";
import { IconAlertTriangleFilled, IconCheck, IconChevronRight, IconCircleDashed, IconEye, IconEyeOff, IconStethoscope, IconX } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useState } from "react";
import { EASE } from "../../ui";
import { AreaChart } from "../charts";
import { Dot, Page, PageHeader, stagger } from "../common";
import { CATS, ignoreCheck, runDiagnostic, unignoreCheck, useHealth, type Cat, type Check, type HStatus } from "../health";
import { navigate } from "../router";
import { useServer } from "../server";
import { ago } from "../server";
import { Metrics } from "./Resumen";
import { canOn, useAccess } from "../team";
import { Metrics as ProxyMetrics } from "./ProxyResumen";

const TONE: Record<HStatus, string> = { error: "bg-danger", warn: "bg-warning", ok: "bg-success", na: "bg-[#2a2a2a]" };

export function HIcon({ s, scanning, size = 16 }: { s: HStatus; scanning?: boolean; size?: number }) {
  const box = { width: size, height: size };
  return (
    <AnimatePresence mode="popLayout" initial={false}>
      {scanning ? (
        <motion.span key="scan" style={box} className="relative grid shrink-0 place-items-center" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0, scale: 0.5 }}>
          <motion.span className="absolute inset-0.5 rounded-full border-2 border-accent border-t-transparent" animate={{ rotate: 360 }} transition={{ repeat: Infinity, duration: 0.8, ease: "linear" }} />
        </motion.span>
      ) : s === "ok" ? (
        <motion.span key="ok" style={box} className="grid shrink-0 place-items-center rounded-full bg-success text-[#0a0a0a]" initial={{ scale: 0 }} animate={{ scale: 1 }} transition={{ type: "spring", duration: 0.4, bounce: 0.45 }}>
          <IconCheck style={{ width: size * 0.7, height: size * 0.7 }} stroke={3} />
        </motion.span>
      ) : s === "error" ? (
        <motion.span key="err" style={box} className="grid shrink-0 place-items-center rounded-full bg-danger text-white" initial={{ scale: 0 }} animate={{ scale: 1 }} transition={{ type: "spring", duration: 0.4, bounce: 0.45 }}>
          <IconX style={{ width: size * 0.65, height: size * 0.65 }} stroke={3} />
        </motion.span>
      ) : s === "warn" ? (
        <motion.span key="warn" style={box} className="grid shrink-0 place-items-center text-warning" initial={{ scale: 0 }} animate={{ scale: 1 }} transition={{ type: "spring", duration: 0.4, bounce: 0.45 }}>
          <IconAlertTriangleFilled style={box} />
        </motion.span>
      ) : (
        <motion.span key="na" style={box} className="grid shrink-0 place-items-center text-subtle" initial={{ opacity: 0 }} animate={{ opacity: 1 }}>
          <IconCircleDashed style={box} />
        </motion.span>
      )}
    </AnimatePresence>
  );
}

/* ---- Resumen: conteos y un cuadrito por comprobación, agrupados por categoría ---- */
function Overview({ checks, scanIdx, onPick }: { checks: Check[]; scanIdx: number | null; onPick: (id: string) => void }) {
  const h = useHealth();
  const cats = (Object.keys(CATS) as Cat[]).filter((cat) => checks.some((c) => c.cat === cat));
  const idx = (c: Check) => checks.indexOf(c);
  const counts: [number, string, string][] = [
    [h.errors, h.errors === 1 ? "problema" : "problemas", "text-danger"],
    [h.warns, h.warns === 1 ? "aviso" : "avisos", "text-warning"],
    [h.oks, h.oks === 1 ? "correcto" : "correctos", ""],
    [h.nas, "no disponible", "text-subtle"],
  ];
  return (
    <motion.section variants={stagger.item} className="rounded-xl border border-line bg-surface p-5">
      <div className="flex flex-wrap items-baseline gap-x-8 gap-y-2">
        {counts
          .filter(([n], i) => n > 0 || i < 2)
          .map(([n, label, tone]) => (
            <p key={label} className="flex items-baseline gap-2">
              <span className={`num text-[28px] leading-none font-semibold tracking-tight ${n ? tone : "text-subtle"}`}>{n}</span>
              <span className="text-[13px] text-muted">{label}</span>
            </p>
          ))}
      </div>
      <div className="mt-5 grid grid-cols-4 gap-x-6 gap-y-4 xl:grid-cols-[repeat(var(--cats),minmax(0,1fr))]" style={{ "--cats": cats.length } as React.CSSProperties}>
        {cats.map((cat) => (
          <div key={cat} className="min-w-0">
            <p className="mb-2 truncate text-xs text-subtle">{CATS[cat]}</p>
            <div className="flex flex-wrap gap-1">
              {checks
                .filter((c) => c.cat === cat)
                .map((c) => {
                  const scanning = scanIdx !== null && idx(c) >= scanIdx;
                  return (
                    <Tooltip key={c.id} delay={150}>
                      <button aria-label={`${c.title}: ${c.value}`} onClick={() => onPick(c.id)} className="grid size-4 place-items-center rounded-[4px] outline-offset-2">
                        <motion.span
                          className={`size-3.5 rounded-[3px] ${scanning ? "bg-[#222]" : TONE[c.status]}`}
                          animate={scanning ? { opacity: 1 } : { opacity: 1, scale: [0.6, 1] }}
                          transition={{ duration: 0.25, ease: EASE }}
                          key={scanning ? "s" : c.status}
                        />
                      </button>
                      <Tooltip.Content>
                        <span className="font-medium">{c.title}</span>
                        <span className="text-muted"> · {c.value}</span>
                      </Tooltip.Content>
                    </Tooltip>
                  );
                })}
            </div>
          </div>
        ))}
      </div>
    </motion.section>
  );
}

/* ---- Una comprobación ---- */
function Row({ c, open, onToggle, scanning, ignored }: { c: Check; open: boolean; onToggle: () => void; scanning: boolean; ignored?: boolean }) {
  const { info } = useServer();
  const canEdit = canOn(useAccess(), info.id, "salud.edit");
  const act = () => {
    if (!c.action) return;
    if (c.action.to) navigate(c.action.to);
    else if (c.action.toast) toast(c.action.toast);
  };
  return (
    <li id={`check-${c.id}`} className="scroll-mt-24 border-b border-line last:border-b-0">
      <div className={`group grid grid-cols-[18px_minmax(0,1fr)_minmax(0,1.3fr)_200px_16px] items-center gap-4 px-4 py-3 ${open ? "bg-[#131313]" : "hover:bg-[#131313]"}`}>
        <HIcon s={c.status} scanning={scanning} />
        <button onClick={onToggle} className="min-w-0 text-left">
          <span className={`block truncate text-[13.5px] ${ignored ? "text-muted" : ""}`}>{c.title}</span>
          <span className="block truncate text-xs text-subtle">{CATS[c.cat]}</span>
        </button>
        <button onClick={onToggle} className="min-w-0 text-left">
          <span className={`block truncate text-[13px] ${c.status === "error" ? "text-[#f0a8aa]" : c.status === "warn" ? "text-[#f5cf73]" : ""}`}>{c.value}</span>
          {c.detail && <span className="block truncate text-xs text-subtle">{c.detail}</span>}
        </button>
        <span className="flex items-center justify-end">
          {c.action && (c.status === "error" || c.status === "warn") && !ignored && (
            <Button size="sm" variant="secondary" onPress={act}>
              {c.action.label}
            </Button>
          )}
        </span>
        <button aria-label={open ? "Cerrar detalle" : "Ver detalle"} aria-expanded={open} onClick={onToggle} className="text-subtle">
          <motion.span className="grid" animate={{ rotate: open ? 90 : 0 }} transition={{ duration: 0.15 }}>
            <IconChevronRight className="size-4" />
          </motion.span>
        </button>
      </div>
      <AnimatePresence initial={false}>
        {open && (
          <motion.div initial={{ height: 0, opacity: 0 }} animate={{ height: "auto", opacity: 1 }} exit={{ height: 0, opacity: 0 }} transition={{ duration: 0.22, ease: EASE }} className="overflow-hidden bg-[#131313]">
            <div className="grid gap-5 px-4 pt-1 pb-4 pl-[50px] lg:grid-cols-[minmax(0,1fr)_minmax(0,1.3fr)]">
              <div className="flex flex-col gap-3">
                <p className="max-w-prose text-[13px] leading-relaxed text-muted">{c.why}</p>
                <p className="flex flex-wrap items-center gap-2 text-xs text-subtle">
                  <span className="rounded border border-line-strong px-1.5 py-px">{c.source}</span>
                  <span>Cada {c.every}</span>
                  <span className="text-[#3a3a3a]">·</span>
                  <span>Revisado {ago(c.checkedAt)}</span>
                </p>
                <div className="flex flex-wrap gap-2">
                  {c.action && (
                    <Button size="sm" variant="secondary" onPress={act}>
                      {c.action.label}
                    </Button>
                  )}
                  {c.status !== "ok" && c.status !== "na" && !ignored && (
                    <Button size="sm" variant="ghost" className={canEdit ? "" : "hidden"} onPress={() => (ignoreCheck(c.id), toast(`${c.title} ignorada`, { description: "Ya no cuenta en el resumen ni avisa." }))}>
                      <IconEyeOff /> Ignorar
                    </Button>
                  )}
                  {ignored && (
                    <Button size="sm" variant="ghost" className={canEdit ? "" : "hidden"} onPress={() => unignoreCheck(c.id)}>
                      <IconEye /> Dejar de ignorar
                    </Button>
                  )}
                </div>
              </div>
              {c.series && (
                <div className="min-w-0">
                  <p className="mb-2 text-xs text-subtle">{c.series.span ?? "Últimas 24 h"}</p>
                  <AreaChart
                    data={c.series.data}
                    lo={c.series.lo}
                    hi={c.series.hi}
                    format={c.series.fmt}
                    label={c.title}
                    stepSeconds={c.series.step ?? 1800}
                    height={110}
                    threshold={c.series.threshold}
                    color={c.status === "error" ? "#e5484d" : c.status === "warn" ? "#f2b72c" : "#3987e5"}
                  />
                </div>
              )}
            </div>
          </motion.div>
        )}
      </AnimatePresence>
    </li>
  );
}

function Group({
  title,
  checks,
  all,
  scanIdx,
  open,
  toggle,
  collapsible,
  byCat,
  ignored,
}: {
  title: string;
  checks: Check[];
  all: Check[];
  scanIdx: number | null;
  open: Set<string>;
  toggle: (id: string) => void;
  collapsible?: boolean;
  byCat?: boolean;
  ignored?: boolean;
}) {
  const [shown, setShown] = useState(!collapsible);
  if (!checks.length) return null;
  const rows = (list: Check[]) => list.map((c) => <Row key={c.id} c={c} open={open.has(c.id)} onToggle={() => toggle(c.id)} scanning={scanIdx !== null && all.indexOf(c) >= scanIdx} ignored={ignored} />);
  const cats = [...new Set(checks.map((c) => c.cat))];
  const visible = shown || checks.some((c) => open.has(c.id));
  return (
    <motion.section variants={stagger.item} className="overflow-hidden rounded-xl border border-line bg-surface">
      <button
        onClick={() => collapsible && setShown((v) => !v)}
        disabled={!collapsible}
        aria-expanded={visible}
        className={`flex h-11 w-full items-center gap-2 px-4 text-left text-[13px] font-semibold ${visible ? "border-b border-line" : ""}`}
      >
        {collapsible && (
          <motion.span animate={{ rotate: visible ? 90 : 0 }} transition={{ duration: 0.15 }} className="grid text-subtle">
            <IconChevronRight className="size-4" />
          </motion.span>
        )}
        {title}
        <span className="num font-normal text-subtle">{checks.length}</span>
      </button>
      <AnimatePresence initial={false}>
        {visible && (
          <motion.div initial={{ height: 0 }} animate={{ height: "auto" }} exit={{ height: 0 }} transition={{ duration: 0.25, ease: EASE }} className="overflow-hidden">
            {byCat ? (
              cats.map((cat) => (
                <div key={cat}>
                  <p className="border-b border-line bg-[#0f0f0f] px-4 py-1.5 text-xs text-subtle">{CATS[cat]}</p>
                  <ul>{rows(checks.filter((c) => c.cat === cat))}</ul>
                </div>
              ))
            ) : (
              <ul>{rows(checks)}</ul>
            )}
          </motion.div>
        )}
      </AnimatePresence>
    </motion.section>
  );
}

export function Salud() {
  const h = useHealth();
  const { info } = useServer();
  const [open, setOpen] = useState<Set<string>>(new Set());
  const toggle = (id: string) =>
    setOpen((o) => {
      const n = new Set(o);
      if (n.has(id)) n.delete(id);
      else n.add(id);
      return n;
    });
  const pick = (id: string) => {
    setOpen((o) => new Set(o).add(id));
    setTimeout(() => document.getElementById(`check-${id}`)?.scrollIntoView({ behavior: "smooth", block: "center" }), 60);
  };
  const scanning = h.scanIdx !== null;
  const lastCheck = Math.max(...h.all.map((c) => c.checkedAt));
  const by = (s: HStatus) => h.active.filter((c) => c.status === s);

  return (
    <Page>
      <PageHeader
        title="Salud"
        meta={
          <>
            <span>{scanning ? "Revisando…" : `Revisado ${ago(lastCheck)}`}</span>
            <Dot />
            <span>
              <span className="num text-foreground">{h.all.length}</span> comprobaciones
            </span>
            <Dot />
            <span>
              {info.sw} {info.v}
            </span>
          </>
        }
      >
        <Button
          size="sm"
          variant="primary"
          isPending={scanning}
          onPress={() =>
            runDiagnostic(h.all.length, () => toast.success("Diagnóstico completo", { description: `${h.errors} problemas · ${h.warns} avisos · ${h.oks} correctos` }))
          }
        >
          {({ isPending }) => (
            <>
              {isPending ? <Spinner color="current" size="sm" /> : <IconStethoscope />}
              {isPending ? "Revisando" : "Ejecutar diagnóstico"}
            </>
          )}
        </Button>
      </PageHeader>

      {info.kind === "proxy" ? <ProxyMetrics /> : <Metrics />}

      <Overview checks={h.all} scanIdx={h.scanIdx} onPick={pick} />

      <Group title="Problemas" checks={by("error")} all={h.all} scanIdx={h.scanIdx} open={open} toggle={toggle} />
      <Group title="Avisos" checks={by("warn")} all={h.all} scanIdx={h.scanIdx} open={open} toggle={toggle} />
      <Group title="Correctos" checks={by("ok")} all={h.all} scanIdx={h.scanIdx} open={open} toggle={toggle} collapsible byCat />
      <Group title="No disponibles" checks={by("na")} all={h.all} scanIdx={h.scanIdx} open={open} toggle={toggle} collapsible />
      <Group title="Ignorados" checks={h.ignored} all={h.all} scanIdx={h.scanIdx} open={open} toggle={toggle} collapsible ignored />
    </Page>
  );
}
