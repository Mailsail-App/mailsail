import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  File,
  FileArchive,
  FileAudio,
  FileImage,
  FileText,
  FileVideo,
  Folder,
  FolderInput,
  FolderPlus,
  HardDrive,
  MoreVertical,
  Pencil,
  RotateCcw,
  Search,
  Share2,
  Trash2,
  Upload,
  Users,
  X,
} from "lucide-react";
import { useRef, useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, NavLink, useNavigate, useParams } from "react-router";

import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { api, ApiError, errorText } from "../api";
import { useConfirm } from "../confirm";
import { TopSearch, useShell } from "../layout";
import { Alert, Button, CopyButton, cx, Empty, IconButton, Loading, Modal, TextField, useDateFormat } from "../ui";
import { PeopleAccess } from "./PeopleAccess";
import { downloadUrl, driveKey, formatSize, shareLink, uploadFile, type DriveItem, type Listing, type Share, type Usage } from "./api";

function FileIcon({ item }: { item: DriveItem }) {
  if (item.kind === "folder") return <Folder className="size-[18px] shrink-0 fill-sail/15 text-sail" aria-hidden="true" />;
  const ext = item.name.split(".").pop()?.toLowerCase() ?? "";
  if (["png", "jpg", "jpeg", "gif", "webp", "svg", "heic", "avif"].includes(ext))
    return <FileImage className="size-[18px] shrink-0 text-rose-500" aria-hidden="true" />;
  if (["mp4", "mov", "webm", "mkv", "avi"].includes(ext))
    return <FileVideo className="size-[18px] shrink-0 text-violet-500" aria-hidden="true" />;
  if (["mp3", "wav", "m4a", "flac", "ogg"].includes(ext))
    return <FileAudio className="size-[18px] shrink-0 text-amber-500" aria-hidden="true" />;
  if (["zip", "tar", "gz", "7z", "rar"].includes(ext))
    return <FileArchive className="size-[18px] shrink-0 text-orange-500" aria-hidden="true" />;
  if (["pdf", "doc", "docx", "txt", "md", "csv", "xls", "xlsx", "ppt", "pptx"].includes(ext))
    return <FileText className="size-[18px] shrink-0 text-sky-600" aria-hidden="true" />;
  return <File className="size-[18px] shrink-0 text-text2" aria-hidden="true" />;
}

interface Transfer {
  key: string;
  name: string;
  size: number;
  done: number;
  error?: string;
}

