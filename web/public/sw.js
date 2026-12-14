// Mailsail's service worker: shows new-mail notifications sent with Web Push
// while no Mailsail tab is in front, and opens the message when one is
// clicked. The server encrypts each push to this browser's keys; the
// browser has already decrypted it when "push" fires.

self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (event) => event.waitUntil(self.clients.claim()));

/** The address of a message: /mail/a/<mailbox>/<folder>/<thread>. */
function messageURL(p) {
  if (!p || !p.account_id) return "/mail";
  const folder = encodeURIComponent(p.folder || "inbox");
  const thread = p.thread_id ? `/${encodeURIComponent(p.thread_id)}` : "";
  return `/mail/a/${encodeURIComponent(p.account_id)}/${folder}${thread}`;
}

self.addEventListener("push", (event) => {
  event.waitUntil(
    (async () => {
      let p = null;
      try {
        p = event.data ? event.data.json() : null;
      } catch {
        p = null;
      }
      const windows = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
      // The open tab already shows new mail as it arrives.
      if (windows.some((w) => w.focused && w.visibilityState === "visible")) return;
      if (!p) {
        await self.registration.showNotification("Mailsail", { tag: "mailsail-new-mail", icon: "/apple-touch-icon.png" });
        return;
      }
      const title = p.from_name || p.from_email || "Mailsail";
      const body = [p.subject, p.preview].filter(Boolean).join("\n");
      await self.registration.showNotification(title, {
        body,
        tag: p.email_id || undefined,
        icon: "/apple-touch-icon.png",
        timestamp: p.received_at ? Date.parse(p.received_at) : undefined,
        data: { url: messageURL(p) },
      });
    })(),
  );
});

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  const url = new URL((event.notification.data && event.notification.data.url) || "/mail", self.location.origin).href;
  event.waitUntil(
    (async () => {
      const windows = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
      for (const w of windows) {
        if (new URL(w.url).origin !== self.location.origin) continue;
        await w.focus();
        // The app navigates itself, without a reload.
        w.postMessage({ type: "mailsail:open", url });
        return;
      }
      await self.clients.openWindow(url);
    })(),
  );
});

// The browser replaced the subscription (keys rotated, or it expired):
// tell the server the new one.
self.addEventListener("pushsubscriptionchange", (event) => {
  event.waitUntil(
    (async () => {
      const key = event.oldSubscription && event.oldSubscription.options.applicationServerKey;
      const sub = event.newSubscription || (key ? await self.registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key }) : null);
      if (!sub) return;
      await fetch("/api/v1/push/web", {
        method: "PUT",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(sub.toJSON()),
      });
    })(),
  );
});
