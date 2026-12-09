import { Dropdown, Label } from "@heroui/react";
import {
  IconArchive,
  IconBolt,
  IconCheck,
  IconCircleDashed,
  IconClock,
  IconDeviceFloppy,
  IconGitBranch,
  IconHandClick,
  IconHourglass,
  IconMessage,
  IconPlayerPlay,
  IconPlayerStop,
  IconPlus,
  IconRefresh,
  IconTerminal2,
  IconWebhook,
  IconX,
  IconCalendarEvent,
  IconRepeat,
  IconCode,
} from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useEffect, useRef, useState } from "react";
import { EASE } from "../../../ui";
import { STEP_META, stepDetail, stepDur, triggerText, type Run, type RunStatus, type StepStatus, type StepType, type Workflow } from "./model";

export const STEP_ICON: Record<StepType, typeof IconBolt> = {
  message: IconMessage,
  command: IconTerminal2,
  wait: IconHourglass,
  save: IconDeviceFloppy,
  backup: IconArchive,
  restart: IconRefresh,
  stop: IconPlayerStop,
  start: IconPlayerPlay,
  condition: IconGitBranch,
  webhook: IconWebhook,
};

const TRIGGER_ICON = { times: IconClock, interval: IconRepeat, once: IconCalendarEvent, cron: IconCode, event: IconBolt, manual: IconHandClick };

export function StatusIcon({ s, size = 16 }: { s: StepStatus | RunStatus; size?: number }) {
  const box = { width: size, height: size };
  return (
    <AnimatePresence mode="popLayout" initial={false}>
      {s === "running" ? (
        <motion.span key="r" style={box} className="relative grid shrink-0 place-items-center" initial={{ scale: 0.5, opacity: 0 }} animate={{ scale: 1, opacity: 1 }} exit={{ scale: 0.5, opacity: 0 }}>
          <motion.span className="absolute inset-0 rounded-full border-2 border-[#f2b72c] border-t-transparent" animate={{ rotate: 360 }} transition={{ repeat: Infinity, duration: 0.9, ease: "linear" }} />
        </motion.span>
      ) : s === "ok" ? (
        <motion.span key="ok" style={box} className="grid shrink-0 place-items-center rounded-full bg-success text-[#0a0a0a]" initial={{ scale: 0 }} animate={{ scale: 1 }} transition={{ type: "spring", duration: 0.4, bounce: 0.5 }}>
          <IconCheck style={{ width: size * 0.7, height: size * 0.7 }} stroke={3} />
        </motion.span>
      ) : s === "fail" ? (
        <motion.span key="f" style={box} className="grid shrink-0 place-items-center rounded-full bg-danger text-white" initial={{ scale: 0 }} animate={{ scale: 1 }} transition={{ type: "spring", duration: 0.4, bounce: 0.5 }}>
          <IconX style={{ width: size * 0.65, height: size * 0.65 }} stroke={3} />
        </motion.span>
      ) : s === "timeout" ? (
        <motion.span key="t" style={box} className="grid shrink-0 place-items-center rounded-full bg-[#d95926] text-white" initial={{ scale: 0 }} animate={{ scale: 1 }} transition={{ type: "spring", duration: 0.4, bounce: 0.5 }}>
          <IconHourglass style={{ width: size * 0.62, height: size * 0.62 }} stroke={2.5} />
        </motion.span>
      ) : s === "cancelled" ? (
        <motion.span key="c" style={box} className="grid shrink-0 place-items-center rounded-full bg-[#3a3a3a] text-[#d0d0d0]" initial={{ scale: 0 }} animate={{ scale: 1 }}>
          <IconX style={{ width: size * 0.62, height: size * 0.62 }} stroke={3} />
        </motion.span>
      ) : s === "skipped" ? (
        <motion.span key="s" style={box} className="grid shrink-0 place-items-center text-subtle" initial={{ opacity: 0 }} animate={{ opacity: 1 }}>
          <IconCircleDashed style={box} />
        </motion.span>
      ) : (
        <motion.span key="p" style={box} className="grid shrink-0 place-items-center" initial={{ opacity: 0 }} animate={{ opacity: 1 }}>
          <span className="rounded-full border-2 border-[#3a3a3a]" style={{ width: size - 2, height: size - 2 }} />
        </motion.span>
      )}
    </AnimatePresence>
  );
}

