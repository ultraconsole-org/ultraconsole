import { AlertDialog, Button, Checkbox, Input, Label, Spinner, TextField, toast } from "@heroui/react";
import { IconDice5 } from "@tabler/icons-react";
import { useEffect, useState, type ReactNode } from "react";
import { api, ApiError, messageOf } from "../api";
import { navigate } from "../router";
import { useServer } from "../server";
import { randomName } from "../setup/data";
import { sizeOf } from "../zip";
import { fetchNodes, type MachineNode } from "./Maquinas";
import { hasTwofa, useMe } from "../auth";
import { CodeField } from "./Cuenta";
import { useServerActions } from "./AjustesServidor";

type After = "keep" | "remove" | "delete";

type Check = {
  machine: string;
  dir: string;
  port: number;
  portNote?: string;
  free: number;
  bytes: number;
  online: boolean;
  workflows: number;
  backups: number;
  backupBytes: number;
  history: boolean;
  historyBytes: number;
  total: number;
};

function Row({ title, desc, children }: { title: string; desc: ReactNode; children: ReactNode }) {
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

function Opt({ on, set, label, desc, disabled }: { on: boolean; set: (v: boolean) => void; label: string; desc: string; disabled?: boolean }) {
  return (
    <Checkbox isSelected={on} onChange={set} isDisabled={disabled} className="items-start">
      <Checkbox.Content className="flex items-start gap-2.5">
        <Checkbox.Control className="mt-0.5">
          <Checkbox.Indicator />
        </Checkbox.Control>
        <span className="min-w-0">
          <span className="block text-[13px]">{label}</span>
          <span className="block text-xs text-subtle">{desc}</span>
        </span>
      </Checkbox.Content>
    </Checkbox>
  );
}

const migrating = new Set<string>();

/** Sigue el trabajo en segundo plano: el aviso queda aunque se cambie de página. */
async function follow(job: string, from: string, machine: string) {
  const key = toast(`Migrando ${from} a ${machine}`, { description: "Puede tardar un rato. Sigue en segundo plano; te aviso al terminar.", isLoading: true, timeout: 0 });
  try {
    for (;;) {
      await new Promise((r) => setTimeout(r, 2000));
      const j = await api.get<{ done: boolean; error?: string; result?: { id?: string; port?: number; warn?: string } }>(`/api/jobs/${encodeURIComponent(job)}`);
      if (!j.done) continue;
      toast.close(key);
      if (j.error) throw new Error(j.error);
      const id = j.result?.id;
      toast.success(`${from} está en ${machine}`, {
        description: j.result?.warn || `En línea en el puerto ${j.result?.port ?? ""}.`,
        timeout: 0,
        actionProps: id ? { children: "Abrir", onPress: () => navigate(`/s/${encodeURIComponent(id)}`) } : undefined,
      });
      return;
    }
  } catch (e) {
    toast.close(key);
    toast.danger(`No se pudo migrar ${from}`, { description: messageOf(e), timeout: 0 });
  } finally {
    migrating.delete(from);
  }
}

function MigrateModal({ open, onClose, targets }: { open: boolean; onClose: () => void; targets: { id: string; name: string; online: boolean }[] }) {
  const { info } = useServer();
  const [node, setNode] = useState("");
  const [name, setName] = useState("");
  const [port, setPort] = useState(0);
  const [wf, setWf] = useState(true);
  const [bk, setBk] = useState(true);
  const [hist, setHist] = useState(true);
  const [after, setAfter] = useState<After>("remove");
  const [code, setCode] = useState("");
  const [pw, setPw] = useState("");
  const twofa = hasTwofa(useMe());
  const canDelete = useServerActions().remove;
  const here = info.node?.name ?? "esta máquina";
  const [check, setCheck] = useState<Check | null>(null);
  const [checkErr, setCheckErr] = useState<{ field?: string; msg: string } | null>(null);
  const [checking, setChecking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [seeded, setSeeded] = useState(false);
  if (open && !seeded) {
    setSeeded(true);
    setNode(targets.find((t) => t.online)?.id ?? targets[0]?.id ?? "");
    setName(info.name);
    setPort(info.port);
    setAfter("remove");
    setCode("");
    setPw("");
    setCheck(null);
    setCheckErr(null);
  }
  if (!open && seeded) setSeeded(false);

  const body = { node, name: name.trim(), port, workflows: wf, backups: bk, history: hist, remove: after !== "keep", delete: after === "delete" };
  const key = JSON.stringify(body);
  useEffect(() => {
    if (!open || !body.name) return;
    let live = true;
    setChecking(true);
    const t = setTimeout(() => {
      api
        .post<Check>(`/api/servers/${encodeURIComponent(info.id)}/migrate/check`, body)
        .then((r) => {
          if (!live) return;
          setCheck(r);
          setCheckErr(null);
        })
        .catch((e) => {
          if (!live) return;
          setCheck(null);
          setCheckErr({ field: e instanceof ApiError ? e.field : undefined, msg: messageOf(e) });
        })
        .finally(() => live && setChecking(false));
    }, 350);
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [open, key]); // eslint-disable-line react-hooks/exhaustive-deps

  const portTaken = !!check?.portNote;
  const proof = after !== "delete" || (twofa ? code.length === 6 : pw.length > 0);
  const ok = !!check && !checkErr && !portTaken && !checking && proof;
  const machine = targets.find((t) => t.id === node)?.name ?? "";

  const go = async () => {
    if (!ok) return;
    setBusy(true);
    try {
      const { job } = await api.post<{ job: string }>(`/api/servers/${encodeURIComponent(info.id)}/migrate`, after === "delete" ? { ...body, ...(twofa ? { code } : { password: pw }) } : body);
      migrating.add(info.name);
      onClose();
      void follow(job, info.name, machine);
    } catch (e) {
      setCheckErr({ field: e instanceof ApiError ? e.field : undefined, msg: messageOf(e) });
    } finally {
      setBusy(false);
    }
  };

  const nameErr = checkErr?.field === "name" ? checkErr.msg : null;
  const portErr = checkErr?.field === "port" ? checkErr.msg : null;
  const delErr = checkErr && (checkErr.field === "delete" || /c[oó]digo|contraseña/i.test(checkErr.msg)) ? checkErr.msg : null;
  const otherErr = checkErr && !delErr && checkErr.field !== "name" && checkErr.field !== "port" ? checkErr.msg : null;
  const afterOpts: { v: After; label: string; desc: string; danger?: boolean }[] = [
    { v: "remove", label: "Sale del panel", desc: `Sus archivos se quedan en ${here}, por si los necesitas.` },
    { v: "keep", label: "Se queda apagado", desc: "Sigue en el panel sin arrancar solo. La copia necesita otro nombre." },
    ...(canDelete ? [{ v: "delete" as After, label: "Se borra", desc: `Se borra su carpeta en ${here}. No se puede deshacer.`, danger: true }] : []),
  ];

  return (
    <AlertDialog.Backdrop isOpen={open} onOpenChange={(v) => !v && !busy && onClose()}>
      <AlertDialog.Container>
        <AlertDialog.Dialog className="sm:max-w-[520px]">
          <AlertDialog.Header>
            <AlertDialog.Heading>Migrar {info.name}</AlertDialog.Heading>
          </AlertDialog.Header>
          <AlertDialog.Body className="flex flex-col gap-4">
            <p className="text-[13px] text-muted">Se apaga, se copia entero a la otra máquina y se enciende allá.</p>

            <div>
              <p className="mb-1.5 text-[13px] font-medium">Máquina</p>
              <div role="radiogroup" className="flex flex-col overflow-hidden rounded-lg border border-line">
                {targets.map((t) => (
                  <button
                    key={t.id || "panel"}
                    type="button"
                    role="radio"
                    aria-checked={node === t.id}
                    disabled={!t.online || busy}
                    onClick={() => setNode(t.id)}
                    className={`flex items-center justify-between border-b border-line px-3.5 py-2.5 text-left text-[13px] last:border-b-0 disabled:opacity-50 ${node === t.id ? "bg-[#1a1a1a]" : "hover:bg-[#141414]"}`}
                  >
                    <span>{t.name}</span>
                    <span className="text-xs text-subtle">{!t.online ? "Desconectada" : node === t.id ? "Elegida" : ""}</span>
                  </button>
                ))}
              </div>
            </div>

            <div className="flex items-start gap-3">
              <div className="flex flex-1 items-end gap-1.5">
                <TextField value={name} onChange={setName} isInvalid={!!nameErr} isDisabled={busy} className="flex-1">
                  <Label>Nuevo nombre</Label>
                  <Input />
                </TextField>
                <Button isIconOnly variant="ghost" size="sm" aria-label="Nombre al azar" className="mb-0.5" onPress={() => setName(randomName(info.kind === "proxy" ? "proxy" : "server"))}>
                  <IconDice5 className="size-4" />
                </Button>
              </div>
              <TextField value={String(port || "")} onChange={(v) => setPort(Number(v.replace(/\D/g, "").slice(0, 5)) || 0)} isInvalid={!!portErr || portTaken} isDisabled={busy} className="w-28">
                <Label>Puerto</Label>
                <Input className="num" />
              </TextField>
            </div>
            {nameErr && <p className="-mt-2 text-xs text-danger">{nameErr}</p>}
            {portErr && <p className="-mt-2 text-xs text-danger">{portErr}</p>}
            {portTaken && check && (
              <p className="-mt-2 flex items-center gap-2 text-xs">
                <span className="text-danger">{check.portNote}</span>
                <Button size="sm" variant="ghost" onPress={() => setPort(check.port)}>
                  Usar {check.port}
                </Button>
              </p>
            )}

            <div className="rounded-lg border border-line bg-[#0f0f0f] px-3.5 py-2.5 text-xs">
              {checking && !check ? (
                <span className="text-subtle">Revisando {machine}…</span>
              ) : check ? (
                <>
                  <p className="text-subtle">Quedará en</p>
                  <p className="mt-0.5 break-all font-mono text-[12px] text-foreground">{check.dir}</p>
                  <p className="mt-1.5 text-subtle">
                    {sizeOf(check.total)} a copiar · {sizeOf(check.free)} libres allá
                  </p>
                </>
              ) : (
                <span className="text-subtle">—</span>
              )}
            </div>

            <div className="flex flex-col gap-3">
              <Opt on={wf} set={setWf} disabled={busy || (check?.workflows ?? 1) === 0} label="Workflows" desc={check ? (check.workflows ? `${check.workflows} con su historial de ejecuciones` : "No tiene") : "Con su historial de ejecuciones"} />
              <Opt on={bk} set={setBk} disabled={busy || (check?.backups ?? 1) === 0} label="Respaldos" desc={check ? (check.backups ? `${check.backups} · ${sizeOf(check.backupBytes)}` : "No tiene") : "Los que están en Respaldos"} />
              <Opt on={hist} set={setHist} disabled={busy || (check ? !check.history : false)} label="Historial de configuración" desc={check ? (check.history ? `Versiones anteriores de los archivos · ${sizeOf(check.historyBytes)}` : "No tiene") : "Versiones anteriores de los archivos"} />
            </div>

            <div className="border-t border-line pt-4">
              <p className="text-[13px] font-medium">Al terminar, el original…</p>
              <p className="mt-0.5 text-xs text-subtle">Solo se aplica si la copia arrancó bien allá. Si algo falla, el original queda como estaba.</p>
              <div role="radiogroup" className="mt-2.5 flex flex-col overflow-hidden rounded-lg border border-line">
                {afterOpts.map((o) => {
                  const sel = after === o.v;
                  return (
                    <button
                      key={o.v}
                      type="button"
                      role="radio"
                      aria-checked={sel}
                      disabled={busy}
                      onClick={() => (setAfter(o.v), setCheckErr((e) => (e && (e.field === "delete" || /c[oó]digo|contraseña/i.test(e.msg)) ? null : e)))}
                      className={`flex items-start gap-3 border-b border-line px-3.5 py-2.5 text-left last:border-b-0 ${sel ? (o.danger ? "bg-[#1f1214]" : "bg-[#1a1a1a]") : "hover:bg-[#141414]"}`}
                    >
                      <span className={`mt-[3px] grid size-3.5 shrink-0 place-items-center rounded-full border ${sel ? (o.danger ? "border-danger" : "border-accent") : "border-line-strong"}`}>
                        {sel && <span className={`size-1.5 rounded-full ${o.danger ? "bg-danger" : "bg-accent"}`} />}
                      </span>
                      <span className="min-w-0">
                        <span className={`block text-[13px] ${o.danger ? "text-danger" : ""}`}>{o.label}</span>
                        <span className="block text-xs text-subtle">{o.desc}</span>
                      </span>
                    </button>
                  );
                })}
              </div>
              {after === "delete" && (
                <div className="mt-3 flex flex-col gap-2">
                  {twofa ? (
                    <>
                      <p className="text-[13px] text-muted">Para borrarlo, el código de tu app de autenticación</p>
                      <CodeField value={code} onChange={(v) => (setCode(v), setCheckErr(null))} invalid={!!delErr} disabled={busy} />
                    </>
                  ) : (
                    <TextField value={pw} onChange={(v) => (setPw(v), setCheckErr(null))} type="password" isDisabled={busy} isInvalid={!!delErr}>
                      <Label>Para borrarlo, tu contraseña</Label>
                      <Input autoComplete="current-password" />
                    </TextField>
                  )}
                  {delErr && <p className="text-xs text-danger">{delErr}</p>}
                </div>
              )}
            </div>

            {check?.online && <p className="text-xs text-warning">El servidor está encendido: se apagará para hacer la migración.</p>}
            {otherErr && <p className="text-[13px] text-danger">{otherErr}</p>}
          </AlertDialog.Body>
          <AlertDialog.Footer>
            <Button variant="secondary" isDisabled={busy} onPress={onClose}>
              Cancelar
            </Button>
            <Button variant={after === "delete" ? "danger" : "primary"} isPending={busy} isDisabled={!ok} onPress={() => void go()}>
              {({ isPending }) => (
                <>
                  {isPending && <Spinner color="current" size="sm" />}
                  {after === "delete" ? "Migrar y borrar el original" : "Migrar"}
                </>
              )}
            </Button>
          </AlertDialog.Footer>
        </AlertDialog.Dialog>
      </AlertDialog.Container>
    </AlertDialog.Backdrop>
  );
}

/** Sección Migrar de Ajustes: a otra máquina vinculada, o un acceso a Máquinas si no hay ninguna. */
export function MigrateSection() {
  const { info } = useServer();
  const [nodes, setNodes] = useState<MachineNode[] | null>(null);
  const [failed, setFailed] = useState(false);
  const [open, setOpen] = useState(false);
  useEffect(() => {
    fetchNodes()
      .then((v) => setNodes(v.nodes))
      .catch(() => (setNodes([]), setFailed(true)));
  }, []);
  const here = info.node?.id ?? "";
  const targets = [...(here ? [{ id: "", name: "Este panel", online: true }] : []), ...(nodes ?? []).filter((n) => n.id !== here).map((n) => ({ id: n.id, name: n.name, online: n.online }))];
  if (nodes === null)
    return (
      <Row title="Migrar a otra máquina" desc="Buscando máquinas vinculadas…">
        <Spinner size="sm" />
      </Row>
    );
  if (!targets.length)
    return (
      <Row title="Migrar a otra máquina" desc={failed ? "No se pudieron leer las máquinas vinculadas." : "No hay otra máquina vinculada al panel."}>
        <Button size="sm" variant="secondary" onPress={() => navigate("/maquinas")}>
          Vincular una máquina
        </Button>
      </Row>
    );
  return (
    <>
      <Row title="Migrar a otra máquina" desc="Se apaga, se copia entero y se enciende allá. Puedes llevar sus workflows, respaldos e historial.">
        <Button size="sm" variant="secondary" isDisabled={migrating.has(info.name)} onPress={() => setOpen(true)}>
          Migrar…
        </Button>
      </Row>
      <MigrateModal open={open} onClose={() => setOpen(false)} targets={targets} />
    </>
  );
}
