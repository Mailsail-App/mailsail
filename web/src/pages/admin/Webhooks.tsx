import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus, Webhook as WebhookIcon } from "lucide-react";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";

import { api, errorText, type Mailbox, type Webhook, type WebhookCreated, type WebhookDelivery } from "../../api";
import { Alert, Button, Card, Chip, CopyButton, Empty, Loading, Modal, PageHeader, TextField, useDateFormat, type ChipTone } from "../../ui";
import { Checkbox } from "@/components/ui/checkbox";

const allEvents = [
  "message.received",
  "message.sent",
  "message.bounced",
  "mailbox.created",
  "mailbox.deleted",
  "user.created",
  "user.deleted",
  "domain.verified",
] as const;

const eventKey = (ev: string) => ev.replace(/\./g, "_");

export function Webhooks() {
  const { t } = useTranslation();
  const date = useDateFormat();
  const client = useQueryClient();
  const hooks = useQuery({ queryKey: ["webhooks"], queryFn: () => api<Webhook[]>("GET", "/admin/webhooks") });
  const [editing, setEditing] = useState<Webhook | "new" | null>(null);
  const [deleting, setDeleting] = useState<Webhook | null>(null);
  const [secret, setSecret] = useState<WebhookCreated | null>(null);
  const [open, setOpen] = useState<string | null>(null);
  const invalidate = () => client.invalidateQueries({ queryKey: ["webhooks"] });

  const remove = useMutation({
    mutationFn: (h: Webhook) => api("DELETE", `/admin/webhooks/${h.id}`),
    onSuccess: () => setDeleting(null),
    onSettled: invalidate,
  });
  const rotate = useMutation({
    mutationFn: (h: Webhook) => api<WebhookCreated>("POST", `/admin/webhooks/${h.id}/rotate-secret`),
    onSuccess: (created) => setSecret(created),
    onSettled: invalidate,
  });
  const toggle = useMutation({
    mutationFn: (h: Webhook) => api<Webhook>("PATCH", `/admin/webhooks/${h.id}`, { enabled: !h.enabled }),
    onSettled: invalidate,
  });
  const test = useMutation({
    mutationFn: (h: Webhook) => api<WebhookDelivery>("POST", `/admin/webhooks/${h.id}/test`),
    onSettled: (_d, _e, h) => {
      void invalidate();
      void client.invalidateQueries({ queryKey: ["webhook-deliveries", h.id] });
    },
  });

  return (
    <>
      <PageHeader
        title={t("webhooks.title")}
        description={t("webhooks.description")}
        action={
          <Button onClick={() => setEditing("new")}>
            <Plus className="size-4" aria-hidden="true" />
            {t("webhooks.add")}
          </Button>
        }
      />

      {(rotate.isError || toggle.isError) && (
        <div className="mb-4">
          <Alert>{errorText(t, rotate.error ?? toggle.error)}</Alert>
        </div>
      )}

      <Card className="mb-6 overflow-hidden rounded-3xl">
        {hooks.isPending ? (
          <Loading />
        ) : hooks.isError ? (
          <Empty>{errorText(t, hooks.error)}</Empty>
        ) : hooks.data.length === 0 ? (
          <Empty>{t("webhooks.empty")}</Empty>
        ) : (
          <ul className="divide-y divide-line-subtle">
            {hooks.data.map((h) => {
              const tested = test.variables?.id === h.id ? test : null;
              return (
                <li key={h.id} className="flex flex-col gap-3 px-6 py-5">
                  <div className="flex flex-wrap items-center gap-3">
                    <span className="flex size-10 shrink-0 items-center justify-center rounded-xl bg-surface-muted text-text2">
                      <WebhookIcon className="size-5" aria-hidden="true" />
                    </span>
                    <div className="min-w-0 flex-1">
                      <p className="truncate font-mono text-[14px] font-semibold text-ink">{h.url}</p>
                      {h.description && <p className="truncate text-[13px] text-text2">{h.description}</p>}
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <Chip tone={h.enabled ? "pass" : "missing"}>{h.enabled ? t("webhooks.on") : t("webhooks.off")}</Chip>
                    {h.events.map((ev) => (
                      <Chip key={ev} tone="neutral">
                        {t(`webhooks.events.${eventKey(ev)}`)}
                      </Chip>
                    ))}
                    {h.mailbox_ids.length > 0 && <Chip tone="info">{t("webhooks.someMailboxes", { count: h.mailbox_ids.length })}</Chip>}
                    {h.include_body && <Chip tone="info">{t("webhooks.withBody")}</Chip>}
                  </div>
                  <p className="text-xs text-text2">
                    {t("webhooks.lastSuccess", { when: date(h.last_success_at) })} · {t("webhooks.lastFailure", { when: date(h.last_failure_at) })}
                    {h.consecutive_failures > 0 && <> · {t("webhooks.failures", { count: h.consecutive_failures })}</>}
                    {h.previous_secret_until && <> · {t("webhooks.oldSecretUntil", { when: date(h.previous_secret_until) })}</>}
                  </p>
                  {!h.enabled && h.disabled_reason && <Alert tone="warning">{h.disabled_reason}</Alert>}
                  {tested?.isError && <Alert>{errorText(t, tested.error)}</Alert>}
                  {tested?.data && (
                    <Alert tone={tested.data.status === "succeeded" ? "success" : "danger"}>
                      {tested.data.status === "succeeded"
                        ? t("webhooks.testOk", { status: tested.data.response_status, ms: tested.data.duration_ms })
                        : t("webhooks.testFailed", { reason: resultText(t, tested.data) })}
                    </Alert>
                  )}
                  <div className="flex flex-wrap items-center gap-2">
                    <Button variant="ghost" size="sm" onClick={() => setOpen(open === h.id ? null : h.id)}>
                      {open === h.id ? t("webhooks.hideDeliveries") : t("webhooks.showDeliveries")}
                    </Button>
                    <span className="flex-1" />
                    <Button variant="secondary" size="sm" busy={test.isPending && tested !== null} onClick={() => test.mutate(h)}>
                      {t("webhooks.sendTest")}
                    </Button>
                    <Button variant="secondary" size="sm" busy={toggle.isPending && toggle.variables.id === h.id} onClick={() => toggle.mutate(h)}>
                      {h.enabled ? t("webhooks.turnOff") : t("webhooks.turnOn")}
                    </Button>
                    <Button variant="secondary" size="sm" onClick={() => setEditing(h)}>
                      {t("common.edit")}
                    </Button>
                    <Button variant="secondary" size="sm" busy={rotate.isPending && rotate.variables.id === h.id} onClick={() => rotate.mutate(h)}>
                      {t("webhooks.rotate")}
                    </Button>
                    <Button variant="secondary" size="sm" onClick={() => setDeleting(h)}>
                      {t("common.delete")}
                    </Button>
                  </div>
                  {open === h.id && <Deliveries hook={h} />}
                </li>
              );
            })}
          </ul>
        )}
      </Card>

      <Card className="rounded-3xl">
        <div className="flex flex-col gap-1.5 px-6 py-5">
          <h2 className="text-base font-semibold text-ink">{t("webhooks.verifyTitle")}</h2>
          <p className="text-sm text-text2">{t("webhooks.verifyBody")}</p>
        </div>
      </Card>

      {editing && (
        <EditWebhook
          hook={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onCreated={(created) => {
            setEditing(null);
            setSecret(created);
          }}
        />
      )}
      {secret && (
        <Modal title={t("webhooks.secretTitle")} onClose={() => setSecret(null)}>
          <p className="mb-3 text-[15px] text-text2">{t("webhooks.secretBody")}</p>
          <div className="flex items-center gap-2">
            <code className="min-w-0 flex-1 break-all rounded-lg bg-surface-subtle px-3 py-2 font-mono text-xs ring-1 ring-line/70">{secret.secret}</code>
            <CopyButton value={secret.secret} label={t("webhooks.copySecret")} />
          </div>
          <div className="mt-6 flex justify-end">
            <Button onClick={() => setSecret(null)}>{t("common.done")}</Button>
          </div>
        </Modal>
      )}
      {deleting && (
        <Modal title={t("webhooks.deleteTitle")} onClose={() => setDeleting(null)}>
          <p className="text-[15px] text-text2">{t("webhooks.deleteBody", { url: deleting.url })}</p>
          {remove.isError && <Alert>{errorText(t, remove.error)}</Alert>}
          <div className="mt-6 flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setDeleting(null)}>
              {t("common.cancel")}
            </Button>
            <Button variant="danger" busy={remove.isPending} onClick={() => remove.mutate(deleting)}>
              {t("common.delete")}
            </Button>
          </div>
        </Modal>
      )}
    </>
  );
}

type T = ReturnType<typeof useTranslation>["t"];

/** What happened to a delivery, in a few words. */
function resultText(t: T, d: WebhookDelivery): string {
  if (d.error) return d.error;
  if (d.response_status) return t("webhooks.httpStatus", { status: d.response_status });
  return t(`webhooks.status.${d.status}`);
}

const statusTone: Record<WebhookDelivery["status"], ChipTone> = { succeeded: "pass", failed: "missing", pending: "info", cancelled: "neutral" };

function Deliveries({ hook }: { hook: Webhook }) {
  const { t } = useTranslation();
  const date = useDateFormat();
  const client = useQueryClient();
  const list = useQuery({
    queryKey: ["webhook-deliveries", hook.id],
    queryFn: () => api<WebhookDelivery[]>("GET", `/admin/webhooks/${hook.id}/deliveries`),
    refetchInterval: (q) => (q.state.data?.some((d) => d.status === "pending") ? 5000 : false),
  });
  const redeliver = useMutation({
    mutationFn: (d: WebhookDelivery) => api<WebhookDelivery>("POST", `/admin/webhooks/${hook.id}/deliveries/${d.id}/redeliver`),
    onSettled: () => client.invalidateQueries({ queryKey: ["webhook-deliveries", hook.id] }),
  });
  const [shown, setShown] = useState<string | null>(null);

  if (list.isPending) return <Loading />;
  if (list.isError) return <Alert>{errorText(t, list.error)}</Alert>;
  if (list.data.length === 0) return <p className="text-sm text-text2">{t("webhooks.noDeliveries")}</p>;
  return (
    <div className="overflow-x-auto rounded-xl ring-1 ring-line/70">
      {redeliver.isError && <Alert>{errorText(t, redeliver.error)}</Alert>}
      <table className="w-full text-left text-[13px]">
        <thead className="bg-surface-subtle text-xs text-text2">
          <tr>
            <th className="px-3 py-2">{t("webhooks.when")}</th>
            <th className="px-3 py-2">{t("webhooks.event")}</th>
            <th className="px-3 py-2">{t("webhooks.result")}</th>
            <th className="hidden px-3 py-2 sm:table-cell">{t("webhooks.attempts")}</th>
            <th className="px-3 py-2" />
          </tr>
        </thead>
        <tbody className="divide-y divide-line-subtle">
          {list.data.map((d) => (
            <tr key={d.id} className="align-top">
              <td className="whitespace-nowrap px-3 py-2 text-text2">{date(d.created_at)}</td>
              <td className="px-3 py-2">
                <button type="button" className="font-mono text-ink underline-offset-2 hover:underline" onClick={() => setShown(shown === d.id ? null : d.id)}>
                  {d.event_type}
                </button>
                {shown === d.id && (
                  <pre className="mt-2 max-w-[480px] overflow-x-auto whitespace-pre-wrap break-all rounded-lg bg-surface-subtle p-2 font-mono text-[11px]">
                    {JSON.stringify(d.data, null, 2)}
                    {d.response_body && `\n\n${t("webhooks.response")}\n${d.response_body}`}
                  </pre>
                )}
              </td>
              <td className="px-3 py-2">
                <div className="flex flex-col items-start gap-1">
                  <Chip tone={statusTone[d.status]}>
                    {t(`webhooks.status.${d.status}`)}
                    {d.response_status ? ` · ${d.response_status}` : ""}
                  </Chip>
                  {d.error && <span className="text-xs text-text2">{d.error}</span>}
                  {d.status === "pending" && d.next_attempt_at && <span className="text-xs text-text2">{t("webhooks.nextAttempt", { when: date(d.next_attempt_at) })}</span>}
                </div>
              </td>
              <td className="hidden px-3 py-2 text-text2 sm:table-cell">{d.attempts}</td>
              <td className="px-3 py-2 text-right">
                {d.event_type !== "webhook.test" && d.status !== "pending" && (
                  <Button variant="secondary" size="sm" disabled={!hook.enabled} busy={redeliver.isPending && redeliver.variables.id === d.id} onClick={() => redeliver.mutate(d)}>
                    {t("webhooks.redeliver")}
                  </Button>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function EditWebhook({ hook, onClose, onCreated }: { hook: Webhook | null; onClose: () => void; onCreated: (c: WebhookCreated) => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const mailboxes = useQuery({ queryKey: ["mailboxes"], queryFn: () => api<Mailbox[]>("GET", "/admin/mailboxes") });
  const [url, setURL] = useState(hook?.url ?? "https://");
  const [description, setDescription] = useState(hook?.description ?? "");
  const [events, setEvents] = useState<string[]>(hook?.events ?? ["message.received"]);
  const [boxes, setBoxes] = useState<string[]>(hook?.mailbox_ids ?? []);
  const [includeBody, setIncludeBody] = useState(hook?.include_body ?? false);
  const flip = (list: string[], v: string, on: boolean) => (on ? [...list, v] : list.filter((x) => x !== v));
  const messageEvents = events.some((e) => e.startsWith("message."));

  const save = useMutation({
    mutationFn: () => {
      const body = { url: url.trim(), description, events, mailbox_ids: boxes, include_body: includeBody && events.includes("message.received") };
      return hook ? api<Webhook>("PATCH", `/admin/webhooks/${hook.id}`, body) : api<WebhookCreated>("POST", "/admin/webhooks", body);
    },
    onSuccess: (res) => {
      void client.invalidateQueries({ queryKey: ["webhooks"] });
      if (!hook) onCreated(res as WebhookCreated);
      else onClose();
    },
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate();
  };

  return (
    <Modal title={hook ? t("webhooks.editTitle") : t("webhooks.add")} onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <TextField label={t("webhooks.url")} hint={t("webhooks.urlHint")} value={url} onChange={(e) => setURL(e.target.value)} required autoFocus type="url" spellCheck={false} className="font-mono" />
        <TextField label={t("webhooks.descriptionField")} value={description} onChange={(e) => setDescription(e.target.value)} maxLength={200} />
        <fieldset className="flex flex-col gap-2">
          <legend className="mb-1 text-[13px] font-medium text-text2">{t("webhooks.eventsField")}</legend>
          {allEvents.map((ev) => (
            <label key={ev} className="flex items-center gap-2 text-[15px]">
              <Checkbox checked={events.includes(ev)} onCheckedChange={(v) => setEvents(flip(events, ev, v))} />
              <span>{t(`webhooks.events.${eventKey(ev)}`)}</span>
              <code className="font-mono text-xs text-text2">{ev}</code>
            </label>
          ))}
        </fieldset>
        {messageEvents && (
          <fieldset className="flex flex-col gap-2">
            <legend className="mb-1 text-[13px] font-medium text-text2">{t("webhooks.mailboxesField")}</legend>
            <p className="text-[13px] text-text2">{t("webhooks.mailboxesHint")}</p>
            {mailboxes.data?.map((m) => (
              <label key={m.id} className="flex items-center gap-2 text-[15px]">
                <Checkbox checked={boxes.includes(m.id)} onCheckedChange={(v) => setBoxes(flip(boxes, m.id, v))} />
                <span className="font-mono text-[13px]">{m.address}</span>
              </label>
            ))}
          </fieldset>
        )}
        {events.includes("message.received") && (
          <label className="flex items-start gap-2 text-[15px]">
            <Checkbox checked={includeBody} onCheckedChange={(v) => setIncludeBody(v)} />
            <span>
              {t("webhooks.includeBody")}
              <span className="block text-[13px] text-text2">{t("webhooks.includeBodyHint")}</span>
            </span>
          </label>
        )}
        {save.isError && <Alert>{errorText(t, save.error)}</Alert>}
        <div className="mt-2 flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" busy={save.isPending} disabled={events.length === 0}>
            {hook ? t("common.save") : t("webhooks.add")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
