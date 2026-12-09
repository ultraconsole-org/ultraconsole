import { AlertDialog, Button, Dropdown, FieldError, Input, Label, Spinner, TextField, toast } from "@heroui/react";
import { IconArrowLeft, IconCopy, IconDots, IconLock, IconPencil, IconTrash } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useState } from "react";
import { EASE } from "../../ui";
import { Dot, Page, PageHeader, Panel, stagger } from "../common";
import { getServers } from "../servers";
import { Check } from "../setup/ui";
import { messageOf } from "../api";
import { GLOBAL_PERMS, OWNER_ONLY, PAGES, act, canGive, deleteRole, membersWith, saveRole, useAccess, useTeam, view, type Role } from "../team";

function scopeText(r: Role) {
  if (r.servers === "all") return "Todos los servidores";
  const names = r.servers.map((id) => getServers().find((s) => s.id === id)?.name).filter(Boolean);
  return names.length ? names.join(", ") : "Ningún servidor";
}
function reach(r: Role) {
  const pages = PAGES.filter((p) => r.perms.includes(view(p.id))).length;
  const acts = PAGES.reduce((n, p) => n + p.actions.filter((a) => r.perms.includes(act(p.id, a.id))).length, 0);
  const glob = GLOBAL_PERMS.filter((g) => r.perms.includes(g.id)).length;
  return { pages, acts, glob };
}

/* ======================= Editor ======================= */

type Level = "none" | "view" | "all";

function LevelPick({ value, onChange, allowed, label }: { value: Level; onChange: (l: Level) => void; allowed: Record<Level, boolean>; label: string }) {
  const opts: [Level, string][] = [
    ["none", "Sin acceso"],
    ["view", "Ver"],
    ["all", "Todo"],
  ];
  return (
    <div role="radiogroup" aria-label={`Acceso a ${label}`} className="flex rounded-md border border-line p-0.5">
      {opts.map(([k, l]) => (
        <button
          key={k}
          type="button"
          role="radio"
          aria-checked={value === k}
          disabled={!allowed[k]}
          onClick={() => onChange(k)}
          className={`h-7 rounded px-2.5 text-[12.5px] transition-colors disabled:cursor-not-allowed disabled:opacity-40 ${value === k ? "bg-[#1a1a1a] text-foreground" : "text-muted enabled:hover:text-foreground"}`}
        >
          {l}
        </button>
      ))}
    </div>
  );
}

