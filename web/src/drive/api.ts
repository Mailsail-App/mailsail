import { api, ApiError } from "../api";

export interface DriveItem {
  id: string;
  parent_id: string | null;
  kind: "folder" | "file";
  name: string;
  size: number;
  content_type: string;
  shared: boolean;
  /** How many people and groups in the workspace the item is shared with. */
  shared_with: number;
  /** The caller's access: owner, editor or viewer. */
  role: "owner" | "editor" | "viewer";
  /** Set for someone else's item. */
  owner?: { id: string; email: string; display_name: string };
  trashed_at?: string;
  created_at: string;
  updated_at: string;
}

export interface Listing {
  folder: DriveItem | null;
  path: DriveItem[];
  items: DriveItem[];
}

export interface Upload {
  id: string;
  parent_id: string | null;
  name: string;
  size: number;
  part_size: number;
  parts: number;
  next_part: number;
  uploaded: number;
}

export interface Usage {
  used: number;
  limit: number | null;
  drive: number;
}

export interface Share {
  id: string;
  item_id: string;
  has_password: boolean;
  expires_at: string | null;
  expired: boolean;
  created_at: string;
}

export interface Shared {
  needs_password: boolean;
  item?: DriveItem;
  folder?: DriveItem;
  path?: DriveItem[];
  items?: DriveItem[];
}

export const driveKey = ["drive"] as const;

export function downloadUrl(id: string) {
  return `/api/v1/drive/items/${id}/download`;
}

export function shareLink(token: string) {
  return `${window.location.origin}/s/${token}`;
}

/** Remembers unfinished uploads, so picking the same file again resumes it. */
const resumeKey = (file: File, parent: string | null) => `mailsail.upload:${parent ?? "top"}:${file.name}:${file.size}:${file.lastModified}`;

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

/** A part's upload, retried a few times when the connection drops. */
async function putPart(id: string, n: number, blob: Blob, signal: AbortSignal) {
  for (let attempt = 0; ; attempt++) {
    if (signal.aborted) throw new ApiError(0, "canceled", "Canceled.");
    try {
      return await api<Upload>("PUT", `/drive/uploads/${id}/parts/${n}`, blob);
    } catch (err) {
      if (!(err instanceof ApiError) || err.status !== 0 || attempt >= 4) throw err;
      await sleep(1000 * 2 ** attempt);
    }
  }
}

/** Uploads a file in parts and adds it to the drive; resumes an earlier, unfinished upload of the same file. */
export async function uploadFile(file: File, parent: string | null, onProgress: (done: number) => void, signal: AbortSignal): Promise<DriveItem> {
  const key = resumeKey(file, parent);
  let up: Upload | null = null;
  const saved = localStorage.getItem(key);
  if (saved) {
    up = await api<Upload>("GET", `/drive/uploads/${saved}`).catch(() => null);
  }
  up ??= await api<Upload>("POST", "/drive/uploads", { parent_id: parent, name: file.name, size: file.size, content_type: file.type });
  localStorage.setItem(key, up.id);
  onProgress(up.uploaded);
  for (let n = 0; n < up.parts; n++) {
    if (n < up.next_part) continue;
    const blob = file.slice(n * up.part_size, Math.min((n + 1) * up.part_size, file.size));
    const next = await putPart(up.id, n, blob, signal);
    onProgress(next.uploaded);
    up = { ...next, part_size: up.part_size };
    // Parts sent before a resume may lie past next_part.
    n = Math.max(n, next.next_part - 1);
  }
  const item = await api<DriveItem>("POST", `/drive/uploads/${up.id}/finish`);
  localStorage.removeItem(key);
  return item;
}

export function formatSize(bytes: number, lang?: string) {
  const units = ["B", "KB", "MB", "GB", "TB"];
  let v = bytes;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${new Intl.NumberFormat(lang, { maximumFractionDigits: i === 0 ? 0 : 1 }).format(v)} ${units[i]}`;
}