function useElapsed(since?: number) {
  const [, tick] = useState(0);
  useEffect(() => {
    if (!since) return;
    const id = setInterval(() => tick((x) => x + 1), 200);
    return () => clearInterval(id);
  }, [since]);
  if (!since) return "";
  const s = Math.floor((Date.now() - since) / 1000);
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

function StepTypeMenu({ onPick, children }: { onPick: (t: StepType) => void; children: React.ReactNode }) {
  return (
    <Dropdown>
      {children}
      <Dropdown.Popover className="min-w-52">
        <Dropdown.Menu onAction={(k) => onPick(k as StepType)}>
          {(Object.keys(STEP_META) as StepType[]).map((t) => {
            const I = STEP_ICON[t];
            return (
              <Dropdown.Item key={t} id={t} textValue={STEP_META[t].label}>
                <I className="size-4" style={{ color: STEP_META[t].color }} />
                <Label>{STEP_META[t].label}</Label>
              </Dropdown.Item>
            );
          })}
        </Dropdown.Menu>
      </Dropdown.Popover>
    </Dropdown>
  );
}

function Connector({ filled, flowing, editing, onInsert }: { filled: boolean; flowing: boolean; editing: boolean; onInsert: (t: StepType) => void }) {
  return (
    <div className="relative flex w-10 shrink-0 items-center">
      <div className="h-0.5 w-full rounded-full bg-[#262626]" />
      <motion.div className="absolute left-0 h-0.5 rounded-full bg-[#4a4a4a]" initial={false} animate={{ width: filled ? "100%" : "0%" }} transition={{ duration: 0.45, ease: EASE }} />
      {flowing && (
        <motion.span
          className="absolute size-1.5 -translate-y-1/2 rounded-full bg-[#f2b72c] shadow-[0_0_8px_#f2b72c]"
          style={{ top: "50%" }}
          animate={{ left: ["0%", "100%"], opacity: [0, 1, 0] }}
          transition={{ repeat: Infinity, duration: 1.1, ease: "easeInOut" }}
        />
      )}
      {editing && (
        <StepTypeMenu onPick={onInsert}>
          <Dropdown.Trigger aria-label="Agregar paso aquí" className="absolute left-1/2 grid size-6 -translate-x-1/2 place-items-center rounded-full border border-line-strong bg-[#141414] text-muted transition-colors hover:border-accent hover:text-accent-text">
            <IconPlus className="size-3.5" />
          </Dropdown.Trigger>
        </StepTypeMenu>
      )}
    </div>
  );
}

const NODE_H = 96;

export function Graph({
  wf,
  run,
  editing,
  selected,
  onSelect,
  onInsertStage,
  onAddParallel,
  onRemove,
}: {
  wf: Workflow;
  run?: Run;
  editing: boolean;
  selected: string | null;
  onSelect: (id: string) => void;
  onInsertStage: (index: number, t: StepType) => void;
  onAddParallel: (stage: number, t: StepType) => void;
  onRemove: (id: string) => void;
}) {
  const TI = TRIGGER_ICON[wf.trigger.kind];
  const st = (id: string): StepStatus => (editing || !run ? "pending" : (run.steps[id]?.status ?? "pending"));
  const started = (si: number) => !editing && !!run && wf.stages[si].some((s) => !["pending", "skipped"].includes(st(s.id)));
  const runningStage = (si: number) => !editing && wf.stages[si].some((s) => st(s.id) === "running");
  const failedBefore = (si: number) => wf.stages.slice(0, si).some((stage) => stage.some((s) => st(s.id) === "fail"));

  return (
    <div className="relative overflow-x-auto rounded-xl border border-line bg-[#0c0c0c] bg-[radial-gradient(#1c1c1c_1px,transparent_1px)] [background-size:16px_16px]">
      <div className={`flex w-max items-center px-6 pt-6 ${editing ? "pb-14" : "pb-6"}`}>
        {/* Disparador */}
        <button
          onClick={() => onSelect("trigger")}
          className={`relative flex w-48 shrink-0 flex-col justify-center rounded-xl border px-4 py-3 text-left transition-colors ${selected === "trigger" ? "border-accent bg-[#0f1824]" : "border-line-strong bg-[#121212] hover:border-[#3a3a3a]"}`}
        >
          <span className="flex items-center gap-2 text-xs text-subtle">
            <TI className="size-3.5" /> Disparador
          </span>
          <span className="mt-0.5 line-clamp-2 text-[13px] leading-snug">{triggerText(wf.trigger)}</span>
        </button>

        {wf.stages.map((stage, si) => {
          const multi = stage.length > 1;
          const lit = started(si);
          return (
            <div key={stage[0]?.id ?? si} className="flex items-center">
              <Connector filled={lit} flowing={runningStage(si)} editing={editing} onInsert={(t) => onInsertStage(si, t)} />
              <motion.div layout className="relative flex flex-col gap-3" transition={{ duration: 0.25, ease: EASE }}>
                {multi && (
                  <>
                    <span className="absolute left-0 w-0.5 rounded-full bg-[#262626]" style={{ top: NODE_H / 2, bottom: NODE_H / 2 }} />
                    <span className="absolute right-0 w-0.5 rounded-full bg-[#262626]" style={{ top: NODE_H / 2, bottom: NODE_H / 2 }} />
                    <motion.span className="absolute left-0 w-0.5 origin-top rounded-full bg-[#4a4a4a]" style={{ top: NODE_H / 2, bottom: NODE_H / 2 }} initial={false} animate={{ scaleY: lit ? 1 : 0 }} transition={{ duration: 0.35, ease: EASE }} />
                  </>
                )}
                {stage.map((s, k) => {
                  const status = st(s.id);
                  const I = STEP_ICON[s.type];
                  const sr = run?.steps[s.id];
                  return (
                    <div key={s.id} className="flex items-center">
                      {multi && <span className={`h-0.5 w-3 shrink-0 transition-colors duration-300 ${lit ? "bg-[#4a4a4a]" : "bg-[#262626]"}`} />}
                      <Node
                        label={multi ? `${si + 1}${String.fromCharCode(97 + k)}` : `${si + 1}`}
                        name={s.name}
                        detail={stepDetail(s)}
                        icon={<I className="size-4" style={{ color: STEP_META[s.type].color }} />}
                        status={status}
                        dur={stepDur(sr)}
                        since={sr?.status === "running" ? sr.start : undefined}
                        selected={selected === s.id}
                        editing={editing}
                        dim={failedBefore(si) || status === "skipped"}
                        onClick={() => onSelect(s.id)}
                        onRemove={() => onRemove(s.id)}
                      />
                      {multi && <span className="h-0.5 w-3 shrink-0 bg-[#262626]" />}
                    </div>
                  );
                })}
                {editing && (
                  <StepTypeMenu onPick={(t) => onAddParallel(si, t)}>
                    <Dropdown.Trigger
                      aria-label={`Agregar paso en paralelo a la etapa ${si + 1}`}
                      className="absolute -bottom-10 left-1/2 flex h-7 -translate-x-1/2 items-center gap-1.5 rounded-md border border-dashed border-line-strong bg-[#0f0f0f] px-2.5 text-[11px] whitespace-nowrap text-subtle transition-colors hover:border-accent hover:text-accent-text"
                    >
                      <IconPlus className="size-3" /> En paralelo
                    </Dropdown.Trigger>
                  </StepTypeMenu>
                )}
              </motion.div>
            </div>
          );
        })}

        {editing && (
          <div className="flex items-center">
            <div className="w-6 shrink-0" />
            <StepTypeMenu onPick={(t) => onInsertStage(wf.stages.length, t)}>
              <Dropdown.Trigger className="flex h-24 w-40 shrink-0 items-center justify-center gap-2 rounded-xl border border-dashed border-line-strong text-[13px] text-muted transition-colors hover:border-accent hover:text-accent-text">
                <IconPlus className="size-4" /> Paso
              </Dropdown.Trigger>
            </StepTypeMenu>
          </div>
        )}
      </div>
    </div>
  );
}

function Node({
  label,
  name,
  detail,
  icon,
  status,
  dur,
  since,
  selected,
  editing,
  dim,
  onClick,
  onRemove,
}: {
  label: string;
  name: string;
  detail: string;
  icon: React.ReactNode;
  status: StepStatus;
  dur?: string;
  since?: number;
  selected: boolean;
  editing: boolean;
  dim: boolean;
  onClick: () => void;
  onRemove?: () => void;
}) {
  const elapsed = useElapsed(since);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (status === "running") ref.current?.scrollIntoView({ behavior: "smooth", inline: "center", block: "nearest" });
  }, [status]);
  const border = selected ? "border-accent" : status === "running" ? "border-[#f2b72c]/70" : status === "fail" ? "border-[#e5484d]/60" : status === "ok" ? "border-[#2a3a31]" : "border-line-strong";
  return (
    <motion.div ref={ref} layout initial={{ opacity: 0, scale: 0.9 }} animate={{ opacity: dim ? 0.5 : 1, scale: 1 }} transition={{ duration: 0.25, ease: EASE }} className="group relative">
      {status === "running" && (
        <motion.span
          className="pointer-events-none absolute -inset-[3px] rounded-[14px] border border-[#f2b72c]/40"
          animate={{ opacity: [0.2, 0.9, 0.2] }}
          transition={{ repeat: Infinity, duration: 1.4, ease: "easeInOut" }}
        />
      )}
      <button onClick={onClick} style={{ height: NODE_H }} className={`relative flex w-48 flex-col rounded-xl border bg-[#121212] text-left transition-colors hover:bg-[#151515] ${border}`}>
        <span className="flex items-center gap-2.5 px-3.5 pt-3">
          {icon}
          <span className="min-w-0 flex-1 truncate text-[13px] font-medium">{name}</span>
          <span className="num text-[11px] text-[#55554f]">{label}</span>
        </span>
        <span className={`mt-1 truncate px-3.5 text-[11px] ${detail ? "font-mono text-subtle" : "text-warning"}`}>{detail || (editing ? "Sin configurar" : " ")}</span>
        <span className="mt-auto flex items-center gap-2 border-t border-line px-3.5 py-2 text-xs">
          <StatusIcon s={status} size={14} />
          <span className={status === "fail" ? "text-danger" : status === "running" ? "text-warning" : "text-subtle"}>
            {editing ? "Sin ejecutar" : status === "running" ? `En curso ${elapsed}` : status === "ok" ? dur : status === "fail" ? (dur ? `Falló · ${dur}` : "Falló") : status === "skipped" ? "Omitido" : "En espera"}
          </span>
        </span>
      </button>
      {editing && onRemove && (
        <button
          aria-label={`Quitar ${name}`}
          onClick={onRemove}
          className="absolute -top-2 -right-2 grid size-5 place-items-center rounded-full border border-line-strong bg-[#1a1a1a] text-subtle opacity-0 transition hover:border-danger hover:text-danger group-hover:opacity-100"
        >
          <IconX className="size-3" />
        </button>
      )}
    </motion.div>
  );
}