export function DrivePage({ trash = false, shared = false }: { trash?: boolean; shared?: boolean }) {
  const { t, i18n } = useTranslation();
  const confirm = useConfirm();
  const { navOpen } = useShell();
  const { folderId } = useParams();
  const parent = trash || shared ? null : (folderId ?? null);
  const client = useQueryClient();
  const navigate = useNavigate();
  const [query, setQuery] = useState("");
  const q = query.trim();
  const listing = useQuery({
    queryKey: [...driveKey, "list", parent],
    enabled: !trash && !shared && !q,
    queryFn: () => api<Listing>("GET", parent ? `/drive/items?parent=${parent}` : "/drive/items"),
  });
  const trashList = useQuery({ queryKey: [...driveKey, "trash"], enabled: trash, queryFn: () => api<DriveItem[]>("GET", "/drive/trash") });
  const sharedList = useQuery({ queryKey: [...driveKey, "shared"], enabled: shared && !q, queryFn: () => api<DriveItem[]>("GET", "/drive/shared") });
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

  const items = trash ? trashList.data : q ? found.data : shared ? sharedList.data : listing.data?.items;
  const pending = trash ? trashList.isPending : q ? found.isPending : shared ? sharedList.isPending : listing.isPending;
  // Someone else's folder: only its editors add to it.
  const readOnly = shared || listing.data?.folder?.role === "viewer";
  const date = useDateFormat();
  const lang = i18n.resolvedLanguage;
  const notFound = listing.error instanceof ApiError && listing.error.status === 404;

  return (
    <div className="flex h-full min-h-0">
      {!trash && (
        <TopSearch>
          <div className="flex h-11 items-center gap-2.5 rounded-full bg-accent-surface px-4 text-text2 transition-all focus-within:bg-surface focus-within:shadow-sm focus-within:ring-2 focus-within:ring-sail/25">
            <Search className="size-[18px] shrink-0 text-text2" aria-hidden="true" />
            <input
              type="search"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={t("drive.search")}
              aria-label={t("drive.search")}
              className="min-w-0 flex-1 border-0 bg-transparent text-sm text-ink outline-none placeholder:text-text2/80"
            />
            {query && (
              <button type="button" aria-label={t("common.close")} onClick={() => setQuery("")} className="flex size-6 items-center justify-center rounded-full text-text2 hover:bg-surface-muted hover:text-ink">
                <X className="size-3.5" aria-hidden="true" />
              </button>
            )}
          </div>
        </TopSearch>
      )}
      {navOpen ? (
        <aside className="flex w-[240px] shrink-0 flex-col pb-4 pr-3 pt-1" aria-label={t("drive.title")}>
          {!trash && !readOnly && (
            <div className="mb-3 flex items-center gap-2 pl-3">
              <button
                type="button"
                onClick={() => fileInput.current?.click()}
                className="flex h-11 items-center gap-2 rounded-2xl bg-surface px-4 text-sm font-semibold text-ink shadow-xs ring-1 ring-line/80 transition-all hover:bg-surface-subtle hover:shadow-sm"
              >
                <Upload className="size-4 text-sail" aria-hidden="true" />
                {t("drive.upload")}
              </button>
              <Tooltip>
                <TooltipTrigger
                  render={
                    <button
                      type="button"
                      onClick={() => setDialog({ kind: "folder" })}
                      aria-label={t("drive.newFolder")}
                      className="flex size-11 items-center justify-center rounded-2xl bg-surface text-text2 shadow-xs ring-1 ring-line/80 transition-all hover:bg-surface-subtle hover:text-ink"
                    />
                  }
                >
                  <FolderPlus className="size-4" aria-hidden="true" />
                </TooltipTrigger>
                <TooltipContent>{t("drive.newFolder")}</TooltipContent>
              </Tooltip>
            </div>
          )}
          <nav className="flex flex-col gap-0.5">
            <SideLink to="/drive" end icon={<HardDrive className="size-[17px] shrink-0" aria-hidden="true" />}>
              {t("drive.myDrive")}
            </SideLink>
            <SideLink to="/drive/shared" icon={<Users className="size-[17px] shrink-0" aria-hidden="true" />}>
              {t("drive.sharedWithMe")}
            </SideLink>
            <SideLink to="/drive/trash" icon={<Trash2 className="size-[17px] shrink-0" aria-hidden="true" />}>
              {t("drive.trash")}
            </SideLink>
          </nav>
          <div className="flex-1" />
          {usage.data && (
            <div className="border-t border-line-subtle pl-6 pr-3 pt-3 text-xs text-text2">
              {usage.data.limit ? (
                <>
                  <div className="mb-1.5 h-1.5 w-full overflow-hidden rounded-full bg-surface-muted">
                    <div
                      className="h-full rounded-full bg-sail transition-[width]"
                      style={{ width: `${Math.min(100, Math.round((usage.data.used / usage.data.limit) * 100))}%` }}
                    />
                  </div>
                  <span>{t("drive.usedOf", { used: formatSize(usage.data.used, lang), limit: formatSize(usage.data.limit, lang) })}</span>
                </>
              ) : (
                <span>{t("drive.used", { used: formatSize(usage.data.used, lang) })}</span>
              )}
            </div>
          )}
        </aside>
      ) : (
        <aside className="flex w-16 shrink-0 flex-col items-center gap-1 pb-3 pt-1" aria-label={t("drive.title")}>
          {!trash && !readOnly && (
            <Tooltip>
              <TooltipTrigger
                render={
                  <button
                    type="button"
                    aria-label={t("drive.upload")}
                    onClick={() => fileInput.current?.click()}
                    className="mb-3 flex size-11 items-center justify-center rounded-2xl bg-surface text-sail shadow-xs ring-1 ring-line/80 hover:bg-surface-subtle"
                  />
                }
              >
                <Upload className="size-4" aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent side="right">{t("drive.upload")}</TooltipContent>
            </Tooltip>
          )}
          <NavLink
            to="/drive"
            end
            aria-label={t("drive.myDrive")}
            className={({ isActive }) => cx("flex size-10 items-center justify-center rounded-full transition-colors", isActive ? "bg-sail-soft text-sail-deep" : "text-text2 hover:bg-canvas-hover hover:text-ink")}
          >
            <HardDrive className="size-[17px]" aria-hidden="true" />
          </NavLink>
          <NavLink
            to="/drive/shared"
            aria-label={t("drive.sharedWithMe")}
            className={({ isActive }) => cx("flex size-10 items-center justify-center rounded-full transition-colors", isActive ? "bg-sail-soft text-sail-deep" : "text-text2 hover:bg-canvas-hover hover:text-ink")}
          >
            <Users className="size-[17px]" aria-hidden="true" />
          </NavLink>
          <NavLink
            to="/drive/trash"
            aria-label={t("drive.trash")}
            className={({ isActive }) => cx("flex size-10 items-center justify-center rounded-full transition-colors", isActive ? "bg-sail-soft text-sail-deep" : "text-text2 hover:bg-canvas-hover hover:text-ink")}
          >
            <Trash2 className="size-[17px]" aria-hidden="true" />
          </NavLink>
        </aside>
      )}
      <main className="mx-2 mb-2 flex min-w-0 flex-1 flex-col overflow-hidden rounded-2xl bg-surface shadow-[0_1px_3px_rgba(15,23,42,0.05)] ring-1 ring-line/70 sm:mb-3 sm:ml-0 sm:mr-3 sm:rounded-3xl">
        <div className="flex flex-wrap items-center gap-3 border-b border-line-subtle px-6 py-3.5">
          <nav aria-label={t("drive.path")} className="flex min-w-0 flex-1 items-center gap-1.5 text-lg font-semibold tracking-tight text-ink">
            {trash ? (
              <span>{t("drive.trash")}</span>
            ) : shared && !q ? (
              <span>{t("drive.sharedWithMe")}</span>
            ) : q ? (
              <span>{t("drive.results", { query: q })}</span>
            ) : (
              <>
                <Link to="/drive" className="rounded-lg px-1.5 py-0.5 hover:bg-surface-muted">
                  {t("drive.myDrive")}
                </Link>
                {listing.data?.path.map((f) => (
                  <span key={f.id} className="flex min-w-0 items-center gap-1.5">
                    <span className="text-text2/60">/</span>
                    <Link to={`/drive/f/${f.id}`} className="truncate rounded-lg px-1.5 py-0.5 hover:bg-surface-muted">
                      {f.name}
                    </Link>
                  </span>
                ))}
              </>
            )}
          </nav>
          {trash ? (
            <Button variant="danger" size="sm" disabled={!trashList.data?.length} onClick={async () => (await confirm(t("drive.emptyConfirm"), { action: t("drive.emptyTrash") })) && run.mutate(() => api("DELETE", "/drive/trash"))}>
              {t("drive.emptyTrash")}
            </Button>
          ) : (
            <>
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
        <div className="flex flex-col gap-2.5 px-6 pt-3 empty:hidden">
          <Alert>{error}</Alert>
          {trash && <p className="text-xs text-text2">{t("drive.trashNote")}</p>}
          {transfers.map((x) => (
            <div key={x.key} className="rounded-xl border border-line bg-surface-subtle px-3.5 py-2.5 text-sm">
              <div className="flex items-center gap-2">
                <span className="min-w-0 flex-1 truncate font-medium">{x.name}</span>
                <span className="text-xs tabular-nums text-text2">{x.error ? "" : `${Math.floor((x.done / x.size) * 100)}%`}</span>
                {x.error && (
                  <Button variant="ghost" size="sm" onClick={() => setTransfers((list) => list.filter((y) => y.key !== x.key))}>
                    {t("common.dismiss")}
                  </Button>
                )}
              </div>
              {x.error ? <p className="text-xs text-danger">{x.error}</p> : <progress className="mt-1.5 h-1.5 w-full accent-sail" max={x.size} value={x.done} />}
            </div>
          ))}
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-6 py-2">
          {notFound ? (
            <Empty>{t("drive.folderGone")}</Empty>
          ) : pending ? (
            <Loading />
          ) : !items?.length ? (
            <Empty>{trash ? t("drive.trashEmpty") : q ? t("drive.noMatches") : shared ? t("drive.sharedEmpty") : t("drive.empty")}</Empty>
          ) : (
            <table className="w-full text-sm">
              <thead className="text-left text-xs text-text2">
                <tr className="border-b border-line-subtle">
                  <th className="py-2.5 font-medium">{t("drive.name")}</th>
                  <th className="w-44 py-2.5 font-medium">{trash ? t("drive.deleted") : t("drive.modified")}</th>
                  <th className="w-28 py-2.5 font-medium">{t("drive.size")}</th>
                  <th className="w-32 py-2.5">
                    <span className="sr-only">{t("drive.actions")}</span>
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line-subtle">
                {items.map((it) => (
                  <tr key={it.id} className="group transition-colors hover:bg-surface-subtle" data-testid="drive-row">
                    <td className="py-2.5 pr-3">
                      <span className="flex min-w-0 items-center gap-3">
                        <FileIcon item={it} />
                        {it.kind === "folder" && !trash ? (
                          <Link to={`/drive/f/${it.id}`} onClick={() => setQuery("")} className="truncate font-medium text-ink hover:text-sail hover:underline">
                            {it.name}
                          </Link>
                        ) : it.kind === "file" && !trash ? (
                          <a href={downloadUrl(it.id)} className="truncate font-medium text-ink hover:text-sail hover:underline">
                            {it.name}
                          </a>
                        ) : (
                          <span className="truncate font-medium text-ink">{it.name}</span>
                        )}
                        {it.shared && <span className="shrink-0 rounded-full bg-sail-tint px-2 py-0.5 text-[11px] font-medium text-sail-deep">{t("drive.shared")}</span>}
                        {it.shared_with > 0 && (
                          <span className="shrink-0 rounded-full bg-surface-muted px-2 py-0.5 text-[11px] font-medium text-text2">{t("drive.sharedWithCount", { count: it.shared_with })}</span>
                        )}
                        {it.owner && <span className="hidden shrink-0 truncate text-xs text-text2 sm:inline">{t("drive.ownedBy", { name: it.owner.display_name || it.owner.email })}</span>}
                      </span>
                    </td>
                    <td className="py-2.5 text-xs tabular-nums text-text2">{date(trash ? it.trashed_at : it.updated_at)}</td>
                    <td className="py-2.5 text-xs tabular-nums text-text2">{it.kind === "file" ? formatSize(it.size, lang) : "—"}</td>
                    <td className="py-2">
                      <span className="flex items-center justify-end gap-0.5">
                        {trash ? (
                          <>
                            <Tooltip>
                              <TooltipTrigger
                                render={<IconButton aria-label={t("drive.restore")} onClick={() => run.mutate(() => api("POST", `/drive/trash/${it.id}/restore`))} />}
                              >
                                <RotateCcw className="size-4" aria-hidden="true" />
                              </TooltipTrigger>
                              <TooltipContent>{t("drive.restore")}</TooltipContent>
                            </Tooltip>
                            <Tooltip>
                              <TooltipTrigger
                                render={
                                  <IconButton
                                    aria-label={t("drive.deleteForever")}
                                    className="hover:text-danger"
                                    onClick={async () => (await confirm(t("drive.deleteConfirm", { name: it.name }))) && run.mutate(() => api("DELETE", `/drive/trash/${it.id}`))}
                                  />
                                }
                              >
                                <Trash2 className="size-4" aria-hidden="true" />
                              </TooltipTrigger>
                              <TooltipContent>{t("drive.deleteForever")}</TooltipContent>
                            </Tooltip>
                          </>
                        ) : it.role === "viewer" ? null : (
                          <>
                            <Tooltip>
                              <TooltipTrigger
                                render={
                                  <IconButton
                                    aria-label={t("drive.share")}
                                    className="opacity-60 transition-opacity group-hover:opacity-100 focus-visible:opacity-100"
                                    onClick={() => setDialog({ kind: "share", item: it })}
                                  />
                                }
                              >
                                <Share2 className="size-4" aria-hidden="true" />
                              </TooltipTrigger>
                              <TooltipContent>{t("drive.share")}</TooltipContent>
                            </Tooltip>
                            <Tooltip>
                              <TooltipTrigger
                                render={
                                  <IconButton
                                    aria-label={t("drive.delete", { name: it.name })}
                                    className="opacity-60 transition-opacity hover:text-danger group-hover:opacity-100 focus-visible:opacity-100"
                                    onClick={() => run.mutate(() => api("DELETE", `/drive/items/${it.id}`))}
                                  />
                                }
                              >
                                <Trash2 className="size-4" aria-hidden="true" />
                              </TooltipTrigger>
                              <TooltipContent>{t("common.delete")}</TooltipContent>
                            </Tooltip>
                            <DropdownMenu>
                              <DropdownMenuTrigger render={<IconButton aria-label={t("drive.moreActions")} />}>
                                <MoreVertical className="size-4" aria-hidden="true" />
                              </DropdownMenuTrigger>
                              <DropdownMenuContent align="end" className="rounded-xl border-line/80 p-1 shadow-lg">
                                <DropdownMenuItem onClick={() => setDialog({ kind: "rename", item: it })} className="gap-2 rounded-lg">
                                  <Pencil className="size-3.5 text-text2" aria-hidden="true" />
                                  {t("drive.rename")}
                                </DropdownMenuItem>
                                <DropdownMenuItem onClick={() => setDialog({ kind: "move", item: it })} className="gap-2 rounded-lg">
                                  <FolderInput className="size-3.5 text-text2" aria-hidden="true" />
                                  {t("drive.move")}
                                </DropdownMenuItem>
                              </DropdownMenuContent>
                            </DropdownMenu>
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

function SideLink({ to, end, icon, children }: { to: string; end?: boolean; icon: ReactNode; children: ReactNode }) {
  return (
    <NavLink
      to={to}
      end={end}
      className={({ isActive }) =>
        cx(
          "flex h-8 items-center gap-3.5 rounded-r-full pl-6 pr-3 text-[13.5px] transition-colors",
          isActive ? "bg-sail-soft font-semibold text-sail-deep" : "text-ink/85 hover:bg-canvas-hover",
        )
      }
    >
      {icon}
      <span className="truncate">{children}</span>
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
        <ul className="max-h-60 overflow-y-auto rounded-xl border border-line">
          {folders.length === 0 && <li className="px-3 py-2 text-sm text-text2">{t("drive.noFolders")}</li>}
          {folders.map((f) => (
            <li key={f.id}>
              <button type="button" className="flex w-full items-center gap-2.5 px-3 py-2 text-left text-sm hover:bg-surface-subtle" onClick={() => setAt(f.id)}>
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
  const shares = useQuery({ queryKey: [...driveKey, "shares", item.id], enabled: item.role === "owner", queryFn: () => api<Share[]>("GET", `/drive/items/${item.id}/shares`) });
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
        <PeopleAccess item={item} changed={changed} />
        {item.role !== "owner" ? null : made ? (
          <div className="flex flex-col gap-2">
            <Alert tone="success">{t("drive.linkMade")}</Alert>
            <div className="flex items-center gap-2">
              <Input readOnly value={made} aria-label={t("drive.link")} className="h-9 min-w-0 flex-1 rounded-lg border-line bg-surface px-2.5 text-sm" onFocus={(e) => e.target.select()} />
              <CopyButton value={made} />
            </div>
          </div>
        ) : (
          <form className="flex flex-col gap-3 border-t border-line-subtle pt-4" onSubmit={submit}>
            <h3 className="text-sm font-semibold">{t("drive.publicLink")}</h3>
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
        {item.role === "owner" && !!shares.data?.length && (
          <div>
            <h3 className="mb-2 text-sm font-semibold">{t("drive.links")}</h3>
            <ul className="divide-y divide-line-subtle rounded-xl border border-line">
              {shares.data.map((s) => (
                <li key={s.id} className="flex items-center gap-2 px-3 py-2 text-xs">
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
