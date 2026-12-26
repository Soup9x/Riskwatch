import { useEffect } from "react";
import { useParams } from "react-router";
import { useAuthStatus } from "../api/queries";
import { LivePlayer } from "../components/LivePlayer";
import { Button, ErrorText } from "../components/ui";
import { UserContext } from "../lib/user";

const button = "inline-flex items-center rounded-md bg-accent px-3 py-1.5 text-sm font-medium text-on-accent";

/**
 * EmbedPage is only the player, for a frame on another site such as a Colony
 * dashboard. It never shows the sign-in form: a password belongs in a page
 * whose address the person can see, so signing in opens a new tab.
 */
export default function EmbedPage({ kind }: { kind: "channel" | "stream" }) {
  const id = Number(useParams().id);
  const valid = Number.isInteger(id) && id > 0;
  const status = useAuthStatus();
  const { refetch } = status;
  const signedOut = status.isSuccess && !status.data.user;

  // Back from signing in in the other tab.
  useEffect(() => {
    if (!signedOut) return;
    const check = () => {
      if (!document.hidden) void refetch();
    };
    window.addEventListener("focus", check);
    document.addEventListener("visibilitychange", check);
    return () => {
      window.removeEventListener("focus", check);
      document.removeEventListener("visibilitychange", check);
    };
  }, [signedOut, refetch]);

  if (status.isSuccess && status.data.user && valid) {
    return (
      <UserContext value={status.data.user}>
        <div className="rw-embed">
          <LivePlayer channelId={kind === "channel" ? id : 0} streamId={kind === "stream" ? id : undefined} />
        </div>
      </UserContext>
    );
  }
  return (
    <div className="fixed inset-0 flex flex-col items-center justify-center gap-3 overflow-auto bg-black p-4 text-center text-sm">
      {!valid && <p>No such channel.</p>}
      {valid && status.isPending && <p className="text-muted">Loading…</p>}
      {valid && status.isError && (
        <>
          <ErrorText error={status.error} />
          <Button onClick={() => void refetch()}>Try again</Button>
        </>
      )}
      {valid && signedOut && (
        <>
          <p className="max-w-md">Sign in to Riskwatch in this browser to watch here.</p>
          <div className="flex gap-2">
            <a className={button} href="/" target="_blank" rel="noopener">
              Sign in
            </a>
            <Button onClick={() => void refetch()}>I&apos;ve signed in</Button>
          </div>
          <p className="max-w-md text-xs text-muted">
            Still asking? The browser keeps your sign-in from this page unless both sites share a domain, such as
            colony.example.com and tv.example.com.
          </p>
        </>
      )}
    </div>
  );
}
