import { cx } from "../ui";

/** Icon paths from the design system (24×24, 1.8 stroke). */
export const icons = {
  inbox: "M3 13 5.5 5h13L21 13v5a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1zM3 13h5l1.5 2.5h5L16 13h5",
  star: "m12 3 2.7 5.6 6.1.8-4.5 4.3 1.1 6.1L12 16.9l-5.4 2.9 1.1-6.1L3.2 9.4l6.1-.8z",
  drafts: "M6 3h8l4 4v14H6zM14 3v4h4",
  sent: "M21 3 10 14M21 3l-7 18-4-7-7-4z",
  archive: "M4 4h16v5H4zM5 9v10h14V9M10 13h4",
  junk: "M12 3 4 6v6c0 4.5 3.2 7.8 8 9 4.8-1.2 8-4.5 8-9V6zM12 8v5M12 16v.5",
  trash: "M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13",
  block: "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM5.6 5.6l12.8 12.8",
  folder: "M3 7a2 2 0 0 1 2-2h4l2 2.5h8a2 2 0 0 1 2 2V17a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z",
  compose: "M4 20h4L19.5 8.5l-4-4L4 16z",
  search: "M17.5 11a6.5 6.5 0 1 1-13 0 6.5 6.5 0 0 1 13 0zM16 16l4.5 4.5",
  reply: "M9 7 4 12l5 5M4 12h10a6 6 0 0 1 6 6v1",
  replyAll: "M12 7l-5 5 5 5M7 7l-5 5 5 5M7 12h7a6 6 0 0 1 6 6v1",
  forward: "m15 7 5 5-5 5M20 12H10a6 6 0 0 0-6 6v1",
  close: "M6 6l12 12M18 6 6 18",
  send: "M21 3 10 14M21 3l-7 18-4-7-7-4z",
  attach: "m20 11-8.5 8.5a5 5 0 0 1-7-7L13 4a3.5 3.5 0 0 1 5 5l-8.5 8.5a2 2 0 0 1-3-3L14 7",
  file: "M6 3h8l4 4v14H6zM14 3v4h4",
  unread: "M3 6h18v12H3zM3 7l9 6 9-6",
  back: "M15 6l-6 6 6 6",
  mail: "M3 6h18v12H3zM3 7l9 6 9-6",
  settings: "M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6zM19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z",
  plus: "M12 5v14M5 12h14",
  shield: "M12 3 4 6v6c0 4.5 3.2 7.8 8 9 4.8-1.2 8-4.5 8-9V6zM9 12l2 2 4-4",
} as const;

export function Icon({ d, className }: { d: string; className?: string }) {
  return (
    <svg viewBox="0 0 24 24" className={cx("size-[18px] shrink-0", className)} fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d={d} />
    </svg>
  );
}

export function roleIcon(role: string | null): string {
  switch (role) {
    case "inbox":
      return icons.inbox;
    case "drafts":
      return icons.drafts;
    case "sent":
      return icons.sent;
    case "archive":
      return icons.archive;
    case "junk":
      return icons.junk;
    case "trash":
      return icons.trash;
  }
  return icons.folder;
}
