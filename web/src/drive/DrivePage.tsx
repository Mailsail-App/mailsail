import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef, useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, NavLink, useNavigate, useParams } from "react-router";

import { api, ApiError, errorText } from "../api";
import { useConfirm } from "../confirm";
import { Alert, Button, CopyButton, cx, Empty, Loading, Modal, TextField, useDateFormat } from "../ui";
import { downloadUrl, driveKey, formatSize, shareLink, uploadFile, type DriveItem, type Listing, type Share, type Usage } from "./api";
import { Input } from "@/components/ui/input";

function FileIcon({ item }: { item: DriveItem }) {
  return (
    <svg viewBox="0 0 24 24" className={cx("size-5 shrink-0", item.kind === "folder" ? "text-sail" : "text-text2")} fill="none" stroke="currentColor" strokeWidth="1.7" aria-hidden="true">
      {item.kind === "folder" ? <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" /> : <path d="M7 3h7l5 5v13H7zM14 3v5h5" />}
    </svg>
  );
}

interface Transfer {
  key: string;
  name: string;
  size: number;
  done: number;
  error?: string;
}

export function DrivePage({ trash = false }: { trash?: boolean }) {
  const { t, i18n } = useTranslation();
  const confirm = useConfirm();
  const { folderId } = useParams();
  const parent = trash ? null : (folderId ?? null);
  const client = useQueryClient();
  const navigate = useNavigate();
  const [query, setQuery] = useState("");
  const q = query.trim();
  const listing = useQuery({
    queryKey: [...driveKey, "list", parent],
    enabled: !trash && !q,
    queryFn: () => api<Listing>("GET", parent ? `/drive/items?parent=${parent}` : "/drive/items"),
  });
  const trashList = useQuery({ queryKey: [...driveKey, "trash"], enabled: trash, queryFn: () => api<DriveItem[]>("GET", "/drive/trash") });
  const found = useQuery({ queryKey: [...driveKey, "search", q], enabled: !!q, queryFn: () => api<DriveItem[]>("GET", `/drive/search?q=${encodeURIComponent(q)}`) });
  const usage = useQuery({ queryKey: [...driveKey, "usage"], queryFn: () => api<Usage>("GET", "/drive/usage") });
  const [error, setError] = useState<string | null>(null);
  const [dialog, setDialog] = useState<{ kind: "folder" } | { kind: "rename" | "share" | "move"; item: DriveItem } | null>(null);
  const [transfers, setTransfers] = useState<Transfer[]>([]);
  const fileInput = useRef<HTMLInputElement>(null);
  const abort = useRef(new AbortController());
  const refresh = () => void client.invalidateQueries({ queryKey: driveKey });

  const run = useMutation({
    mutationFn: (fn: () => Promise<unknown>) => fn(),
    onError: (err) => setError(errorText(t, err)),
    onSuccess: () => setError(null),
    onSettled: refresh,
  });

  const upload = async (files: FileList) => {
    setError(null);
    for (const file of Array.from(files)) {
      const key = `${file.name}-${file.size}-${Date.now()}`;
      setTransfers((list) => [...list, { key, name: file.name, size: file.size, done: 0 }]);
      try {
        await uploadFile(file, parent, (done) => setTransfers((list) => list.map((x) => (x.key === key ? { ...x, done } : x))), abort.current.signal);
        setTransfers((list) => list.filter((x) => x.key !== key));
      } catch (err) {
        setTransfers((list) => list.map((x) => (x.key === key ? { ...x, error: errorText(t, err) } : x)));
      }
      refresh();
    }
  };

  const items = trash ? trashList.data : q ? found.data : listing.data?.items;
  const pending = trash ? trashList.isPending : q ? found.isPending : listing.isPending;
  const date = useDateFormat();
  const lang = i18n.resolvedLanguage;
  const notFound = listing.error instanceof ApiError && listing.error.status === 404;

  return (
    <div className="flex h-full min-h-0">
      <aside className="flex w-60 shrink-0 flex-col gap-1 border-r border-line p-4" aria-label={t("drive.title")}>
        <h1 className="mb-3 px-2 text-xl font-bold">{t("drive.title")}</h1>
        <SideLink to="/drive" end>
          {t("drive.myDrive")}
        </SideLink>
        <SideLink to="/drive/trash">{t("drive.trash")}</SideLink>
        <div className="flex-1" />
        {usage.data && (
          <div className="px-2 text-[13px] text-text2">
            {usage.data.limit ? (
              <>
                <progress className="mb-1 h-1.5 w-full accent-sail" max={usage.data.limit} value={usage.data.used} aria-label={t("drive.storage")} />
                {t("drive.usedOf", { used: formatSize(usage.data.used, lang), limit: formatSize(usage.data.limit, lang) })}
              </>
            ) : (
              t("drive.used", { used: formatSize(usage.data.used, lang) })
            )}
          </div>
        )}
      </aside>
      <main className="flex min-w-0 flex-1 flex-col">
        <div className="flex flex-wrap items-center gap-3 border-b border-line px-6 py-4">
          <nav aria-label={t("drive.path")} className="flex min-w-0 flex-1 items-center gap-1 text-[15px] font-semibold">
            {trash ? (
              <span>{t("drive.trash")}</span>
            ) : q ? (
              <span>{t("drive.results", { query: q })}</span>
            ) : (
              <>
                <Link to="/drive" className="hover:underline">
                  {t("drive.myDrive")}
                </Link>
                {listing.data?.path.map((f) => (
                  <span key={f.id} className="flex min-w-0 items-center gap-1">
                    <span className="text-text2">/</span>
                    <Link to={`/drive/f/${f.id}`} className="truncate hover:underline">
                      {f.name}
                    </Link>
                  </span>
                ))}
              </>
            )}
          </nav>
          {!trash && (
            <input
              type="search"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={t("drive.search")}
              aria-label={t("drive.search")}
              className="h-9 w-56 rounded-field border border-slate-300 bg-white px-3 text-sm focus:border-sail focus:outline-3 focus:outline-blue-200"
            />
          )}
          {trash ? (
            <Button variant="danger" size="sm" disabled={!trashList.data?.length} onClick={async () => (await confirm(t("drive.emptyConfirm"), { action: t("drive.emptyTrash") })) && run.mutate(() => api("DELETE", "/drive/trash"))}>
              {t("drive.emptyTrash")}
            </Button>
          ) : (
            <>
              <Button variant="secondary" size="sm" onClick={() => setDialog({ kind: "folder" })}>
                {t("drive.newFolder")}
              </Button>
              <Button size="sm" onClick={() => fileInput.current?.click()}>
                {t("drive.upload")}
              </Button>
              <input
                ref={fileInput}
                id="drive-upload"
                type="file"
                multiple
                className="hidden"
                onChange={(e) => {
                  const files = e.target.files;
                  if (files?.length) void upload(files).finally(() => (e.target.value = ""));
                }}
              />
            </>
          )}
        </div>
        <div className="flex flex-col gap-3 px-6 pt-3 empty:hidden">
          <Alert>{error}</Alert>
          {trash && <p className="text-[13px] text-text2">{t("drive.trashNote")}</p>}
          {transfers.map((x) => (
            <div key={x.key} className="rounded-field border border-line px-3 py-2 text-sm">
              <div className="flex items-center gap-2">
                <span className="min-w-0 flex-1 truncate font-medium">{x.name}</span>
                <span className="text-text2">{x.error ? "" : `${Math.floor((x.done / x.size) * 100)}%`}</span>
                {x.error && (
                  <Button variant="ghost" size="sm" onClick={() => setTransfers((list) => list.filter((y) => y.key !== x.key))}>
                    {t("common.dismiss")}
                  </Button>
                )}
              </div>
              {x.error ? <p className="text-[13px] text-danger">{x.error}</p> : <progress className="mt-1 h-1.5 w-full accent-sail" max={x.size} value={x.done} />}
            </div>
          ))}
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto px-6 py-3">
          {notFound ? (
            <Empty>{t("drive.folderGone")}</Empty>
          ) : pending ? (
            <Loading />
          ) : !items?.length ? (
            <Empty>{trash ? t("drive.trashEmpty") : q ? t("drive.noMatches") : t("drive.empty")}</Empty>
          ) : (
            <table className="w-full text-sm">
              <thead className="text-left text-[13px] text-text2">
                <tr className="border-b border-line">
                  <th className="py-2 font-medium">{t("drive.name")}</th>
                  <th className="w-28 py-2 font-medium">{t("drive.size")}</th>
                  <th className="w-48 py-2 font-medium">{trash ? t("drive.deleted") : t("drive.modified")}</th>
                  <th className="w-64 py-2">
                    <span className="sr-only">{t("drive.actions")}</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {items.map((it) => (
                  <tr key={it.id} className="border-b border-line hover:bg-sail-tint/50" data-testid="drive-row">
                    <td className="py-2">
                      <span className="flex min-w-0 items-center gap-2">
                        <FileIcon item={it} />
                        {it.kind === "folder" && !trash ? (
                          <Link to={`/drive/f/${it.id}`} onClick={() => setQuery("")} className="truncate font-medium hover:underline">
                            {it.name}
                          </Link>
                        ) : it.kind === "file" && !trash ? (
                          <a href={downloadUrl(it.id)} className="truncate font-medium hover:underline">
                            {it.name}
                          </a>
                        ) : (
                          <span className="truncate font-medium">{it.name}</span>
                        )}
                        {it.shared && <span className="rounded-full bg-sail-soft px-2 text-xs font-semibold text-blue-900">{t("drive.shared")}</span>}
                      </span>
                    </td>
                    <td className="py-2 text-text2">{it.kind === "file" ? formatSize(it.size, lang) : "—"}</td>
                    <td className="py-2 text-text2">{date(trash ? it.trashed_at : it.updated_at)}</td>
                    <td className="py-2">
                      <span className="flex justify-end gap-1">
                        {trash ? (
                          <>
                            <Button variant="ghost" size="sm" onClick={() => run.mutate(() => api("POST", `/drive/trash/${it.id}/restore`))}>
                              {t("drive.restore")}
                            </Button>
                            <Button variant="ghost" size="sm" onClick={async () => (await confirm(t("drive.deleteConfirm", { name: it.name }))) && run.mutate(() => api("DELETE", `/drive/trash/${it.id}`))}>
                              {t("drive.deleteForever")}
                            </Button>
                          </>
                        ) : (
                          <>
                            <Button variant="ghost" size="sm" onClick={() => setDialog({ kind: "share", item: it })}>
                              {t("drive.share")}
                            </Button>
                            <Button variant="ghost" size="sm" onClick={() => setDialog({ kind: "rename", item: it })}>
                              {t("drive.rename")}
                            </Button>
                            <Button variant="ghost" size="sm" onClick={() => setDialog({ kind: "move", item: it })}>
                              {t("drive.move")}
                            </Button>
                            <Button variant="ghost" size="sm" aria-label={t("drive.delete", { name: it.name })} onClick={() => run.mutate(() => api("DELETE", `/drive/items/${it.id}`))}>
                              {t("common.delete")}
                            </Button>
                          </>
                        )}
                      </span>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      </main>
      {dialog?.kind === "folder" && (
        <NameDialog title={t("drive.newFolder")} initial="" onClose={() => setDialog(null)} save={(name) => api("POST", "/drive/folders", { parent_id: parent, name })} done={refresh} />
      )}
      {dialog?.kind === "rename" && (
        <NameDialog title={t("drive.renameTitle")} initial={dialog.item.name} onClose={() => setDialog(null)} save={(name) => api("PATCH", `/drive/items/${dialog.item.id}`, { name })} done={refresh} />
      )}
      {dialog?.kind === "share" && <ShareDialog item={dialog.item} onClose={() => setDialog(null)} changed={refresh} />}
      {dialog?.kind === "move" && (
        <MoveDialog
          item={dialog.item}
          onClose={() => setDialog(null)}
          moved={(to) => {
            refresh();
            if (dialog.item.kind === "folder" && dialog.item.id === parent) navigate(to ? `/drive/f/${to}` : "/drive");
          }}
        />
      )}
    </div>
  );
}

function SideLink({ to, end, children }: { to: string; end?: boolean; children: ReactNode }) {
  return (
    <NavLink to={to} end={end} className={({ isActive }) => cx("rounded-field px-2 py-1.5 text-sm font-medium hover:bg-sail-tint", isActive && "bg-sail-tint text-sail-deep")}>
      {children}
    </NavLink>
  );
}

function NameDialog({ title, initial, onClose, save, done }: { title: string; initial: string; onClose: () => void; save: (name: string) => Promise<unknown>; done: () => void }) {
  const { t } = useTranslation();
  const [name, setName] = useState(initial);
  const m = useMutation({
    mutationFn: () => save(name.trim()),
    onSuccess: () => {
      done();
      onClose();
    },
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    m.mutate();
  };
  return (
    <Modal title={title} onClose={onClose}>
      <form className="flex flex-col gap-4" onSubmit={submit}>
        <TextField label={t("drive.name")} value={name} autoFocus required maxLength={255} onChange={(e) => setName(e.target.value)} />
        {m.isError && <Alert>{errorText(t, m.error)}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" busy={m.isPending}>
            {t("common.save")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

function MoveDialog({ item, onClose, moved }: { item: DriveItem; onClose: () => void; moved: (to: string | null) => void }) {
  const { t } = useTranslation();
  const [at, setAt] = useState<string | null>(null);
  const listing = useQuery({ queryKey: [...driveKey, "list", at], queryFn: () => api<Listing>("GET", at ? `/drive/items?parent=${at}` : "/drive/items") });
  const m = useMutation({
    mutationFn: () => api("PATCH", `/drive/items/${item.id}`, at ? { parent_id: at } : { move_to_top: true }),
    onSuccess: () => {
      moved(at);
      onClose();
    },
  });
  const folders = (listing.data?.items ?? []).filter((f) => f.kind === "folder" && f.id !== item.id);
  return (
    <Modal title={t("drive.moveTitle", { name: item.name })} onClose={onClose}>
      <div className="flex flex-col gap-3">
        <p className="text-sm font-semibold">
          <button type="button" className="hover:underline" onClick={() => setAt(null)}>
            {t("drive.myDrive")}
          </button>
          {listing.data?.path.map((f) => (
            <span key={f.id}>
              {" / "}
              <button type="button" className="hover:underline" onClick={() => setAt(f.id)}>
                {f.name}
              </button>
            </span>
          ))}
        </p>
        <ul className="max-h-60 overflow-y-auto rounded-field border border-line">
          {folders.length === 0 && <li className="px-3 py-2 text-sm text-text2">{t("drive.noFolders")}</li>}
          {folders.map((f) => (
            <li key={f.id}>
              <button type="button" className="flex w-full items-center gap-2 px-3 py-2 text-left text-sm hover:bg-sail-tint" onClick={() => setAt(f.id)}>
                <FileIcon item={f} />
                {f.name}
              </button>
            </li>
          ))}
        </ul>
        {m.isError && <Alert>{errorText(t, m.error)}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button busy={m.isPending} onClick={() => m.mutate()}>
            {t("drive.moveHere")}
          </Button>
        </div>
      </div>
    </Modal>
  );
}

function ShareDialog({ item, onClose, changed }: { item: DriveItem; onClose: () => void; changed: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const date = useDateFormat();
  const shares = useQuery({ queryKey: [...driveKey, "shares", item.id], queryFn: () => api<Share[]>("GET", `/drive/items/${item.id}/shares`) });
  const [password, setPassword] = useState("");
  const [expires, setExpires] = useState("");
  const [made, setMade] = useState<string | null>(null);
  const reload = () => {
    void client.invalidateQueries({ queryKey: [...driveKey, "shares", item.id] });
    changed();
  };
  const create = useMutation({
    mutationFn: () =>
      api<Share & { token: string }>("POST", `/drive/items/${item.id}/shares`, {
        password: password || undefined,
        expires_at: expires ? new Date(`${expires}T23:59:59`).toISOString() : undefined,
      }),
    onSuccess: (s) => {
      setMade(shareLink(s.token));
      setPassword("");
      reload();
    },
  });
  const remove = useMutation({ mutationFn: (id: string) => api("DELETE", `/drive/shares/${id}`), onSettled: reload });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    create.mutate();
  };
  return (
    <Modal title={t("drive.shareTitle", { name: item.name })} onClose={onClose}>
      <div className="flex flex-col gap-4">
        {made ? (
          <div className="flex flex-col gap-2">
            <Alert tone="success">{t("drive.linkMade")}</Alert>
            <div className="flex items-center gap-2">
              <Input readOnly value={made} aria-label={t("drive.link")} className="h-9 min-w-0 flex-1 rounded-field border-slate-300 bg-white px-2 text-sm" onFocus={(e) => e.target.select()} />
              <CopyButton value={made} />
            </div>
          </div>
        ) : (
          <form className="flex flex-col gap-3" onSubmit={submit}>
            <TextField label={t("drive.linkPassword")} hint={t("drive.linkPasswordHint")} type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} />
            <TextField label={t("drive.linkExpires")} hint={t("drive.linkExpiresHint")} type="date" value={expires} onChange={(e) => setExpires(e.target.value)} />
            {create.isError && <Alert>{errorText(t, create.error)}</Alert>}
            <div>
              <Button type="submit" busy={create.isPending}>
                {t("drive.makeLink")}
              </Button>
            </div>
          </form>
        )}
        {!!shares.data?.length && (
          <div>
            <h3 className="mb-2 text-sm font-semibold">{t("drive.links")}</h3>
            <ul className="divide-y divide-line rounded-field border border-line">
              {shares.data.map((s) => (
                <li key={s.id} className="flex items-center gap-2 px-3 py-2 text-[13px]">
                  <span className="min-w-0 flex-1">
                    {t("drive.linkMadeOn", { date: date(s.created_at) })}
                    {s.has_password && ` · ${t("drive.withPassword")}`}
                    {s.expires_at && ` · ${s.expired ? t("drive.expired") : t("drive.expires", { date: date(s.expires_at) })}`}
                  </span>
                  <Button variant="ghost" size="sm" disabled={remove.isPending} onClick={() => remove.mutate(s.id)}>
                    {t("drive.turnOff")}
                  </Button>
                </li>
              ))}
            </ul>
          </div>
        )}
        <div className="flex justify-end">
          <Button variant="secondary" onClick={onClose}>
            {t("common.close")}
          </Button>
        </div>
      </div>
    </Modal>
  );
}
