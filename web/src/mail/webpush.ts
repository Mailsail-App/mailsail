import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";
import { useNavigate } from "react-router";

import { api } from "../api";

/** What GET /push/web answers. */
interface WebPushInfo {
  enabled: boolean;
  public_key: string;
  subscribed: string[];
}

export type WebPushState =
  /** Still finding out. */
  | "loading"
  /** This browser cannot get pushes (no service workers or Push API; on iPhone: not added to the Home Screen). */
  | "unsupported"
  /** The server sends no web pushes. */
  | "disabled"
  /** The user blocked notifications for the site. */
  | "blocked"
  | "off"
  | "on";

export const webPushSupported = () =>
  typeof window !== "undefined" && "serviceWorker" in navigator && "PushManager" in window && typeof Notification !== "undefined";

/** Base64url to bytes, for applicationServerKey. */
export function fromBase64URL(s: string): Uint8Array<ArrayBuffer> {
  const b64 = s.replace(/-/g, "+").replace(/_/g, "/").padEnd(Math.ceil(s.length / 4) * 4, "=");
  const raw = atob(b64);
  const out = new Uint8Array(new ArrayBuffer(raw.length));
  for (let i = 0; i < raw.length; i++) out[i] = raw.charCodeAt(i);
  return out;
}

/** True when an existing subscription was made with another server key. */
export function sameKey(sub: PushSubscription, key: Uint8Array): boolean {
  const have = sub.options.applicationServerKey;
  if (!have) return false;
  const a = new Uint8Array(have);
  return a.length === key.length && a.every((v, i) => v === key[i]);
}

const register = () => navigator.serviceWorker.register("/sw.js", { scope: "/" });

async function currentSubscription(): Promise<PushSubscription | null> {
  const reg = await navigator.serviceWorker.getRegistration("/");
  return reg ? reg.pushManager.getSubscription() : null;
}

/** Turns new-mail notifications on for this browser; asks for permission first. */
async function subscribe(info: WebPushInfo): Promise<void> {
  if ((await Notification.requestPermission()) !== "granted") throw new Error("blocked");
  const reg = await register();
  await navigator.serviceWorker.ready;
  const key = fromBase64URL(info.public_key);
  let sub = await reg.pushManager.getSubscription();
  if (sub && !sameKey(sub, key)) {
    await sub.unsubscribe();
    sub = null;
  }
  sub ??= await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key });
  await api("PUT", "/push/web", sub.toJSON());
}

/** Turns them off for this account in this browser. The browser's own subscription stays for other accounts signed in here. */
async function unsubscribe(): Promise<void> {
  const sub = await currentSubscription();
  await api("DELETE", sub ? `/push/web?endpoint=${encodeURIComponent(sub.endpoint)}` : "/push/web");
}

async function webPushState(): Promise<{ state: WebPushState; info: WebPushInfo | null }> {
  if (!webPushSupported()) return { state: "unsupported", info: null };
  const info = await api<WebPushInfo>("GET", "/push/web");
  if (!info.enabled) return { state: "disabled", info };
  if (Notification.permission === "denied") return { state: "blocked", info };
  const sub = Notification.permission === "granted" ? await currentSubscription() : null;
  const on = sub !== null && info.subscribed.includes(sub.endpoint) && sameKey(sub, fromBase64URL(info.public_key));
  return { state: on ? "on" : "off", info };
}

/** The state of new-mail notifications in this browser, and a switch for them. */
export function useWebPush() {
  const client = useQueryClient();
  const query = useQuery({ queryKey: ["web-push"], queryFn: webPushState, staleTime: 30_000 });
  const toggle = useMutation({
    mutationFn: async (on: boolean) => {
      const info = query.data?.info;
      if (!info) return;
      try {
        if (on) await subscribe(info);
        else await unsubscribe();
      } catch (e) {
        // Declining the browser's prompt is an answer, not an error.
        if (!(e instanceof Error && e.message === "blocked")) throw e;
      }
    },
    onSettled: () => client.invalidateQueries({ queryKey: ["web-push"] }),
  });
  const state: WebPushState = query.data?.state ?? (query.isError ? "off" : "loading");
  return { state, error: toggle.error ?? query.error, set: (on: boolean) => toggle.mutateAsync(on).catch(() => {}), busy: toggle.isPending };
}

/**
 * Keeps this browser's subscription current while the app is open (the
 * service worker file updates, the browser rotates keys), and opens the
 * message a notification was clicked for.
 */
export function useWebPushUpkeep() {
  const navigate = useNavigate();
  useEffect(() => {
    if (!webPushSupported()) return;
    const onMessage = (e: MessageEvent) => {
      const d = e.data as { type?: string; url?: string } | null;
      if (d?.type !== "mailsail:open" || !d.url) return;
      const u = new URL(d.url, location.origin);
      if (u.origin === location.origin) navigate(u.pathname + u.search);
    };
    navigator.serviceWorker.addEventListener("message", onMessage);
    void (async () => {
      if (Notification.permission !== "granted") return;
      const reg = await navigator.serviceWorker.getRegistration("/");
      if (!reg) return;
      void reg.update().catch(() => {});
      const sub = await reg.pushManager.getSubscription();
      if (!sub) return;
      // Only refresh a subscription the account already has: turning
      // notifications on is the user's choice, per account.
      const info = await api<WebPushInfo>("GET", "/push/web").catch(() => null);
      if (info?.enabled && info.subscribed.includes(sub.endpoint)) await api("PUT", "/push/web", sub.toJSON()).catch(() => {});
    })();
    return () => navigator.serviceWorker.removeEventListener("message", onMessage);
  }, [navigate]);
}
