import { useState } from "react";
import { type DestinationScope, useNotificationDestinations, usePushKey, useSaveNotificationDestination } from "../api/queries";
import {
  browserPushEnv,
  deviceDestinations,
  deviceName,
  pushMessage,
  pushState,
  rememberDeviceDestination,
  subscribe,
} from "../lib/push";
import { Button, Card } from "./ui";

/**
 * PushThisDevice turns on push notifications for the device it runs on and
 * saves it as a webpush destination: the user's own (game reminders) or, for
 * admins on the Notifications page, a shared one with alert topics. On an
 * iPhone in Safari it explains adding Riskwatch to the Home Screen first.
 */
export function PushThisDevice({ scope, topics }: { scope: DestinationScope; topics?: string[] }) {
  const key = usePushKey();
  const dests = useNotificationDestinations(scope);
  const save = useSaveNotificationDestination(scope);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [env] = useState(browserPushEnv);
  const state = pushState(env);
  const mineId = deviceDestinations()[scope];
  const existing = dests.data?.find((d) => d.id === mineId && d.kind === "webpush");

  if (!key.data) return null;
  if (!key.data.public_key) {
    return <p className="text-xs text-muted">Push notifications need RISKWATCH_SECRET_KEY set on the server.</p>;
  }
  if (state !== "ready") {
    if (state === "unsupported") return null;
    return <p className="text-xs text-muted">{pushMessage(state)}</p>;
  }

  const turnOn = async () => {
    setBusy(true);
    setError("");
    try {
      const sub = await subscribe(key.data.public_key);
      const input = { kind: "webpush" as const, name: existing?.name ?? deviceName(navigator.userAgent, navigator.platform, navigator.maxTouchPoints), enabled: true, dedup_minutes: existing?.dedup_minutes ?? 10, rate_per_minute: existing?.rate_per_minute ?? 10, ...sub, ...(topics && !existing ? { topics } : {}) };
      const d = await save.mutateAsync({ id: existing?.id, input });
      rememberDeviceDestination(scope, d.id);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Couldn't turn notifications on.");
    } finally {
      setBusy(false);
    }
  };

  const on = existing?.enabled && Notification.permission === "granted";
  return (
    <div className="flex flex-wrap items-center gap-2">
      {on ? (
        <span className="text-xs text-muted">This device gets push notifications ({existing.name}).</span>
      ) : (
        <Button onClick={() => void turnOn()} disabled={busy}>
          {busy ? "Turning on…" : existing ? "Turn notifications back on here" : "🔔 Notify this device"}
        </Button>
      )}
      {error && <span className="text-xs text-accent-fg">{error}</span>}
    </div>
  );
}

/** PhoneAppCard explains installing Riskwatch on a phone's Home Screen and
 * turns on push for this device once it runs as the installed app. */
export function PhoneAppCard() {
  const [env] = useState(browserPushEnv);
  const steps = env.standalone
    ? null
    : env.ios
      ? "In Safari, tap Share (the square with an arrow), then Add to Home Screen. Open Riskwatch from its icon: it runs full screen, plays in Safari's own player with picture in picture and AirPlay, and can send game reminders as notifications."
      : "On an iPhone or iPad, open this page in Safari, tap Share, then Add to Home Screen. On Android, Chrome offers Install app in its menu. The app runs full screen and can send game reminders as notifications.";
  return (
    <Card title="Riskwatch on your phone">
      {steps ? (
        <p className="text-sm text-muted">{steps}</p>
      ) : (
        <p className="text-sm text-muted">You&apos;re using the Riskwatch app. Turn on notifications below to get game reminders here.</p>
      )}
      <p className="mt-2 text-xs text-muted">
        Away from home, the phone needs to reach this server&apos;s address. Updates arrive by themselves: the app always loads this server&apos;s current version.
      </p>
      {env.standalone && (
        <div className="mt-3">
          <PushThisDevice scope="mine" />
        </div>
      )}
    </Card>
  );
}
