import { useState, type FormEvent, type ReactNode } from "react";
import { useLogin, useLoginTwoFactor, useSetup } from "../api/queries";
import type { TwoFactorChallenge } from "../api/types";
import { Button, ErrorText, Field, Input } from "../components/ui";
import { HexLogo } from "../components/icons";

/** SignIn is the first-run setup form or the sign-in form, with a second
 * step for a two-factor code. */
export default function SignIn({ setup }: { setup: boolean }) {
  const login = useLogin();
  const create = useSetup();
  const m = setup ? create : login;
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [challenge, setChallenge] = useState<TwoFactorChallenge | null>(null);
  const mismatch = setup && confirm !== "" && confirm !== password;

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (mismatch) return;
    if (setup) {
      create.mutate({ username, password });
      return;
    }
    login.mutate(
      { username, password },
      {
        onSuccess: (data) => {
          if ("two_factor_required" in data) setChallenge(data);
        },
      },
    );
  };

  if (challenge) {
    return (
      <Shell>
        <TwoFactorStep
          challenge={challenge.challenge}
          onRestart={() => {
            setChallenge(null);
            setPassword("");
            login.reset();
          }}
        />
      </Shell>
    );
  }

  return (
    <Shell>
      <form onSubmit={submit} className="flex flex-col gap-4">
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
    </Shell>
  );
}

function Shell({ children }: { children: ReactNode }) {
  return (
    <div className="flex min-h-screen items-center justify-center px-4">
      <div className="flex w-full max-w-sm flex-col gap-4 rounded-2xl border border-border bg-panel p-6">
        <div className="flex items-center gap-2.5">
          <HexLogo size={32} />
          <span className="font-display text-lg font-bold tracking-tight text-strong">Riskwatch</span>
        </div>
        {children}
      </div>
    </div>
  );
}

function TwoFactorStep({ challenge, onRestart }: { challenge: string; onRestart: () => void }) {
  const verify = useLoginTwoFactor();
  const [code, setCode] = useState("");
  const [recovery, setRecovery] = useState(false);
  const expired = verify.error instanceof Error && "code" in verify.error && verify.error.code === "challenge_expired";
  const submit = (e: FormEvent) => {
    e.preventDefault();
    verify.mutate({ challenge, code }, { onError: () => setCode("") });
  };
  return (
    <form onSubmit={submit} className="flex flex-col gap-4">
      <div>
        <h1 className="text-base font-semibold">Two-factor sign-in</h1>
        <p className="mt-1 text-sm text-muted">
          {recovery ? "Enter one of your recovery codes. Each works once." : "Enter the 6-digit code from your authenticator app."}
        </p>
      </div>
      <Field label={recovery ? "Recovery code" : "Code"}>
        <Input
          key={recovery ? "r" : "c"}
          autoFocus
          inputMode={recovery ? "text" : "numeric"}
          autoComplete="one-time-code"
          placeholder={recovery ? "abcde-fghij" : "123 456"}
          value={code}
          onChange={(e) => setCode(e.target.value)}
          className="font-mono text-lg tracking-widest"
          required
        />
      </Field>
      <ErrorText error={verify.error} />
      {expired ? (
        <Button variant="primary" onClick={onRestart} className="justify-center py-1.5">
          Start again
        </Button>
      ) : (
        <Button type="submit" variant="primary" disabled={verify.isPending || !code.trim()} className="justify-center py-1.5">
          {verify.isPending ? "…" : "Verify"}
        </Button>
      )}
      <div className="flex justify-between text-xs">
        <button
          type="button"
          className="text-muted hover:text-fg"
          onClick={() => {
            setRecovery((v) => !v);
            setCode("");
          }}
        >
          {recovery ? "Use the app instead" : "Lost your phone? Use a recovery code"}
        </button>
        <button type="button" className="text-muted hover:text-fg" onClick={onRestart}>
          Back
        </button>
      </div>
    </form>
  );
}
