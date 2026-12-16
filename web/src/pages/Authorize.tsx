import { useMutation, useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { useLocation } from "react-router";

import { Checkbox } from "@/components/ui/checkbox";
import { api, errorText, type OAuthRequestInfo } from "../api";
import { Alert, Button, SelectField } from "../ui";
import { AuthLayout, SignIn } from "./SignIn";

const fields = ["client_id", "redirect_uri", "response_type", "scope", "state", "code_challenge", "code_challenge_method", "resource"];

/** What to suggest: no more than the app asked for, and never sending without the user choosing it. */
export function suggest(scopes: string[]): { mail: string; calendar: string } {
  if (scopes.length === 0) return { mail: "mail:draft", calendar: "calendar:read" };
  return {
    mail: scopes.includes("mail:draft") || scopes.includes("mail") ? "mail:draft" : scopes.includes("mail:read") ? "mail:read" : "",
    calendar: scopes.includes("calendar:read") || scopes.includes("calendar") ? "calendar:read" : "",
  };
}

/** The page an app (an AI tool, say) sends people to so that they let it in. */
export function Authorize() {
  const { t } = useTranslation();
  const search = useLocation().search;
  const params = new URLSearchParams(search);
  const request = Object.fromEntries(fields.map((f) => [f, params.get(f) ?? ""]));
  const info = useQuery({
    queryKey: ["oauth-request", search],
    queryFn: () => api<OAuthRequestInfo>("POST", "/oauth/request", request),
    retry: false,
    staleTime: Infinity,
  });
  const [signingIn, setSigningIn] = useState(false);

  if (info.isError)
    return (
      <AuthLayout>
        <h1 className="mb-5 text-[28px] font-bold tracking-tight">{t("authorize.failed")}</h1>
        <Alert>{errorText(t, info.error)}</Alert>
      </AuthLayout>
    );
  if (!info.data) return <AuthLayout>{null}</AuthLayout>;
  if (signingIn || info.data.accounts.length === 0)
    return (
      <SignIn
        onDone={() => {
          setSigningIn(false);
          void info.refetch();
        }}
      />
    );
  return <Consent key={info.data.accounts[0]!.user_id} info={info.data} request={request} onOther={() => setSigningIn(true)} />;
}

function Consent({ info, request, onOther }: { info: OAuthRequestInfo; request: Record<string, string>; onOther: () => void }) {
  const { t } = useTranslation();
  const [userId, setUserId] = useState(info.accounts[0]!.user_id);
  const account = info.accounts.find((a) => a.user_id === userId) ?? info.accounts[0]!;
  const [access, setAccess] = useState(() => suggest(info.scopes));
  const [limit, setLimit] = useState(false);
  const [mailboxes, setMailboxes] = useState<string[]>([]);
  const limited = !!access.mail && limit;

  const decide = useMutation({
    mutationFn: (deny: boolean) =>
      api<{ url: string }>("POST", "/oauth/decide", deny ? { ...request, deny } : { ...request, user_id: account.user_id, ...access, mailboxes: limited ? mailboxes : [] }),
    onSuccess: (r) => window.location.assign(r.url),
  });
  // Stay put while the browser leaves for the app.
  const busy = decide.isPending || decide.isSuccess;

  return (
    <AuthLayout>
      <h1 className="break-words text-[28px] font-bold leading-tight tracking-tight">{t("authorize.title", { name: info.name })}</h1>
      <p className="mt-2 text-[15px] text-text2">{t("authorize.subtitle", { host: info.return_to })}</p>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          decide.mutate(false);
        }}
        className="mt-6 flex flex-col gap-4"
      >
        {info.accounts.length > 1 ? (
          <SelectField
            label={t("authorize.account")}
            value={account.user_id}
            onChange={(e) => {
              setUserId(e.target.value);
              setLimit(false);
              setMailboxes([]);
            }}
          >
            {info.accounts.map((a) => (
              <option key={a.user_id} value={a.user_id}>
                {a.email} · {a.workspace}
              </option>
            ))}
          </SelectField>
        ) : (
          <div>
            <p className="text-sm font-semibold text-ink">{t("authorize.account")}</p>
            <p className="mt-1 break-all text-sm text-text2">
              {account.email} · {account.workspace}
            </p>
          </div>
        )}
        <button type="button" onClick={onOther} className="-mt-2 self-start text-[13px] font-semibold text-sail-deep hover:underline">
          {t("authorize.other")}
        </button>
        <SelectField label={t("security.apiKeys.scope")} value={access.mail} onChange={(e) => setAccess({ ...access, mail: e.target.value })}>
          <option value="mail">{t("security.apiKeys.scopes.mail")}</option>
          <option value="mail:draft">{t("security.apiKeys.scopes.draft")}</option>
          <option value="mail:read">{t("security.apiKeys.scopes.read")}</option>
          <option value="">{t("security.apiKeys.scopes.none")}</option>
        </SelectField>
        <SelectField label={t("security.apiKeys.calendar")} value={access.calendar} onChange={(e) => setAccess({ ...access, calendar: e.target.value })}>
          <option value="">{t("security.apiKeys.calendarScopes.none")}</option>
          <option value="calendar:read">{t("security.apiKeys.calendarScopes.read")}</option>
          <option value="calendar">{t("security.apiKeys.calendarScopes.calendar")}</option>
        </SelectField>
        {access.mail && account.mailboxes.length > 1 && (
          <div className="flex flex-col gap-2">
            <label className="flex items-center gap-2 text-sm">
              <Checkbox checked={limit} onCheckedChange={(v) => setLimit(!!v)} />
              {t("security.apiKeys.limit")}
            </label>
            {limit && (
              <div className="flex max-h-40 flex-col gap-2 overflow-y-auto pl-6">
                {account.mailboxes.map((m) => (
                  <label key={m.id} className="flex items-center gap-2 text-sm">
                    <Checkbox
                      checked={mailboxes.includes(m.id)}
                      onCheckedChange={(v) => setMailboxes((list) => (v ? [...list, m.id] : list.filter((id) => id !== m.id)))}
                    />
                    <span className="min-w-0 break-all">{m.address}</span>
                  </label>
                ))}
              </div>
            )}
          </div>
        )}
        {access.mail === "mail" && <Alert tone="warning">{t("authorize.sendWarning")}</Alert>}
        <p className="text-[13px] text-text2">{t("authorize.trust")}</p>
        {decide.isError && <Alert>{errorText(t, decide.error)}</Alert>}
        <div className="flex gap-3">
          <Button type="button" variant="secondary" size="lg" className="flex-1" disabled={busy} onClick={() => decide.mutate(true)}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" size="lg" className="flex-1" busy={busy} disabled={(!access.mail && !access.calendar) || (limited && mailboxes.length === 0)}>
            {t("authorize.allow")}
          </Button>
        </div>
      </form>
    </AuthLayout>
  );
}
