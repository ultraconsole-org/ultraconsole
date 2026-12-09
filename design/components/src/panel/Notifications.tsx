import { Button } from "@heroui/react";
import { IconAlertTriangle, IconBug, IconCircleCheck, IconInfoCircle, IconX, IconChecks } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useEffect, useState } from "react";
import { EASE } from "../ui";
import { UnderTabs } from "./common";
import { navigate } from "./router";
import { ago, useServer, type NotifKind } from "./server";

const KIND: Record<NotifKind, { icon: typeof IconBug; cls: string }> = {
  error: { icon: IconBug, cls: "text-danger bg-[#2a1214]" },
  warn: { icon: IconAlertTriangle, cls: "text-warning bg-[#2a2210]" },
  ok: { icon: IconCircleCheck, cls: "text-success bg-[#0f2219]" },
  info: { icon: IconInfoCircle, cls: "text-accent-text bg-[#13233a]" },
};

export function NotificationsDrawer({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { notifs, markRead } = useServer();
  const [tab, setTab] = useState<"all" | "unread">("all");
  const list = notifs.filter((n) => tab === "all" || !n.read);
  const unread = notifs.filter((n) => !n.read).length;
  const today = list.filter((n) => Date.now() - n.at < 24 * 3600_000);
  const older = list.filter((n) => Date.now() - n.at >= 24 * 3600_000);

  useEffect(() => {
    if (!open) return;
    const k = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    window.addEventListener("keydown", k);
    return () => window.removeEventListener("keydown", k);
  }, [open, onClose]);

  return (
    <AnimatePresence>
      {open && (
        <>
          <motion.div className="fixed inset-0 z-40 bg-black/40" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }} transition={{ duration: 0.2 }} onClick={onClose} />
          <motion.aside
            role="dialog"
            aria-label="Notificaciones"
            className="fixed inset-y-0 right-0 z-50 flex w-[420px] flex-col border-l border-line-strong bg-[#0d0d0d] shadow-[-24px_0_60px_-20px_rgb(0_0_0/0.8)]"
            initial={{ x: "100%" }}
            animate={{ x: 0 }}
            exit={{ x: "100%" }}
            transition={{ type: "spring", duration: 0.4, bounce: 0.05 }}
          >
            <header className="flex h-14 shrink-0 items-center gap-2 border-b border-line px-4">
              <h2 className="text-[15px] font-semibold">Notificaciones</h2>
              <span className="flex-1" />
              <Button size="sm" variant="ghost" isDisabled={!unread} onPress={() => markRead()}>
                <IconChecks /> Marcar leídas
              </Button>
              <Button size="sm" variant="ghost" isIconOnly aria-label="Cerrar" onPress={onClose}>
                <IconX />
              </Button>
            </header>
            <div className="mt-3 px-4">
              <UnderTabs
                id="notifs"
                value={tab}
                onChange={setTab}
                tabs={[
                  { id: "all", label: "Todas", count: notifs.length },
                  { id: "unread", label: "Sin leer", count: unread },
                ]}
              />
            </div>
            <div className="min-h-0 flex-1 overflow-y-auto px-2 py-2">
              {[
                ["Últimas 24 h", today],
                ["Anteriores", older],
              ].map(([label, items]) =>
                (items as typeof list).length ? (
                  <div key={label as string} className="mb-2">
                    <p className="px-3 pt-2 pb-1 text-xs text-subtle">{label as string}</p>
                    <ul>
                      <AnimatePresence initial={false}>
                        {(items as typeof list).map((n) => {
                          const K = KIND[n.kind];
                          return (
                            <motion.li key={n.id} layout initial={{ opacity: 0, x: 12 }} animate={{ opacity: 1, x: 0 }} exit={{ opacity: 0, height: 0 }} transition={{ duration: 0.22, ease: EASE }}>
                              <button
                                onClick={() => {
                                  markRead(n.id);
                                  if (n.to) {
                                    navigate(n.to);
                                    onClose();
                                  }
                                }}
                                className="flex w-full gap-3 rounded-lg px-3 py-3 text-left transition-colors hover:bg-[#161616]"
                              >
                                <span className={`grid size-8 shrink-0 place-items-center rounded-md ${K.cls}`}>
                                  <K.icon className="size-4" />
                                </span>
                                <span className="min-w-0 flex-1">
                                  <span className="flex items-center gap-2">
                                    <span className={`truncate text-[13px] ${n.read ? "text-muted" : "font-medium text-foreground"}`}>{n.title}</span>
                                    {!n.read && <span className="size-1.5 shrink-0 rounded-full bg-accent" />}
                                  </span>
                                  {n.body && <span className="mt-0.5 block text-xs text-subtle">{n.body}</span>}
                                </span>
                                <span className="shrink-0 text-[11px] text-subtle">{ago(n.at)}</span>
                              </button>
                            </motion.li>
                          );
                        })}
                      </AnimatePresence>
                    </ul>
                  </div>
                ) : null,
              )}
              {list.length === 0 && <p className="py-16 text-center text-[13px] text-subtle">Todo leído</p>}
            </div>
          </motion.aside>
        </>
      )}
    </AnimatePresence>
  );
}
