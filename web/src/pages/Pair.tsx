import { useState, type FormEvent } from "react";
import { useSearchParams } from "react-router";
import { useApproveTV, useInstallRoku } from "../api/queries";
import { Button, Card, ErrorText, Field, Input, PageHeader } from "../components/ui";
import { useUser } from "../lib/user";

/** formatCode shows a typed code as XXXX-XXXX. */
function formatCode(raw: string): string {
  const s = raw.toUpperCase().replace(/[^A-Z0-9]/g, "").slice(0, 8);
  return s.length > 4 ? `${s.slice(0, 4)}-${s.slice(4)}` : s;
}

/** PairTVCard approves the code a Riskwatch TV app shows, and installs the Roku channel. */
export function PairTVCard({ initialCode = "" }: { initialCode?: string }) {
  const approve = useApproveTV();
  const [code, setCode] = useState(formatCode(initialCode));
  const ready = code.replace("-", "").length === 8;
  const submit = (e: FormEvent) => {
    e.preventDefault();
    approve.mutate(code, { onSuccess: () => setCode("") });
  };
  return (
    <Card title="TV apps">
      <p className="mb-3 text-sm text-muted">
        Open Riskwatch on your TV and type the code it shows here. The TV signs in as you without your password, and is listed
        under API keys as <span className="text-fg">TV: …</span>, where you can revoke it.
      </p>
      <form onSubmit={submit} className="flex gap-2">
        <Input
          aria-label="Code shown on the TV"
          placeholder="XXXX-XXXX"
          value={code}
          onChange={(e) => setCode(formatCode(e.target.value))}
          className="w-40 font-mono text-lg tracking-widest uppercase"
          autoComplete="off"
          spellCheck={false}
        />
        <Button type="submit" variant="primary" disabled={!ready || approve.isPending}>
          Pair TV
        </Button>
      </form>
      <ErrorText error={approve.error} />
      {approve.data && (
        <p className="mt-3 text-sm text-strong">
          Paired <span className="font-medium">{approve.data.device_name}</span>. It signs in within a few seconds.
        </p>
      )}
      <AndroidSection />
      <AppleSection />
      <RokuSection />
    </Card>
  );
}

/** AndroidSection explains installing the Android TV app with the Downloader app. */
function AndroidSection() {
  const apk = `${window.location.origin}/tv/android.apk`;
  return (
    <details className="mt-4 border-t border-border pt-3">
      <summary className="cursor-pointer text-sm font-medium text-strong">Install on Google TV, Android TV or Fire TV</summary>
      <ol className="mt-3 list-decimal space-y-1 pl-5 text-sm text-muted">
        <li>
          Install the free <span className="text-fg">Downloader</span> app (by AFTVnews) from the TV&apos;s app store.
        </li>
        <li>
          Let it install apps: Fire TV: <span className="text-fg">Settings → My Fire TV → Developer options → Install unknown apps</span>{" "}
          (no Developer options? open <span className="text-fg">About</span> and press the device name 7 times). Google TV:{" "}
          <span className="text-fg">Settings → System → About</span>, press <span className="text-fg">Android TV OS build</span> 7 times, then{" "}
          <span className="text-fg">Apps → Security &amp; restrictions → Unknown sources</span>.
        </li>
        <li>
          In Downloader, open <span className="font-mono text-fg">{apk}</span> (use the address the TV reaches Riskwatch at) and choose
          Install.
        </li>
        <li>Open Riskwatch on the TV, type this server&apos;s address and enter the code it shows above.</li>
      </ol>
      <p className="mt-2 text-xs text-muted">
        To update, open the same address again in Downloader and install over the old version; you stay signed in.
      </p>
    </details>
  );
}