export function RoleEditor({ initial, onClose }: { initial: Role; onClose: () => void }) {
  const team = useTeam();
  const access = useAccess();
  const isNew = !initial.id;
  const [name, setName] = useState(initial.name);
  const [perms, setPerms] = useState(new Set(initial.perms));
  const [servers, setServers] = useState<"all" | string[]>(initial.servers);
  const [err, setErr] = useState<string | null>(null);
  // Solo se da lo que uno tiene, en los servidores elegidos (el servidor lo vuelve a comprobar).
  const can = (p: string) => canGive(access, p, servers);
  const [touched, setTouched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [leaving, setLeaving] = useState(false);
  const all = getServers();
  const affected = isNew ? [] : membersWith(initial.id);

  const dirty = name !== initial.name || JSON.stringify([...perms].sort()) !== JSON.stringify([...initial.perms].sort()) || JSON.stringify(servers) !== JSON.stringify(initial.servers);
  const nameErr = !name.trim() ? "Ponle un nombre." : team.roles.some((r) => r.id !== initial.id && r.name.trim().toLowerCase() === name.trim().toLowerCase()) ? "Ya hay un rol con ese nombre." : null;
  const permErr = perms.size === 0 ? "Elige al menos una página." : null;
  const srvErr = servers !== "all" && servers.length === 0 ? "Elige al menos un servidor." : null;

  const toggle = (ids: string[], on: boolean) =>
    setPerms((s) => {
      const n = new Set(s);
      ids.forEach((id) => (on ? can(id) && n.add(id) : n.delete(id)));
      return n;
    });
  const levelOf = (pid: string): Level => {
    const p = PAGES.find((x) => x.id === pid)!;
    if (!perms.has(view(pid))) return "none";
    return p.actions.length && p.actions.every((a) => perms.has(act(pid, a.id))) ? "all" : "view";
  };
  const setLevel = (pid: string, l: Level) => {
    const p = PAGES.find((x) => x.id === pid)!;
    const acts = p.actions.map((a) => act(pid, a.id));
    setPerms((s) => {
      const n = new Set(s);
      [view(pid), ...acts].forEach((x) => n.delete(x));
      if (l !== "none") n.add(view(pid));
      if (l === "all") acts.forEach((x) => can(x) && n.add(x));
      return n;
    });
  };

  const save = async () => {
    setTouched(true);
    if (nameErr || permErr || srvErr) return;
    setBusy(true);
    setErr(null);
    try {
      await saveRole({ id: initial.id, name: name.trim(), perms: [...perms].filter(can), servers });
    } catch (e) {
      setBusy(false);
      return setErr(messageOf(e));
    }
    setBusy(false);
    toast.success(isNew ? `Rol ${name.trim()} creado` : `${name.trim()} guardado`, {
      description: affected.length ? `Ya aplica a ${affected.map((m) => m.name.split(" ")[0]).join(", ")}` : isNew ? "Dáselo a alguien desde Usuarios" : undefined,
    });
    onClose();
  };

  const r = reach({ ...initial, perms: [...perms], servers });
  return (
    <Page>
      <PageHeader
        title={isNew ? "Nuevo rol" : name || initial.name}
        meta={
          <>
            <button onClick={() => (dirty ? setLeaving(true) : onClose())} className="flex items-center gap-1 hover:text-foreground">
              <IconArrowLeft className="size-3.5" /> Roles
            </button>
            {!isNew && (
              <>
                <Dot />
                <span>{affected.length ? `${affected.length} ${affected.length === 1 ? "usuario lo tiene" : "usuarios lo tienen"}` : "Nadie lo tiene"}</span>
              </>
            )}
          </>
        }
      >
        <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => (dirty ? setLeaving(true) : onClose())}>
          {dirty ? "Descartar" : "Volver"}
        </Button>
        <Button size="sm" variant="primary" isPending={busy} isDisabled={!dirty && !isNew} onPress={save}>
          {({ isPending }) => (
            <>
              {isPending && <Spinner color="current" size="sm" />}
              {isPending ? "Guardando" : isNew ? "Crear rol" : "Guardar"}
            </>
          )}
        </Button>
      </PageHeader>

      {err && <p className="-mt-2 mb-4 rounded-md border border-danger/40 bg-danger/10 px-3 py-2 text-[13px] text-danger">{err}</p>}
      <div className="grid grid-cols-[minmax(0,1fr)_300px] items-start gap-6">
        <div className="flex min-w-0 flex-col gap-6">
          <motion.div variants={stagger.item}>
            <Panel title="Rol">
              <div className="flex flex-col gap-5">
                <TextField value={name} onChange={setName} isInvalid={touched && !!nameErr} isDisabled={busy} className="max-w-sm">
                  <Label>Nombre</Label>
                  <Input placeholder="Moderador de eventos" />
                  <FieldError>{nameErr}</FieldError>
                </TextField>
                <div className="flex flex-col gap-2">
                  <span className="text-[13px] font-medium">Servidores</span>
                  <div className="flex flex-col gap-2">
                    <Check on={servers === "all"} onChange={(v) => setServers(v ? "all" : [])}>
                      Todos, también los que se agreguen después
                    </Check>
                    {servers !== "all" && (
                      <div className="ml-6 flex flex-wrap gap-x-5 gap-y-2">
                        {all.map((s) => (
                          <Check key={s.id} on={servers.includes(s.id)} onChange={(v) => setServers(v ? [...servers, s.id] : servers.filter((x) => x !== s.id))}>
                            {s.name}
                            {s.kind === "proxy" && <span className="text-subtle"> · proxy</span>}
                          </Check>
                        ))}
                      </div>
                    )}
                    {touched && srvErr && <p className="text-xs text-danger">{srvErr}</p>}
                  </div>
                </div>
              </div>
            </Panel>
          </motion.div>

          <motion.div variants={stagger.item}>
            <Panel title="Páginas de cada servidor" bodyClass="p-0">
              <ul>
                {PAGES.map((p) => {
                  const l = levelOf(p.id);
                  const acts = p.actions.map((a) => act(p.id, a.id));
                  return (
                    <li key={p.id} className="border-b border-line px-5 py-3 last:border-b-0">
                      <div className="flex items-center gap-4">
                        <span className="min-w-0 flex-1 text-[13.5px]">
                          {p.label}
                          {(p.proxy || p.server) && <span className="text-xs text-subtle"> · {p.proxy ? "solo proxies" : "solo servidores"}</span>}
                        </span>
                        <LevelPick
                          label={p.label}
                          value={l}
                          onChange={(x) => setLevel(p.id, x)}
                          allowed={{ none: true, view: can(view(p.id)), all: !!p.actions.length && can(view(p.id)) && acts.every(can) }}
                        />
                      </div>
                      <AnimatePresence initial={false}>
                        {l !== "none" && p.actions.length > 0 && (
                          <motion.div initial={{ height: 0, opacity: 0 }} animate={{ height: "auto", opacity: 1 }} exit={{ height: 0, opacity: 0 }} transition={{ duration: 0.2, ease: EASE }} className="overflow-hidden">
                            <div className="flex flex-wrap gap-x-6 gap-y-2 pt-3">
                              {p.actions.map((a) => {
                                const id = act(p.id, a.id);
                                return can(id) ? (
                                  <Check key={a.id} on={perms.has(id)} onChange={(v) => toggle([id], v)}>
                                    {a.label}
                                  </Check>
                                ) : (
                                  <span key={a.id} className="flex items-center gap-1.5 text-[13px] text-subtle">
                                    <IconLock className="size-3.5" /> {a.label} · no lo tienes
                                  </span>
                                );
                              })}
                            </div>
                          </motion.div>
                        )}
                      </AnimatePresence>
                    </li>
                  );
                })}
              </ul>
              {touched && permErr && <p className="border-t border-line px-5 py-2.5 text-xs text-danger">{permErr}</p>}
            </Panel>
          </motion.div>

          <motion.div variants={stagger.item}>
            <Panel title="Panel" bodyClass="p-0">
              <ul>
                {GLOBAL_PERMS.map((g) => (
                  <li key={g.id} className="flex items-start gap-4 border-b border-line px-5 py-3 last:border-b-0">
                    <span className="min-w-0 flex-1">
                      <span className="block text-[13.5px]">{g.label}</span>
                      <span className="block text-xs text-subtle">{g.desc}</span>
                    </span>
                    {can(g.id) ? (
                      <Check on={perms.has(g.id)} onChange={(v) => toggle([g.id], v)}>
                        <span className="sr-only">{g.label}</span>
                      </Check>
                    ) : (
                      <span className="flex items-center gap-1 text-xs text-subtle">
                        <IconLock className="size-3.5" /> No lo tienes
                      </span>
                    )}
                  </li>
                ))}
              </ul>
            </Panel>
          </motion.div>
        </div>

        <motion.aside variants={stagger.item} className="sticky top-6 flex flex-col gap-4">
          <Panel title="Resumen">
            <dl className="flex flex-col gap-3 text-[13px]">
              <div>
                <dt className="text-xs text-subtle">Dónde</dt>
                <dd>{scopeText({ ...initial, servers })}</dd>
              </div>
              <div>
                <dt className="text-xs text-subtle">Páginas</dt>
                <dd>
                  <span className="num">{r.pages}</span> de {PAGES.length} · <span className="num">{r.acts}</span> acciones
                </dd>
              </div>
              <div>
                <dt className="text-xs text-subtle">Panel</dt>
                <dd>{r.glob ? GLOBAL_PERMS.filter((g) => perms.has(g.id)).map((g) => g.label).join(", ") : "Nada"}</dd>
              </div>
              {perms.has("users.manage") && (
                <p className="text-xs text-warning">Quien tenga este rol podrá dar roles a otros, pero solo con permisos que él mismo tenga.</p>
              )}
            </dl>
          </Panel>
          <div className="rounded-lg border border-line px-4 py-3.5">
            <p className="flex items-center gap-1.5 text-[13px]">
              <IconLock className="size-3.5 text-subtle" /> Solo el propietario
            </p>
            <ul className="mt-2 flex flex-col gap-1 text-xs text-subtle">
              {OWNER_ONLY.map((o) => (
                <li key={o}>{o}</li>
              ))}
            </ul>
          </div>
        </motion.aside>
      </div>

      <AlertDialog.Backdrop isOpen={leaving} onOpenChange={setLeaving}>
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[400px]">
            <AlertDialog.Header>
              <AlertDialog.Icon status="warning" />
              <AlertDialog.Heading>¿Descartar los cambios?</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-sm text-muted">{isNew ? "El rol no se crea." : "El rol se queda como estaba."}</AlertDialog.Body>
            <AlertDialog.Footer>
              <Button variant="secondary" onPress={() => setLeaving(false)}>
                Seguir editando
              </Button>
              <Button variant="danger" onPress={() => (setLeaving(false), onClose())}>
                Descartar
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </Page>
  );
}

