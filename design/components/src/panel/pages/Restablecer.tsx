import { AlertDialog, Button, Input, Label, Spinner, TextField } from "@heroui/react";
import { IconAlertTriangle } from "@tabler/icons-react";
import { useState } from "react";
import { api, ApiError, messageOf } from "../api";
import { hasTwofa, useMe } from "../auth";
import { navigate } from "../router";
import { Toggle } from "../common";
import { CodeField } from "./Cuenta";

/** Restablecer de fábrica: solo el propietario, con contraseña y 2FA. */
export function FactoryReset() {
  const me = useMe();
  const twofa = hasTwofa(me);
  const [open, setOpen] = useState(false);
  const [wipe, setWipe] = useState(false);
  const [typed, setTyped] = useState("");
  const [pw, setPw] = useState("");
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");

  const close = () => {
    if (busy) return;
    setOpen(false);
    setWipe(false);
    setTyped("");
    setPw("");
    setCode("");
    setErr("");
  };
  const ok = typed.trim() === "restablecer" && pw.length > 0 && code.length === 6;

  const go = async () => {
    if (!ok) return;
    setBusy(true);
    setErr("");
    try {
      await api.post("/api/panel/reset", { confirm: typed.trim(), password: pw, code, wipe });
      // La sesión ya no existe: se vuelve al inicio de sesión.
      location.href = "/login";
    } catch (e) {
      setErr(e instanceof ApiError || e instanceof Error ? messageOf(e) : "No se pudo restablecer.");
      setBusy(false);
    }
  };

  return (
    <>
      <div className="flex min-h-[68px] items-center justify-between gap-8 px-5 py-3.5">
        <div className="min-w-0">
          <p className="text-[13.5px]">Restablecer de fábrica</p>
          <p className="mt-0.5 text-xs text-subtle">
            {twofa ? "Deja el panel como recién instalado. Solo se conserva tu cuenta de propietario." : "Necesita la verificación en dos pasos activa en tu cuenta."}
          </p>
        </div>
        {twofa ? (
          <Button size="sm" variant="danger-soft" onPress={() => setOpen(true)}>
            Restablecer…
          </Button>
        ) : (
          <Button size="sm" variant="secondary" onPress={() => navigate("/cuenta/seguridad")}>
            Activar 2FA
          </Button>
        )}
      </div>

      <AlertDialog.Backdrop isOpen={open} onOpenChange={(v) => !v && close()}>
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[500px]">
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>Restablecer el panel de fábrica</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="flex flex-col gap-4">
              <div className="text-[13px] text-muted">
                <p>Se borra:</p>
                <ul className="mt-1.5 list-disc space-y-0.5 pl-5">
                  <li>Todos los servidores y proxies de este panel: se apagan y se quitan sus servicios.</li>
                  <li>Workflows, respaldos, historial de configuración y avisos.</li>
                  <li>Las demás cuentas, los roles, las invitaciones y todas las sesiones, también esta.</li>
                  <li>Las máquinas vinculadas. Sus servidores siguen funcionando allá, pero dejan de verse aquí.</li>
                  <li>El registro de auditoría y de accesos.</li>
                </ul>
                <p className="mt-2">Se conservan tu cuenta (contraseña y 2FA) y la configuración de instalación: puerto, dirección y HTTPS.</p>
              </div>
              <Toggle on={wipe} onChange={setWipe} disabled={busy} label="Borrar también las carpetas de los servidores">
                <span className="text-[13px]">Borrar también las carpetas de los servidores</span>
              </Toggle>
              {wipe && (
                <p className="-mt-2 flex items-start gap-2 text-xs text-danger">
                  <IconAlertTriangle className="mt-px size-3.5 shrink-0" />
                  Los mundos, plugins y configuraciones se pierden. Las carpetas fuera de la de servidores no se tocan.
                </p>
              )}
              <TextField value={pw} onChange={(v) => (setPw(v), setErr(""))} type="password" isDisabled={busy}>
                <Label>Tu contraseña</Label>
                <Input autoComplete="current-password" />
              </TextField>
              <div className="flex flex-col gap-1.5">
                <p className="text-[13px] text-muted">Código de tu app de autenticación</p>
                <CodeField value={code} onChange={(v) => (setCode(v), setErr(""))} invalid={!!err} disabled={busy} />
              </div>
              <TextField value={typed} onChange={setTyped} isDisabled={busy}>
                <Label>
                  Escribe <span className="font-mono">restablecer</span> para confirmar
                </Label>
                <Input autoComplete="off" />
              </TextField>
              {err && <p className="text-[13px] text-danger">{err}</p>}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button variant="secondary" isDisabled={busy} onPress={close}>
                Cancelar
              </Button>
              <Button variant="danger" isPending={busy} isDisabled={!ok} onPress={() => void go()}>
                {({ isPending }) => (
                  <>
                    {isPending && <Spinner color="current" size="sm" />}
                    {isPending ? "Restableciendo…" : "Restablecer"}
                  </>
                )}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </>
  );
}
