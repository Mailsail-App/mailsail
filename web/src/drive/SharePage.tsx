import { useMutation, useQuery } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { useParams, useSearchParams } from "react-router";

import { api, ApiError, errorText } from "../api";
import { Alert, Button, Card, Empty, LanguageSwitch, Loading, Logo, TextField } from "../ui";
import { formatSize, type Shared } from "./api";

/** A shared file or folder, opened by anyone with the link. */
export function SharePage() {
  const { t, i18n } = useTranslation();
  const { token = "" } = useParams();
  const [params, setParams] = useSearchParams();
  const folder = params.get("folder");
  // The key that opens a password-protected link lives only in this tab.
  const storeKey = `mailsail.share:${token}`;
  const [key, setKey] = useState(() => sessionStorage.getItem(storeKey) ?? "");
  const [password, setPassword] = useState("");
  const qs = (extra: Record<string, string>) => {
    const p = new URLSearchParams(extra);
    if (key) p.set("key", key);
    const s = p.toString();
    return s ? `?${s}` : "";
  };
  const base = `/shares/${encodeURIComponent(token)}`;
  const shared = useQuery({
    queryKey: ["share", token, folder, key],
    retry: false,
    queryFn: () => api<Shared>("GET", base + qs(folder ? { folder } : {})),
  });
  const unlock = useMutation({
    mutationFn: () => api<{ key: string }>("POST", `${base}/unlock`, { password }),
    onSuccess: (r) => {
      sessionStorage.setItem(storeKey, r.key);
      setKey(r.key);
    },
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    unlock.mutate();
  };
  const download = (item?: string) => `/api/v1${base}/download${qs(item ? { item } : {})}`;
  const lang = i18n.resolvedLanguage;
  const gone = shared.error instanceof ApiError && shared.error.status === 404;

  let body;
  if (shared.isPending) body = <Loading />;
  else if (gone) body = <Empty>{t("share.gone")}</Empty>;
  else if (shared.isError) body = <Alert>{errorText(t, shared.error)}</Alert>;
  else if (shared.data.needs_password)
    body = (
      <form className="flex flex-col gap-4" onSubmit={submit}>
        <p className="text-sm text-text2">{t("share.locked")}</p>
        <TextField label={t("common.password")} type="password" autoFocus required value={password} onChange={(e) => setPassword(e.target.value)} />
        {unlock.isError && <Alert>{errorText(t, unlock.error)}</Alert>}
        <div>
          <Button type="submit" busy={unlock.isPending}>
            {t("share.open")}
          </Button>
        </div>
      </form>
    );
  else if (shared.data.item?.kind === "file") {
    const it = shared.data.item;
    body = (
      <div className="flex flex-col gap-4">
        <div>
          <p className="text-lg font-semibold break-all">{it.name}</p>
          <p className="text-sm text-text2">{formatSize(it.size, lang)}</p>
        </div>
        <div>
          <a href={download()} className="inline-flex h-11 items-center rounded-button bg-sail px-4 text-sm font-semibold text-white hover:bg-sail-deep">
            {t("share.download")}
          </a>
        </div>
      </div>
    );
  } else {
    const d = shared.data;
    body = (
      <div className="flex flex-col gap-3">
        <nav aria-label={t("drive.path")} className="flex flex-wrap items-center gap-1 text-[15px] font-semibold">
          {d.path?.map((f, i) => (
            <span key={f.id} className="flex items-center gap-1">
              {i > 0 && <span className="text-text2">/</span>}
              <button type="button" className="hover:underline" onClick={() => setParams(i === 0 ? {} : { folder: f.id })}>
                {f.name}
              </button>
            </span>
          ))}
        </nav>
        {!d.items?.length ? (
          <Empty>{t("drive.empty")}</Empty>
        ) : (
          <ul className="divide-y divide-line rounded-field border border-line">
            {d.items.map((it) => (
              <li key={it.id} className="flex items-center gap-3 px-3 py-2 text-sm">
                {it.kind === "folder" ? (
                  <button type="button" className="min-w-0 flex-1 truncate text-left font-medium hover:underline" onClick={() => setParams({ folder: it.id })}>
                    {it.name}/
                  </button>
                ) : (
                  <>
                    <a href={download(it.id)} className="min-w-0 flex-1 truncate font-medium hover:underline">
                      {it.name}
                    </a>
                    <span className="text-text2">{formatSize(it.size, lang)}</span>
                  </>
                )}
              </li>
            ))}
          </ul>
        )}
      </div>
    );
  }

  return (
    <main className="mx-auto flex min-h-full max-w-2xl flex-col gap-6 p-6 sm:p-10">
      <header className="flex items-center gap-3">
        <Logo className="size-8" />
        <span className="flex-1 text-lg font-bold">{t("share.title")}</span>
        <LanguageSwitch />
      </header>
      <Card className="p-6">{body}</Card>
    </main>
  );
}
