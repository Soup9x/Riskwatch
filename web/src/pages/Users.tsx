import { useState, type FormEvent } from "react";
import { useDeleteUser, useRotateUserOutputs, useSaveUser, useUsers } from "../api/queries";
import type { Role, User } from "../api/types";
import { Badge, Button, Card, Checkbox, Drawer, Empty, ErrorText, Field, Input, PageHeader, Select } from "../components/ui";
import { relativeTime } from "../lib/time";
import { useUser } from "../lib/user";

export default function UsersPage() {
  const users = useUsers();
  const [edit, setEdit] = useState<User | "new" | null>(null);
  return (
    <section>
      <PageHeader
        title="Users"
        subtitle="Admins manage everything; viewers can browse the guide and use their own client URLs."
        actions={
          <Button variant="primary" onClick={() => setEdit("new")}>
            Add user
          </Button>
        }
      />
      <ErrorText error={users.error} />
      <Card>
        {users.data?.length === 0 && <Empty>No users.</Empty>}
        <table className="w-full text-sm">
          <thead className="text-left text-xs uppercase tracking-wide text-muted">
            <tr>
              <th className="pb-2 font-medium">Username</th>
              <th className="pb-2 font-medium">Role</th>
              <th className="pb-2 font-medium">Streams</th>
              <th className="pb-2 font-medium">Last sign-in</th>
              <th />
            </tr>
          </thead>
          <tbody className="divide-y divide-border">
            {users.data?.map((u) => (
              <tr key={u.id} className="hover:bg-panel-hover/50">
                <td className="py-2 font-medium">
                  {u.username} {!u.enabled && <Badge tone="warn">disabled</Badge>}
                </td>
                <td className="py-2">
                  <Badge tone={u.role === "admin" ? "ok" : "muted"}>{u.role}</Badge>
                </td>
                <td className="py-2 tabular-nums text-muted">{u.max_streams || "unlimited"}</td>
                <td className="py-2 text-muted">{relativeTime(u.last_login_at)}</td>
                <td className="py-2 text-right">
                  <Button variant="ghost" onClick={() => setEdit(u)}>
                    Edit
                  </Button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </Card>
      {edit && <UserDrawer user={edit === "new" ? null : edit} onClose={() => setEdit(null)} />}
    </section>
  );
}

function UserDrawer({ user, onClose }: { user: User | null; onClose: () => void }) {
  const me = useUser();
  const save = useSaveUser();
  const del = useDeleteUser();
  const rotate = useRotateUserOutputs();
  const [username, setUsername] = useState(user?.username ?? "");
  const [password, setPassword] = useState("");
  const [role, setRole] = useState<Role>(user?.role ?? "viewer");
  const [enabled, setEnabled] = useState(user?.enabled ?? true);
  const [maxStreams, setMaxStreams] = useState(String(user?.max_streams ?? 0));

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const input = {
      role,
      enabled,
      max_streams: Number(maxStreams) || 0,
      ...(user ? {} : { username }),
      ...(password ? { password } : {}),
    };
    save.mutate({ id: user?.id, input }, { onSuccess: onClose });
  };
  const self = user?.id === me.id;

  return (
    <Drawer title={user ? `Edit ${user.username}` : "Add user"} onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        {!user && (
          <Field label="Username" hint="Letters, digits, dot, dash or underscore.">
            <Input autoFocus value={username} onChange={(e) => setUsername(e.target.value)} required />
          </Field>
        )}
        <Field label={user ? "New password" : "Password"} hint={user ? "Leave empty to keep it. Setting one signs them out." : "At least 8 characters."}>
          <Input type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} required={!user} />
        </Field>
        <Field label="Role">
          <Select value={role} onChange={(e) => setRole(e.target.value as Role)}>
            <option value="viewer">Viewer: guide, search and their own client URLs</option>
            <option value="admin">Admin: everything</option>
          </Select>
        </Field>
        <Field label="Concurrent streams" hint="0 means no limit. Also the tuner count shown to Plex and Jellyfin.">
          <Input type="number" min={0} max={1000} value={maxStreams} onChange={(e) => setMaxStreams(e.target.value)} className="w-32" />
        </Field>
        {!self && <Checkbox label="Enabled (disabling signs them out and stops their streams)" checked={enabled} onChange={setEnabled} />}
        <ErrorText error={save.error ?? del.error ?? rotate.error} />
        {rotate.isSuccess && <p className="text-sm text-ok">Their client URLs were revoked; they'll find new ones under their account.</p>}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" variant="primary" disabled={save.isPending}>
            {user ? "Save" : "Add user"}
          </Button>
          {user && (
            <Button
              onClick={() => window.confirm(`Revoke ${user.username}'s playlist, guide, HDHomeRun and Xtream URLs?`) && rotate.mutate(user.id)}
            >
              Revoke client URLs
            </Button>
          )}
          {user && !self && (
            <Button
              variant="danger"
              className="ml-auto"
              onClick={() => window.confirm(`Delete ${user.username}?`) && del.mutate(user.id, { onSuccess: onClose })}
            >
              Delete
            </Button>
          )}
        </div>
      </form>
    </Drawer>
  );
}
