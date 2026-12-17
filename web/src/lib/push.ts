/**
 * Push notifications in the browser and the home-screen web app. On iPhone
 * and iPad, Safari only offers push to a web app added to the Home Screen
 * (iOS 16.4+), so the UI explains that step when it is missing.
 *
 * The flow: register /sw.js (it shows notifications and opens Riskwatch when
 * one is tapped), ask permission, subscribe with the server's key
 * (GET /notifications/push-key), and save the subscription as a "webpush"
 * notification destination: the user's own (game reminders) or, for an
 * admin, a shared one with alert topics.
 */

export type PushEnv = {
  /** serviceWorker, PushManager and Notification all exist. */
  apis: boolean;
  secure: boolean;
  ios: boolean;
  standalone: boolean;
  permission: NotificationPermission | "unsupported";
};

/** What the UI can offer on this device. */
export type PushState =
  | "ready" // can turn notifications on
  | "install" // iPhone/iPad in Safari: add to Home Screen first
  | "insecure" // push needs HTTPS (or localhost)
  | "denied" // the user blocked notifications for this site
  | "unsupported";

/** pushState works out what this device can do. */
export function pushState(env: PushEnv): PushState {
  if (!env.secure) return "insecure";
  if (env.ios && !env.standalone) return "install";
  if (!env.apis) return "unsupported";
  if (env.permission === "denied") return "denied";
  return "ready";
}

/** isIOS: iPhone, iPad (which may claim to be a Mac) or iPod. */
export function isIOS(ua: string, platform: string, touchPoints: number): boolean {
  return /iPhone|iPad|iPod/.test(ua) || (platform === "MacIntel" && touchPoints > 1);
}

/** isStandalone: running as an installed home-screen app. */
export function isStandalone(): boolean {
  if (typeof window === "undefined") return false;
  return window.matchMedia?.("(display-mode: standalone)").matches || (navigator as Navigator & { standalone?: boolean }).standalone === true;
}

/** browserPushEnv reads PushEnv from the running browser. */
export function browserPushEnv(): PushEnv {
  if (typeof window === "undefined") return { apis: false, secure: false, ios: false, standalone: false, permission: "unsupported" };
  const apis = "serviceWorker" in navigator && "PushManager" in window && "Notification" in window;
  return {
    apis,
    secure: window.isSecureContext,
    ios: isIOS(navigator.userAgent, navigator.platform, navigator.maxTouchPoints),
    standalone: isStandalone(),
    permission: "Notification" in window ? Notification.permission : "unsupported",
  };
}

/** deviceName names this device for the destination list ("iPhone", "Chrome on Windows"). */
export function deviceName(ua: string, platform = "", touchPoints = 0): string {
  if (/iPad/.test(ua) || (platform === "MacIntel" && touchPoints > 1)) return "iPad";
  if (/iPhone|iPod/.test(ua)) return "iPhone";
  const browser = /Edg\//.test(ua)
    ? "Edge"
    : /Firefox\//.test(ua)
      ? "Firefox"
      : /Chrome\//.test(ua)
        ? "Chrome"
        : /Safari\//.test(ua)
          ? "Safari"
          : "Browser";
  const os = /Android/.test(ua)
    ? "Android"
    : /Windows/.test(ua)
      ? "Windows"
      : /Mac OS X|Macintosh/.test(ua)
        ? "Mac"
        : /Linux|X11/.test(ua)
          ? "Linux"
          : "";
  return os ? `${browser} on ${os}` : browser;
}

/** keyBytes turns a base64url VAPID key into the bytes PushManager wants. */
export function keyBytes(b64url: string): Uint8Array<ArrayBuffer> {
  const pad = "=".repeat((4 - (b64url.length % 4)) % 4);
  const raw = atob((b64url + pad).replace(/-/g, "+").replace(/_/g, "/"));
  const out = new Uint8Array(new ArrayBuffer(raw.length));
  for (let i = 0; i < raw.length; i++) out[i] = raw.charCodeAt(i);
  return out;
}

/** sameKey reports whether a subscription was made with this server key. */
export function sameKey(current: ArrayBuffer | null | undefined, want: Uint8Array): boolean {
  if (!current) return false;
  const a = new Uint8Array(current);
  return a.length === want.length && a.every((v, i) => v === want[i]);
}

/** registerServiceWorker installs /sw.js once the page has loaded. */
export function registerServiceWorker() {
  if (typeof window === "undefined" || !("serviceWorker" in navigator) || !window.isSecureContext) return;
  const go = () => void navigator.serviceWorker.register("/sw.js", { scope: "/" }).catch(() => undefined);
  if (document.readyState === "complete") go();
  else window.addEventListener("load", go, { once: true });
}

export type PushSubscriptionInput = { endpoint: string; p256dh: string; auth: string };

/** subscribe asks for permission and returns this browser's push
 * subscription for the server's key. It must run from a tap or click. */
export async function subscribe(publicKey: string): Promise<PushSubscriptionInput> {
  const perm = await Notification.requestPermission();
  if (perm !== "granted") throw new Error(perm === "denied" ? "Notifications are blocked for Riskwatch on this device." : "Notifications weren't allowed.");
  const reg = await navigator.serviceWorker.register("/sw.js", { scope: "/" });
  await navigator.serviceWorker.ready;
  const key = keyBytes(publicKey);
  let sub = await reg.pushManager.getSubscription();
  if (sub && !sameKey(sub.options.applicationServerKey, key)) {
    // Made for another server key (the secret key changed): start over.
    await sub.unsubscribe();
    sub = null;
  }
  sub ??= await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key });
  const json = sub.toJSON();
  if (!json.endpoint || !json.keys?.p256dh || !json.keys.auth) throw new Error("This browser returned an incomplete push subscription.");
  return { endpoint: json.endpoint, p256dh: json.keys.p256dh, auth: json.keys.auth };
}

const DEVICE_KEY = "riskwatch.push.devices";

/** The destination ids this device created, per scope, so the UI can say
 * "this device" and not offer to add it twice. */
export function deviceDestinations(): Record<string, number> {
  try {
    const v = JSON.parse(localStorage.getItem(DEVICE_KEY) ?? "{}") as unknown;
    return v && typeof v === "object" ? (v as Record<string, number>) : {};
  } catch {
    return {};
  }
}

export function rememberDeviceDestination(scope: string, id: number) {
  try {
    localStorage.setItem(DEVICE_KEY, JSON.stringify({ ...deviceDestinations(), [scope]: id }));
  } catch {
    // private mode: not remembered
  }
}

/** pushMessage explains a push state to the user, or "" when ready. */
export function pushMessage(state: PushState): string {
  switch (state) {
    case "install":
      return "On iPhone and iPad, notifications work in the Riskwatch app on your Home Screen: tap Share, then Add to Home Screen, open Riskwatch from there and turn them on.";
    case "insecure":
      return "Push notifications need Riskwatch opened over HTTPS.";
    case "denied":
      return "Notifications are blocked for Riskwatch on this device. Allow them in the device's settings (iPhone: Settings → Notifications → Riskwatch), then try again.";
    case "unsupported":
      return "This browser can't receive push notifications.";
    default:
      return "";
  }
}