/* ======================= Lista ======================= */

export const blank = (): Role => ({ id: "", name: "", perms: [], servers: "all", createdAt: Date.now(), grantable: true, editable: true });

/** Lista de roles. La cabecera y las pestañas las pone Equipo; editar abre RoleEditor desde allí. */
export function RolesView({ onEdit }: { onEdit: (r: Role) => void }) {
  const team = useTeam();
  const access = useAccess();
  const setEditing = onEdit;
  const [removing, setRemoving] = useState<Role | null>(null);
  const [busy, setBusy] = useState(false);
  const canEdit = (r: Role) => !r.owner && r.editable;

  const affected = removing ? membersWith(removing.id) : [];
  const doRemove = async () => {
    if (!removing) return;
    setBusy(true);
    try {
      await deleteRole(removing.id);
    } catch (e) {
      setBusy(false);
      return toast.danger(`No se pudo borrar ${removing.name}`, { description: messageOf(e) });
    }
    setBusy(false);
    toast.success(`Rol ${removing.name} borrado`, { description: affected.length ? `${affected.length} ${affected.length === 1 ? "usuario lo perdió" : "usuarios lo perdieron"}` : undefined });
    setRemoving(null);
  };

  return (
    <>
      <div>
        <Panel bodyClass="p-0">
          <div className="grid grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_220px_minmax(0,1fr)_40px] gap-4 border-b border-line px-5 py-2.5 text-xs text-subtle">
            <span>Rol</span>
            <span>Dónde</span>
            <span>Alcance</span>
            <span>Quién lo tiene</span>
            <span />
          </div>
          <ul>
            <AnimatePresence initial={false}>
              {team.roles.map((r) => {
                const who = membersWith(r.id);
                const x = reach(r);
                const editable = canEdit(r);
                return (
                  <motion.li
                    key={r.id}
                    layout="position"
                    exit={{ opacity: 0, height: 0 }}
                    transition={{ duration: 0.2, ease: EASE }}
                    className="grid grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_220px_minmax(0,1fr)_40px] items-center gap-4 border-b border-line px-5 py-3 text-[13px] last:border-b-0"
                  >
                    <button disabled={!editable} onClick={() => setEditing(r)} className="flex min-w-0 items-center gap-2 text-left text-[13.5px] enabled:hover:text-accent-text">
                      {r.owner && <IconLock className="size-3.5 shrink-0 text-subtle" />}
                      <span className="truncate">{r.name}</span>
                    </button>
                    <span className="truncate text-muted">{scopeText(r)}</span>
                    <span className="text-muted">{r.owner ? "Todo, siempre" : `${x.pages} ${x.pages === 1 ? "página" : "páginas"} · ${x.acts} ${x.acts === 1 ? "acción" : "acciones"}${x.glob ? ` · ${x.glob} del panel` : ""}`}</span>
                    <span className="truncate text-muted">{who.length ? who.map((m) => m.name.split(" ")[0]).join(", ") : <span className="text-subtle">Nadie</span>}</span>
                    {r.owner ? (
                      <span />
                    ) : (
                      <Dropdown>
                        <Dropdown.Trigger aria-label={`Acciones de ${r.name}`} className="grid size-8 place-items-center rounded-md text-muted transition-colors hover:bg-[#161616] hover:text-foreground">
                          <IconDots className="size-4" />
                        </Dropdown.Trigger>
                        <Dropdown.Popover placement="bottom end" className="min-w-48">
                          <Dropdown.Menu
                            disabledKeys={editable ? [] : ["edit", "remove"]}
                            onAction={(k) => {
                              if (k === "edit") setEditing(r);
                              if (k === "copy") setEditing({ ...blank(), name: `${r.name} (copia)`, servers: r.servers, perms: r.perms.filter((p) => canGive(access, p, r.servers)) });
                              if (k === "remove") setRemoving(r);
                            }}
                          >
                            <Dropdown.Item id="edit" textValue="Editar">
                              <IconPencil className="size-4 text-muted" />
                              <Label>{editable ? "Editar" : "Editar · tiene más permisos que tú"}</Label>
                            </Dropdown.Item>
                            <Dropdown.Item id="copy" textValue="Duplicar">
                              <IconCopy className="size-4 text-muted" />
                              <Label>Duplicar</Label>
                            </Dropdown.Item>
                            <Dropdown.Item id="remove" textValue="Borrar" variant="danger">
                              <IconTrash className="size-4 text-danger" />
                              <Label>Borrar</Label>
                            </Dropdown.Item>
                          </Dropdown.Menu>
                        </Dropdown.Popover>
                      </Dropdown>
                    )}
                  </motion.li>
                );
              })}
            </AnimatePresence>
          </ul>
        </Panel>
      </div>

      <AlertDialog.Backdrop isOpen={!!removing} onOpenChange={(v) => !v && !busy && setRemoving(null)}>
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[420px]">
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>¿Borrar el rol {removing?.name}?</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="text-sm text-muted">
              {affected.length ? (
                <>
                  <p>Lo pierden ahora:</p>
                  <ul className="mt-2 flex flex-col gap-1 text-foreground">
                    {affected.map((m) => (
                      <li key={m.id}>
                        {m.name} <span className="text-subtle">· {m.email}</span>
                      </li>
                    ))}
                  </ul>
                </>
              ) : (
                <p>Nadie lo tiene.</p>
              )}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button variant="secondary" isDisabled={busy} onPress={() => setRemoving(null)}>
                Cancelar
              </Button>
              <Button variant="danger" isPending={busy} onPress={doRemove}>
                {({ isPending }) => (
                  <>
                    {isPending && <Spinner color="current" size="sm" />}
                    Borrar rol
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
