import { useState, type FormEvent } from "react";
import { useLogin, useSetup } from "../api/queries";
import { Button, ErrorText, Field, Input } from "../components/ui";

/** SignIn is the first-run setup form or the sign-in form. */
export default function SignIn({ setup }: { setup: boolean }) {
  const login = useLogin();
  const create = useSetup();
  const m = setup ? create : login;
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const mismatch = setup && confirm !== "" && confirm !== password;

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (mismatch) return;
    m.mutate({ username, password });
  };

  return (
    <div className="flex min-h-screen items-center justify-center px-4">
      <form onSubmit={submit} className="flex w-full max-w-sm flex-col gap-4 rounded-2xl border border-border bg-panel p-6">
        <div className="flex items-center gap-2">
          <img src="/favicon.svg" alt="" className="h-7 w-7" />
          <span className="text-lg font-semibold">Riskwatch</span>
        </div>
        {setup ? (
          <div>
            <h1 className="text-base font-semibold">Create the admin account</h1>
            <p className="mt-1 text-sm text-muted">
              This is a new Riskwatch server. The first account is an admin; add other people later under Users.
            </p>
          </div>
        ) : (
          <h1 className="text-base font-semibold">Sign in</h1>
        )}
        <Field label="Username">
          <Input autoFocus autoComplete="username" value={username} onChange={(e) => setUsername(e.target.value)} required />
        </Field>
        <Field label="Password" hint={setup ? "At least 8 characters." : undefined}>
          <Input
            type="password"
            autoComplete={setup ? "new-password" : "current-password"}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            required
          />
        </Field>
        {setup && (
          <Field label="Confirm password" hint={mismatch ? "Passwords don't match." : undefined}>
            <Input type="password" autoComplete="new-password" value={confirm} onChange={(e) => setConfirm(e.target.value)} required />
          </Field>
        )}
        <ErrorText error={m.error} />
        <Button type="submit" variant="primary" disabled={m.isPending || mismatch} className="justify-center py-1.5">
          {m.isPending ? "…" : setup ? "Create admin and sign in" : "Sign in"}
        </Button>
      </form>
    </div>
  );
}
