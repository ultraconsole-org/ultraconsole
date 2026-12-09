import { Button, Input, TextField } from "@heroui/react";
import { IconPlus, IconSearch } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useState } from "react";
import { EASE } from "../../ui";
import { Dot, Page, PageHeader, UnderTabs, stagger } from "../common";
import { navigate, usePath } from "../router";
import { useTeam, type Role } from "../team";
import { RoleEditor, RolesView, blank } from "./Roles";
import { UsersView } from "./Usuarios";

type Tab = "users" | "roles";
const ORDER: Record<Tab, number> = { users: 0, roles: 1 };

/** Cambia el contenido sin mover lo de alrededor: la cabecera y las pestañas se quedan quietas. */
const swap = {
  enter: (dir: number) => ({ opacity: 0, x: dir * 16 }),
  center: { opacity: 1, x: 0, transition: { duration: 0.22, ease: EASE } },
  exit: (dir: number) => ({ opacity: 0, x: dir * -16, transition: { duration: 0.14, ease: EASE } }),
};
const fade = { initial: { opacity: 0 }, animate: { opacity: 1 }, exit: { opacity: 0 }, transition: { duration: 0.14, ease: EASE } };

/** Usuarios y roles: una sola página con dos pestañas (/usuarios y /roles). */
export function Equipo() {
  const team = useTeam();
  const tab: Tab = usePath() === "/roles" ? "roles" : "users";
  const [last, setLast] = useState(tab);
  const [dir, setDir] = useState(1);
  if (last !== tab) {
    setDir(ORDER[tab] > ORDER[last] ? 1 : -1);
    setLast(tab);
  }

  const [q, setQ] = useState("");
  const [inviting, setInviting] = useState(false);
  const [editing, setEditing] = useState<Role | null>(null);

  if (editing) return <RoleEditor key={editing.id} initial={editing} onClose={() => setEditing(null)} />;

  const pending = team.members.filter((m) => m.status === "invited").length;
  const no2fa = team.members.filter((m) => m.status === "active" && !m.twofa).length;

  return (
    <Page>
      <PageHeader
        title="Usuarios y roles"
        meta={
          <AnimatePresence mode="wait" initial={false}>
            <motion.span key={tab} {...fade} className="flex flex-wrap items-center gap-3">
              {tab === "users" ? (
                <>
                  <span>
                    <span className="num text-foreground">{team.members.length}</span> cuentas
                  </span>
                  {pending > 0 && (
                    <>
                      <Dot />
                      <span className="text-warning">{pending} sin aceptar</span>
                    </>
                  )}
                  {no2fa > 0 && (
                    <>
                      <Dot />
                      <span>{no2fa} sin verificación en dos pasos</span>
                    </>
                  )}
                </>
              ) : (
                <span>
                  <span className="num text-foreground">{team.roles.length}</span> roles
                </span>
              )}
            </motion.span>
          </AnimatePresence>
        }
      >
        <AnimatePresence mode="wait" initial={false}>
          <motion.span key={tab} {...fade}>
            {tab === "users" ? (
              <Button size="sm" variant="primary" onPress={() => setInviting(true)}>
                <IconPlus /> Invitar usuario
              </Button>
            ) : (
              <Button size="sm" variant="primary" onPress={() => setEditing(blank())}>
                <IconPlus /> Crear rol
              </Button>
            )}
          </motion.span>
        </AnimatePresence>
      </PageHeader>

      <motion.div variants={stagger.item} className="flex h-11 items-end justify-between gap-4">
        <UnderTabs
          id="team-tabs"
          value={tab}
          onChange={(v) => navigate(v === "users" ? "/usuarios" : "/roles")}
          tabs={[
            { id: "users", label: "Usuarios", count: team.members.length },
            { id: "roles", label: "Roles", count: team.roles.length },
          ]}
        />
        <AnimatePresence initial={false}>
          {tab === "users" && (
            <motion.div key="search" {...fade} className="mb-1.5">
              <TextField aria-label="Buscar usuario" value={q} onChange={setQ} className="w-64">
                <div className="relative">
                  <IconSearch className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-subtle" />
                  <Input placeholder="Buscar por nombre o email" className="pl-8" />
                </div>
              </TextField>
            </motion.div>
          )}
        </AnimatePresence>
      </motion.div>

      <motion.div variants={stagger.item} className="relative">
        <AnimatePresence mode="wait" initial={false} custom={dir}>
          <motion.div key={tab} custom={dir} variants={swap} initial="enter" animate="center" exit="exit">
            {tab === "users" ? <UsersView q={q} inviting={inviting} setInviting={setInviting} /> : <RolesView onEdit={setEditing} />}
          </motion.div>
        </AnimatePresence>
      </motion.div>
    </Page>
  );
}
