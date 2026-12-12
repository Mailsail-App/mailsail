import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { Textarea } from "@/components/ui/textarea";
import { api, errorText } from "../../api";
import { useConfirm } from "../../confirm";
import { templatesKey, useTemplates, type Template, type TemplateInput } from "../../mail/templates";
import { useSession } from "../../session";
import { Alert, Button, Card, Modal, TextField, textareaClass } from "../../ui";

/**
 * Settings → Templates: your own templates, and the workspace's shared
 * ones, which admins add and change.
 */
export function Templates() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const confirm = useConfirm();
  const session = useSession();
  const role = session.data?.user?.role;
  const admin = role === "owner" || role === "admin";
  const list = useTemplates();
  const [editing, setEditing] = useState<Template | { shared: boolean } | null>(null);
  const remove = useMutation({
    mutationFn: (id: string) => api("DELETE", `/mail/templates/${id}`),
    onSettled: () => client.invalidateQueries({ queryKey: templatesKey }),
  });
  const mine = (list.data ?? []).filter((x) => !x.shared);
  const shared = (list.data ?? []).filter((x) => x.shared);

  const group = (title: string, items: Template[], canEdit: boolean, empty: string) => (
    <div className="flex flex-col gap-2">
      <h3 className="text-sm font-semibold text-ink">{title}</h3>
      {items.length === 0 ? (
        <p className="text-sm text-text2">{empty}</p>
      ) : (
        <ul className="divide-y divide-line rounded-field border border-line">
          {items.map((x) => (
            <li key={x.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-3">
              <div className="min-w-0 flex-1">
                <p className="truncate text-sm font-semibold">{x.name}</p>
                <p className="truncate text-[13px] text-text2">{x.subject || x.body || "—"}</p>
              </div>
              {canEdit && (
                <>
                  <Button variant="secondary" size="sm" onClick={() => setEditing(x)}>
                    {t("common.edit")}
                  </Button>
                  <Button
                    variant="danger"
                    size="sm"
                    disabled={remove.isPending}
                    onClick={() => void confirm(t("settings.templates.confirmDelete", { name: x.name })).then((ok) => ok && remove.mutate(x.id))}
                  >
                    {t("common.remove")}
                  </Button>
                </>
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  );

  return (
    <Card className="p-6">
      <h2 className="text-[17px] font-bold">{t("settings.templates.title")}</h2>
      <p className="mt-1 mb-4 max-w-xl text-sm text-text2">{t("settings.templates.description")}</p>
      {list.isError && <Alert>{errorText(t, list.error)}</Alert>}
      <div className="flex flex-col gap-5">
        {group(t("settings.templates.mine"), mine, true, t("settings.templates.emptyMine"))}
        <div className="flex flex-wrap gap-2">
          <Button variant="secondary" onClick={() => setEditing({ shared: false })}>
            {t("settings.templates.add")}
          </Button>
        </div>
        {group(t("settings.templates.shared"), shared, admin, admin ? t("settings.templates.emptySharedAdmin") : t("settings.templates.emptyShared"))}
        {admin && (
          <div className="flex flex-wrap gap-2">
            <Button variant="secondary" onClick={() => setEditing({ shared: true })}>
              {t("settings.templates.addShared")}
            </Button>
          </div>
        )}
      </div>
      {editing && (
        <TemplateDialog
          template={"id" in editing ? editing : null}
          shared={editing.shared}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void client.invalidateQueries({ queryKey: templatesKey });
          }}
        />
      )}
    </Card>
  );
}

function TemplateDialog({ template, shared, onClose, onSaved }: { template: Template | null; shared: boolean; onClose: () => void; onSaved: () => void }) {
  const { t } = useTranslation();
  const [v, setV] = useState<TemplateInput>({ name: template?.name ?? "", subject: template?.subject ?? "", body: template?.body ?? "", shared });
  const save = useMutation({
    mutationFn: () => (template ? api("PUT", `/mail/templates/${template.id}`, v) : api("POST", "/mail/templates", v)),
    onSuccess: onSaved,
  });
  const title = template ? t("settings.templates.editTitle") : shared ? t("settings.templates.newSharedTitle") : t("settings.templates.newTitle");
  return (
    <Modal title={title} onClose={onClose}>
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          save.mutate();
        }}
      >
        <TextField label={t("settings.templates.name")} value={v.name} onChange={(e) => setV({ ...v, name: e.target.value })} required maxLength={100} autoFocus />
        <TextField label={t("settings.templates.subject")} hint={t("settings.templates.subjectHint")} value={v.subject} onChange={(e) => setV({ ...v, subject: e.target.value })} maxLength={998} />
        <div className="flex flex-col gap-1.5">
          <label htmlFor="template-body" className="text-sm font-medium">
            {t("settings.templates.body")}
          </label>
          <Textarea id="template-body" className={textareaClass} rows={8} value={v.body} onChange={(e) => setV({ ...v, body: e.target.value })} />
        </div>
        {save.isError && <Alert>{errorText(t, save.error)}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="ghost" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" busy={save.isPending}>
            {t("common.save")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
