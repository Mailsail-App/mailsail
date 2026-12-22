import { Ellipsis, Pencil, X } from "lucide-react";
import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { cx } from "../ui";
import { renderUrl } from "./jmap";

/** The message below a reply, folded away as in Gmail; it can be opened, edited as text or left out. */
export function QuoteView({ accountId, emailId, own, onEdit, onRemove }: { accountId: string; emailId: string | null; /** emailId is the draft itself: show only what it quotes. */ own: boolean; onEdit: () => void; onRemove: () => void }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  // A draft gets a new id each time it is saved: keep the one opened.
  const [shown, setShown] = useState<string | null>(null);
  const [height, setHeight] = useState(80);
  const frame = useRef<HTMLIFrameElement>(null);
  const fit = () => {
    const doc = frame.current?.contentDocument;
    if (!doc?.body) return;
    if (own) {
      const all = doc.querySelectorAll(".gmail_quote");
      const quoted = [...all].find((q) => !q.parentElement?.closest(".gmail_quote"));
      if (quoted) doc.body.replaceChildren(quoted);
    }
    setHeight(Math.max(40, doc.documentElement.scrollHeight));
  };
  const small = "flex h-6 items-center gap-1 rounded-full px-2 text-xs text-text2 transition-colors hover:bg-surface-muted hover:text-ink";
  return (
    <div className="px-4 pb-3">
      <div className="flex items-center gap-1">
        <button
          type="button"
          aria-expanded={open}
          aria-label={open ? t("mail.format.quoteHide") : t("mail.format.quoteShow")}
          title={open ? t("mail.format.quoteHide") : t("mail.format.quoteShow")}
          disabled={!emailId}
          className={cx("flex h-3.5 items-center rounded-full bg-surface-muted px-2 text-text2 transition-colors hover:bg-line hover:text-ink", open && "bg-line")}
          onClick={() => {
            if (!open) setShown(emailId);
            setOpen(!open);
          }}
        >
          <Ellipsis className="size-4" aria-hidden="true" />
        </button>
        {open && (
          <>
            <button type="button" className={small} onClick={onEdit}>
              <Pencil className="size-3" aria-hidden="true" />
              {t("mail.format.quoteEdit")}
            </button>
            <button type="button" className={small} onClick={onRemove}>
              <X className="size-3" aria-hidden="true" />
              {t("mail.format.quoteRemove")}
            </button>
          </>
        )}
      </div>
      {open && shown && (
        <iframe
          ref={frame}
          title={t("mail.format.quoted")}
          src={renderUrl(accountId, shown, false)}
          sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox"
          referrerPolicy="no-referrer"
          className="mt-2 block w-full rounded-lg border border-line/60 bg-white"
          style={{ height }}
          onLoad={fit}
        />
      )}
    </div>
  );
}
