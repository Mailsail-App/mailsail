import { useMutation, useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useState } from "react";
import { useTranslation } from "react-i18next";

import { htmlText } from "../../mail/compose-html";
import { identitySignature } from "../../mail/compose-model";
import { jmapKey, useAccounts, useAllIdentities } from "../../mail/hooks";
import { call, checkSet, type Identity } from "../../mail/jmap";
import type { RichEditorHandle } from "../../mail/RichEditor";
import { Alert, Button, Card, SelectField } from "../../ui";

const RichEditor = lazy(() => import("../../mail/RichEditor").then((m) => ({ default: m.RichEditor })));
const FormatBar = lazy(() => import("../../mail/RichEditor").then((m) => ({ default: m.FormatBar })));

/** The server's limit on a signature, in bytes. */
const maxSignature = 64 << 10;

/**
 * Settings → Signature: the text added to new messages, replies and forwards,
 * one for each address you send from. It is the Identity's textSignature, so
 * other JMAP clients see it too, and its htmlSignature, with the formatting.
 */
export function Signature() {
  const { t } = useTranslation();
  const { accounts } = useAccounts();
  const writable = accounts.filter((a) => !a.isReadOnly);
  const all = useAllIdentities(writable.map((a) => a.id));
  const [picked, setPicked] = useState("");
  const keyOf = (x: { accountId: string; identity: Identity }) => `${x.accountId}|${x.identity.id}`;
  const current = all.find((x) => keyOf(x) === picked) ?? all[0];

  return (
    <Card className="p-6">
      <h2 className="text-[17px] font-bold">{t("settings.signature.title")}</h2>
      <p className="mt-1 mb-4 max-w-xl text-sm text-text2">{t("settings.signature.description")}</p>
      {!current ? (
        <p className="text-sm text-text2">{writable.length ? t("common.loading") : t("settings.signature.none")}</p>
      ) : (
        <>
          {all.length > 1 && (
            <div className="mb-4 max-w-sm">
              <SelectField label={t("settings.signature.address")} value={keyOf(current)} onChange={(e) => setPicked(e.target.value)}>
                {all.map((x) => (
                  <option key={keyOf(x)} value={keyOf(x)}>
                    {x.identity.name ? `${x.identity.name} <${x.identity.email}>` : x.identity.email}
                  </option>
                ))}
              </SelectField>
            </div>
          )}
          <SignatureForm key={keyOf(current)} accountId={current.accountId} identity={current.identity} />
        </>
      )}
    </Card>
  );
}

function SignatureForm({ accountId, identity }: { accountId: string; identity: Identity }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [first] = useState(() => identitySignature(identity));
  const [html, setHtml] = useState(first);
  const [editor, setEditor] = useState<RichEditorHandle | null>(null);
  const save = useMutation({
    mutationFn: async (value: string) => {
      const text = htmlText(value).trimEnd();
      checkSet(await call("Identity/set", { accountId, update: { [identity.id]: { textSignature: text, htmlSignature: text.trim() ? value : "" } } }));
    },
    onSettled: () => client.invalidateQueries({ queryKey: [jmapKey, accountId, "identities"] }),
  });
  const tooLong = maxSignature < new TextEncoder().encode(html).length;
  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        if (!tooLong) save.mutate(html);
      }}
    >
      <div className="flex flex-col gap-1.5">
        <span className="text-sm font-medium">{t("settings.signature.text")}</span>
        <Suspense fallback={<p className="text-sm text-text2">{t("common.loading")}</p>}>
          <div className="rounded-lg border border-line bg-surface p-1.5 focus-within:border-sail focus-within:ring-2 focus-within:ring-sail/20">
            <RichEditor
              label={t("settings.signature.text")}
              html={first}
              placeholder={t("settings.signature.placeholder")}
              className="min-h-28 px-1.5 py-1 text-sm text-ink"
              onChange={setHtml}
              onReady={setEditor}
            />
            {editor && <FormatBar editor={editor.editor} />}
          </div>
        </Suspense>
        <p className="text-xs text-text2">{t("settings.signature.hint")}</p>
      </div>
      {tooLong && <Alert>{t("settings.signature.tooLong")}</Alert>}
      {save.isError && <Alert>{t("settings.signature.failed")}</Alert>}
      {save.isSuccess && !save.isPending && <Alert tone="success">{t("settings.saved")}</Alert>}
      <div>
        <Button type="submit" busy={save.isPending} disabled={tooLong}>
          {t("common.save")}
        </Button>
      </div>
    </form>
  );
}