/** AppleSection explains installing the Apple TV app from Xcode on a Mac (there is no App Store build). */
function AppleSection() {
  return (
    <details className="mt-4 border-t border-border pt-3">
      <summary className="cursor-pointer text-sm font-medium text-strong">Install on Apple TV</summary>
      <ol className="mt-3 list-decimal space-y-1 pl-5 text-sm text-muted">
        <li>
          On a Mac, install <span className="text-fg">Xcode</span> (free, Mac App Store) and open{" "}
          <span className="font-mono text-fg">tv/apple/Riskwatch.xcodeproj</span> from the Riskwatch repository.
        </li>
        <li>
          Add your Apple ID in <span className="text-fg">Xcode → Settings → Accounts</span> and pick it as the team under{" "}
          <span className="text-fg">Signing &amp; Capabilities</span>.
        </li>
        <li>
          Pair the Apple TV with Xcode (<span className="text-fg">Settings → Remotes and Devices → Remote App and Devices</span> on the TV,{" "}
          <span className="text-fg">Window → Devices and Simulators</span> in Xcode), choose it and press Run.
        </li>
        <li>Open Riskwatch on the TV, type this server&apos;s address and enter the code it shows above.</li>
      </ol>
      <p className="mt-2 text-xs text-muted">
        With a free Apple ID the app runs for 7 days, then press Run again (you stay signed in); a paid Apple Developer account makes it a year.
        Step-by-step guide:{" "}
        <a className="text-accent-fg underline" href="https://github.com/Soup9x/Riskwatch/blob/main/tv/apple/README.md" target="_blank" rel="noreferrer">
          tv/apple/README.md
        </a>
        .
      </p>
    </details>
  );
}

/** RokuSection gets the Roku channel onto a Roku in developer mode. */
function RokuSection() {
  const user = useUser();
  const install = useInstallRoku();
  const [server, setServer] = useState(window.location.origin);
  const [host, setHost] = useState("");
  const [password, setPassword] = useState("");
  const download = `/api/v1/tv/roku.zip?server=${encodeURIComponent(server.trim())}`;
  const submit = (e: FormEvent) => {
    e.preventDefault();
    install.mutate({ host: host.trim(), password, server: server.trim() }, { onSuccess: () => setPassword("") });
  };
  return (
    <details className="mt-4 border-t border-border pt-3">
      <summary className="cursor-pointer text-sm font-medium text-strong">Install on a Roku</summary>
      <div className="mt-3 flex flex-col gap-3 text-sm">
        <ol className="list-decimal space-y-1 pl-5 text-muted">
          <li>
            Turn on developer mode once: on the Roku remote press <span className="text-fg">Home ×3, Up ×2, Right, Left, Right, Left, Right</span>,
            accept, and set a developer password. The Roku restarts and shows its address.
          </li>
          <li>Install the channel below (or download it and upload it at that address yourself).</li>
          <li>Open Riskwatch on the Roku and pair it with the code it shows.</li>
        </ol>
        <p className="text-muted">
          A Roku holds one developer channel at a time. To update after a Riskwatch update, install again: it replaces the old one and keeps the sign-in.
        </p>
        <Field label="Address the TV uses for Riskwatch" hint="Use the local address (for example http://192.168.1.20:9191) if this page is open through Cloudflare Access.">
          <Input value={server} onChange={(e) => setServer(e.target.value)} spellCheck={false} />
        </Field>
        {user.role === "admin" && (
          <form onSubmit={submit} className="flex flex-wrap items-end gap-2">
            <Field label="Roku address">
              <Input placeholder="192.168.1.50" value={host} onChange={(e) => setHost(e.target.value)} spellCheck={false} />
            </Field>
            <Field label="Developer password">
              <Input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="off" />
            </Field>
            <Button type="submit" variant="primary" disabled={!host.trim() || !password || install.isPending}>
              {install.isPending ? "Installing…" : "Install on Roku"}
            </Button>
          </form>
        )}
        <ErrorText error={install.error} />
        {install.isSuccess && <p className="text-strong">Installed. Riskwatch is starting on the Roku.</p>}
        <a className="text-accent-fg hover:underline" href={download}>
          Download the Roku package (.zip)
        </a>
      </div>
    </details>
  );
}

/** PairPage is where a TV's link leads (/pair?code=…). */
export default function PairPage() {
  const [params] = useSearchParams();
  return (
    <section className="flex max-w-3xl flex-col gap-4">
      <PageHeader title="Pair a TV" subtitle="Sign a Riskwatch TV app in to your account." />
      <PairTVCard initialCode={params.get("code") ?? ""} />
    </section>
  );
}
