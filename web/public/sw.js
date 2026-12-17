// Riskwatch service worker: shows push notifications (game reminders and
// alerts) and opens Riskwatch when one is tapped. It caches nothing, so the
// app always loads the server's current version.
self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (event) => event.waitUntil(self.clients.claim()));

self.addEventListener("push", (event) => {
  let data = {};
  try {
    data = event.data ? event.data.json() : {};
  } catch {
    data = { body: event.data ? event.data.text() : "" };
  }
  const title = data.title || "Riskwatch";
  event.waitUntil(
    self.registration.showNotification(title, {
      body: data.body || "",
      tag: data.tag || undefined,
      icon: "/icon-192.png",
      badge: "/icon-192.png",
      data: { url: data.url || "/" },
    }),
  );
});

// samePath keeps only the path of a link, so a tap always opens Riskwatch
// itself, whatever address the server put in the link.
function samePath(raw) {
  try {
    const u = new URL(raw, self.location.origin);
    return u.pathname + u.search + u.hash;
  } catch {
    return "/";
  }
}

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  const path = samePath((event.notification.data && event.notification.data.url) || "/");
  const target = new URL(path, self.location.origin).href;
  event.waitUntil(
    (async () => {
      const wins = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
      for (const w of wins) {
        if (new URL(w.url).origin === self.location.origin && "focus" in w) {
          await w.focus();
          // The app routes it itself, so a playing stream keeps playing.
          w.postMessage({ type: "riskwatch:navigate", path });
          return;
        }
      }
      await self.clients.openWindow(target);
    })(),
  );
});
