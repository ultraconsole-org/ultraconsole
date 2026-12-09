import { AlertDialog, Button, Input, Label, Spinner, TextField } from "@heroui/react";
import { IconDice5 } from "@tabler/icons-react";
import { useState, type ReactNode } from "react";
import { api, messageOf } from "../api";
import { navigate } from "../router";
import { useServer } from "../server";
import { getServers, setTarget, slug } from "../servers";
import { nextFreePort, randomName, useNameCheck, usePortCheck } from "../setup/data";
import { canOn, hasGlobal, useAccess } from "../team";
import { zipServer } from "../zip";
import { RemoveModal } from "./Servidores";

function ActionRow({ title, desc, children }: { title: string; desc: string; children: ReactNode }) {
  return (
    <div className="flex min-h-[68px] items-center justify-between gap-8 border-b border-line px-5 py-3.5 last:border-b-0">
      <div className="min-w-0">
        <p className="text-[13.5px]">{title}</p>
        <p className="mt-0.5 text-xs text-subtle">{desc}</p>
      </div>
      <div className="shrink-0">{children}</div>
    </div>
  );
}

/** Nombre libre para la copia: "creativo-copia", "creativo-copia-2"… */
function copyName(name: string) {
  const taken = (n: string) => getServers().some((s) => s.id === slug(n) || s.name.toLowerCase() === n.toLowerCase());
  const base = `${name}-copia`;
  if (!taken(base)) return base;
  for (let i = 2; i < 100; i++) if (!taken(`${base}-${i}`)) return `${base}-${i}`;
  return randomName("server");
}

function CloneModal({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { info } = useServer();
  const [name, setName] = useState("");
  const [port, setPort] = useState(0);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [seeded, setSeeded] = useState(false);
  if (open && !seeded) {
    setSeeded(true);
    setName(copyName(info.name));
    setPort(nextFreePort(Math.max(1024, info.port + 1)));
    setErr(null);
  }
  if (!open && seeded) setSeeded(false);
  const nameErr = useNameCheck(name, open && !!name.trim());
  const portCheck = usePortCheck(port);
  const portErr = port < 1024 || port > 65535 ? "Entre 1024 y 65535." : portCheck && !portCheck.ok ? (portCheck.message ?? "En uso.") : null;
  const ok = !!name.trim() && !nameErr && !portErr && !!portCheck;

  const go = async () => {
    if (!ok) return;
    setBusy(true);
    setErr(null);
    try {
      const { job } = await api.post<{ job: string }>(`/api/servers/${encodeURIComponent(info.id)}/clone`, { name: name.trim(), port });
      onClose();
      navigate(`/nuevo?job=${encodeURIComponent(job)}`);
    } catch (e) {
      setErr(messageOf(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <AlertDialog.Backdrop isOpen={open} onOpenChange={(v) => !v && !busy && onClose()}>
      <AlertDialog.Container>
        <AlertDialog.Dialog className="sm:max-w-[460px]">
          <AlertDialog.Header>
            <AlertDialog.Heading>Clonar {info.name}</AlertDialog.Heading>
          </AlertDialog.Header>
          <AlertDialog.Body className="flex flex-col gap-4">
            <p className="text-[13px] text-muted">
              Se copian mundo, plugins y configuración. La copia queda apagada{info.behind ? ", fuera de la red y verificando cuentas por su cuenta" : ""}.
            </p>
            <div className="flex items-end gap-1.5">
              <TextField value={name} onChange={(v) => (setName(v), setErr(null))} isInvalid={!!nameErr} isDisabled={busy} autoFocus className="flex-1">
                <Label>Nombre</Label>
                <Input />
              </TextField>
              <Button isIconOnly variant="ghost" size="sm" aria-label="Nombre al azar" className="mb-0.5" onPress={() => setName(randomName("server"))}>
                <IconDice5 className="size-4" />
              </Button>
            </div>
            {nameErr && <p className="-mt-2 text-xs text-danger">{nameErr}</p>}
            <TextField value={String(port || "")} onChange={(v) => setPort(Number(v.replace(/\D/g, "").slice(0, 5)) || 0)} isInvalid={!!portErr} isDisabled={busy} className="w-32">
              <Label>Puerto</Label>
              <Input className="num" />
            </TextField>
            <p className="-mt-2 text-xs">{portErr ? <span className="text-danger">{portErr}</span> : portCheck ? <span className="text-success">Libre</span> : <span className="text-subtle">Comprobando…</span>}</p>
            {err && <p className="text-[13px] text-danger">{err}</p>}
          </AlertDialog.Body>
          <AlertDialog.Footer>
            <Button variant="secondary" isDisabled={busy} onPress={onClose}>
              Cancelar
            </Button>
            <Button variant="primary" isPending={busy} isDisabled={!ok} onPress={() => void go()}>
              {({ isPending }) => (
                <>
                  {isPending && <Spinner color="current" size="sm" />}
                  Clonar
                </>
              )}
            </Button>
          </AlertDialog.Footer>
        </AlertDialog.Dialog>
      </AlertDialog.Container>
    </AlertDialog.Backdrop>
  );
}

/** Qué puede hacer el usuario con el servidor entero. Cada acción va en su sección de Ajustes. */
export function useServerActions() {
  const { info } = useServer();
  const access = useAccess();
  const can = (p: string) => canOn(access, info.id, p);
  const px = info.kind === "proxy";
  return {
    clone: !px && info.control !== "observe" && can("ajustes.clone") && hasGlobal(access, "servers.create"),
    archive: can("ajustes.archive"),
    migrate: info.control !== "observe" && can("ajustes.migrate") && hasGlobal(access, "servers.create"),
    remove: can("ajustes.remove") || hasGlobal(access, "servers.remove"),
  };
}

/** Clonar y comprimir: copias del servidor. */
export function CopyActions() {
  const { info } = useServer();
  const a = useServerActions();
  const [clone, setClone] = useState(false);
  return (
    <>
      {a.clone && (
        <ActionRow title="Clonar" desc="Crea una copia completa del servidor en esta misma máquina.">
          <Button
            size="sm"
            variant="secondary"
            onPress={() => {
              void setTarget(info.node?.id ?? "");
              setClone(true);
            }}
          >
            Clonar
          </Button>
        </ActionRow>
      )}
      {a.archive && (
        <ActionRow title="Comprimir servidor" desc="Genera un .zip de todo el servidor y lo guarda en Respaldos.">
          <Button size="sm" variant="secondary" onPress={() => void zipServer(info.id, info.name)}>
            Comprimir
          </Button>
        </ActionRow>
      )}
      <CloneModal open={clone} onClose={() => setClone(false)} />
    </>
  );
}

/** Quitar del panel o borrar la carpeta. */
export function RemoveAction() {
  const { info } = useServer();
  const [remove, setRemove] = useState(false);
  const px = info.kind === "proxy";
  return (
    <>
      <ActionRow title={px ? "Quitar o borrar el proxy" : "Quitar o borrar el servidor"} desc="Quitarlo del panel deja los archivos. Borrarlo elimina la carpeta y no se puede deshacer.">
        <Button size="sm" variant="danger-soft" onPress={() => setRemove(true)}>
          Quitar…
        </Button>
      </ActionRow>
      <RemoveModal s={remove ? info : null} onClose={() => setRemove(false)} onRemoved={() => navigate("/servidores")} />
    </>
  );
}
