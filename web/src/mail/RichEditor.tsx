import { EditorContent, useEditor, useEditorState, type Editor } from "@tiptap/react";
import {
  AlignCenter,
  AlignLeft,
  AlignRight,
  Baseline,
  Bold,
  ChevronDown,
  ImageUp,
  IndentDecrease,
  IndentIncrease,
  Italic,
  Link2,
  List,
  ListOrdered,
  Paperclip,
  Redo2,
  RemoveFormatting,
  Strikethrough,
  TextQuote,
  Trash2,
  Type,
  Underline,
  Undo2,
  Unlink,
} from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Button, cx, inputClass } from "../ui";
import { editorHtml, FONT_SIZES, inlineUrl, textToHtml, type InlineFile } from "./compose-html";
import { contentHtml, extensions, inputRules, pasteRules } from "./editor-schema";

/** What the page around the editor may do with it. */
export interface RichEditorHandle {
  editor: Editor;
  /** Replaces everything; Undo brings it back. */
  setHtml(html: string, files: InlineFile[], accountId: string): void;
  insertText(text: string): void;
  insertImage(file: InlineFile, accountId: string): void;
}

/** Text with formatting. `html` is only read at first; `onChange` gives it as it is sent. */
export function RichEditor({
  id,
  label,
  html,
  accountId = "",
  files = [],
  autoFocus,
  placeholder,
  className,
  onChange,
  onReady,
  onFiles,
}: {
  id?: string;
  label: string;
  html: string;
  accountId?: string;
  files?: InlineFile[];
  autoFocus?: boolean;
  placeholder?: string;
  className?: string;
  onChange: (html: string) => void;
  onReady?: (handle: RichEditorHandle | null) => void;
  /** Files pasted or dropped on the text. */
  onFiles?: (files: File[]) => void;
}) {
  // The editor keeps its first callbacks: give them the current ones.
  const live = useRef({ onChange, onFiles, files, accountId });
  useEffect(() => {
    live.current = { onChange, onFiles, files, accountId };
  });
  const take = (list: FileList | undefined) => {
    if (!list?.length || !live.current.onFiles) return false;
    live.current.onFiles(Array.from(list));
    return true;
  };
  const [first] = useState(() => editorHtml(html, accountId, files));
  const editor = useEditor({
    extensions,
    content: first,
    // The CSP allows no <style> tags; index.css has these rules.
    injectCSS: false,
    enableInputRules: inputRules,
    enablePasteRules: pasteRules,
    autofocus: autoFocus ? "start" : false,
    editorProps: {
      attributes: { ...(id ? { id } : {}), role: "textbox", "aria-multiline": "true", "aria-label": label, class: cx("rich-text outline-none", className) },
      transformPastedHTML: (pasted) => editorHtml(pasted, live.current.accountId, live.current.files),
      handlePaste: (_, event) => {
        const data = event.clipboardData;
        // Word and Excel give a picture of the text along with it: the text is meant.
        if (!data?.files.length || data.getData("text/plain").trim()) return false;
        return take(data.files);
      },
      handleDrop: (view, event, _slice, moved) => {
        if (moved || !event.dataTransfer?.files.length) return false;
        const at = view.posAtCoords({ left: event.clientX, top: event.clientY });
        if (at) editorRef.current?.commands.setTextSelection(at.pos);
        event.preventDefault();
        return take(event.dataTransfer.files);
      },
    },
    onUpdate: ({ editor: e }) => live.current.onChange(contentHtml(e)),
  });
  const editorRef = useRef<Editor | null>(null);
  const ready = useRef(onReady);
  useEffect(() => {
    editorRef.current = editor;
    const tell = ready.current;
    tell?.({
      editor,
      setHtml: (next, inline, account) => void editor.commands.setContent(editorHtml(next, account, inline), { emitUpdate: true }),
      insertText: (text) => void editor.chain().focus().insertContent(text.includes("\n") ? textToHtml(text) : text).run(),
      insertImage: (file, account) => {
        const src = inlineUrl(account, file);
        const probe = new Image();
        const insert = () =>
          editor.isDestroyed ||
          editor
            .chain()
            .focus()
            .insertContent([{ type: "image", attrs: { src, cid: file.cid, alt: file.name, width: probe.naturalWidth ? Math.min(probe.naturalWidth, 640) : null } }, { type: "text", text: " " }])
            .run();
        probe.onload = insert;
        probe.onerror = insert;
        probe.src = src;
      },
    });
    return () => tell?.(null);
  }, [editor]);
  const empty = useEditorState({ editor, selector: ({ editor: e }) => e.isEmpty });
  return (
    <div className="relative">
      {placeholder && empty && (
        <p aria-hidden="true" className={cx("pointer-events-none absolute inset-x-0 top-0 whitespace-pre-line", className, "text-text2/70")}>
          {placeholder}
        </p>
      )}
      <EditorContent editor={editor} />
    </div>
  );
}

const FONTS: [string, string][] = [
  ["Sans Serif", ""],
  ["Serif", "times new roman, serif"],
  ["Fixed Width", "monospace"],
  ["Wide", "arial black, sans-serif"],
  ["Narrow", "arial narrow, sans-serif"],
  ["Comic Sans MS", "comic sans ms, sans-serif"],
  ["Garamond", "garamond, times new roman, serif"],
  ["Georgia", "georgia, serif"],
  ["Tahoma", "tahoma, sans-serif"],
  ["Trebuchet MS", "trebuchet ms, sans-serif"],
  ["Verdana", "verdana, sans-serif"],
];
/** These name a kind of letter, not a font: they are translated. */
const NAMED: Record<string, string> = { "Sans Serif": "sans", Serif: "serif", "Fixed Width": "fixed", Wide: "wide", Narrow: "narrow" };

const COLORS = [
  "#000000 #444444 #666666 #999999 #cccccc #eeeeee #f3f3f3 #ffffff",
  "#ff0000 #ff9900 #ffff00 #00ff00 #00ffff #0000ff #9900ff #ff00ff",
  "#f4cccc #fce5cd #fff2cc #d9ead3 #d0e0e3 #cfe2f3 #d9d2e9 #ead1dc",
  "#ea9999 #f9cb9c #ffe599 #b6d7a8 #a2c4c9 #9fc5e8 #b4a7d6 #d5a6bd",
  "#e06666 #f6b26b #ffd966 #93c47d #76a5af #6fa8dc #8e7cc3 #c27ba0",
  "#cc0000 #e69138 #f1c232 #6aa84f #45818e #3d85c6 #674ea7 #a64d79",
  "#990000 #b45f06 #bf9000 #38761d #134f5c #0b5394 #351c75 #741b47",
].map((row) => row.split(" "));

/** A color as in COLORS; the browser writes "rgb(…)". */
const hex = (color: string) => {
  const m = /^rgb\((\d+), ?(\d+), ?(\d+)\)$/.exec(color);
  return m ? `#${m.slice(1).map((n) => Number(n).toString(16).padStart(2, "0")).join("")}` : color.toLowerCase();
};

const bare = (font: string) => font.toLowerCase().replace(/["'\s]/g, "");

/** The formatting bar, laid out as Gmail's. `onMenu` tells whether one of its menus is open. */
export function FormatBar({ editor, onMenu, className }: { editor: Editor; onMenu?: (open: boolean) => void; className?: string }) {
  const { t } = useTranslation();
  const s = useEditorState({
    editor,
    selector: ({ editor: e }) => {
      const style = e.getAttributes("textStyle") as { fontFamily?: string; fontSize?: string; color?: string; backgroundColor?: string };
      return {
        undo: e.can().undo(),
        redo: e.can().redo(),
        bold: e.isActive("bold"),
        italic: e.isActive("italic"),
        underline: e.isActive("underline"),
        strike: e.isActive("strike"),
        ordered: e.isActive("orderedList"),
        bullet: e.isActive("bulletList"),
        quote: e.isActive("blockquote"),
        align: e.isActive({ textAlign: "center" }) ? "center" : e.isActive({ textAlign: "right" }) ? "right" : "left",
        font: style.fontFamily ?? "",
        size: style.fontSize ?? "",
        color: style.color ?? "",
        back: style.backgroundColor ?? "",
      };
    },
  });
  const run = () => editor.chain().focus();
  const fontName = (name: string) => (NAMED[name] ? t(`mail.format.fonts.${NAMED[name]}`) : name);
  const font = FONTS.find(([, css]) => css && bare(css) === bare(s.font)) ?? FONTS[0]!;
  const sizes = Object.entries(FONT_SIZES) as [keyof typeof FONT_SIZES, string][];
  const aligns = [
    ["left", AlignLeft],
    ["center", AlignCenter],
    ["right", AlignRight],
  ] as const;
  const AlignIcon = aligns.find(([a]) => a === s.align)![1];
  const line = <span className="mx-0.5 h-5 w-px shrink-0 bg-line" aria-hidden="true" />;

  return (
    <div role="toolbar" aria-label={t("mail.format.bar")} className={cx("flex items-center overflow-x-auto rounded-xl bg-surface-muted px-1.5 py-1 sm:flex-wrap", className)}>
      <Tool label={t("mail.format.undo")} disabled={!s.undo} onClick={() => run().undo().run()} icon={<Undo2 />} />
      <Tool label={t("mail.format.redo")} disabled={!s.redo} onClick={() => run().redo().run()} icon={<Redo2 />} />
      {line}
      <Menu
        editor={editor}
        label={t("mail.format.font")}
        onMenu={onMenu}
        trigger={<span className="w-16 truncate text-left text-xs">{fontName(font[0])}</span>}
      >
        {(close) =>
          FONTS.map(([name, css]) => (
            <Choice
              key={name}
              on={name === font[0]}
              onClick={() => {
                close();
                if (css) run().setFontFamily(css).run();
                else run().unsetFontFamily().run();
              }}
            >
              <span style={{ fontFamily: css || "arial, sans-serif" }}>{fontName(name)}</span>
            </Choice>
          ))
        }
      </Menu>
      <Menu editor={editor} label={t("mail.format.size")} onMenu={onMenu} trigger={<Type className="size-4" aria-hidden="true" />}>
        {(close) =>
          sizes.map(([name, css]) => (
            <Choice
              key={name}
              on={css === s.size}
              onClick={() => {
                close();
                if (css) run().setFontSize(css).run();
                else run().unsetFontSize().run();
              }}
            >
              <span style={{ fontSize: css || "small" }}>{t(`mail.format.sizes.${name}`)}</span>
            </Choice>
          ))
        }
      </Menu>
      {line}
      <Tool label={t("mail.format.bold")} on={s.bold} onClick={() => run().toggleBold().run()} icon={<Bold />} />
      <Tool label={t("mail.format.italic")} on={s.italic} onClick={() => run().toggleItalic().run()} icon={<Italic />} />
      <Tool label={t("mail.format.underline")} on={s.underline} onClick={() => run().toggleUnderline().run()} icon={<Underline />} />
      <Menu editor={editor} label={t("mail.format.color")} onMenu={onMenu} wide trigger={<Baseline className="size-4" style={s.color ? { color: s.color } : undefined} aria-hidden="true" />}>
        {(close) => (
          <div className="flex flex-wrap gap-4 p-1">
            <Swatches
              title={t("mail.format.background")}
              none={t("mail.format.noColor")}
              current={s.back}
              onPick={(c) => {
                close();
                if (c) run().setBackgroundColor(c).run();
                else run().unsetBackgroundColor().run();
              }}
            />
            <Swatches
              title={t("mail.format.text")}
              none={t("mail.format.noColor")}
              current={s.color}
              onPick={(c) => {
                close();
                if (c) run().setColor(c).run();
                else run().unsetColor().run();
              }}
            />
          </div>
        )}
      </Menu>
      {line}
      <Menu editor={editor} label={t("mail.format.align")} onMenu={onMenu} trigger={<AlignIcon className="size-4" aria-hidden="true" />}>
        {(close) => (
          <div className="flex gap-0.5">
            {aligns.map(([name, Icon]) => (
              <Tool
                key={name}
                label={t(`mail.format.aligns.${name}`)}
                on={s.align === name}
                onClick={() => {
                  close();
                  if (name === "left") run().unsetTextAlign().run();
                  else run().setTextAlign(name).run();
                }}
                icon={<Icon />}
              />
            ))}
          </div>
        )}
      </Menu>
      <Tool label={t("mail.format.numbered")} on={s.ordered} onClick={() => run().toggleOrderedList().run()} icon={<ListOrdered />} />
      <Tool label={t("mail.format.bulleted")} on={s.bullet} onClick={() => run().toggleBulletList().run()} icon={<List />} />
      <Tool label={t("mail.format.indentLess")} onClick={() => run().changeIndent(-1).run()} icon={<IndentDecrease />} />
      <Tool label={t("mail.format.indentMore")} onClick={() => run().changeIndent(1).run()} icon={<IndentIncrease />} />
      <Tool label={t("mail.format.quote")} on={s.quote} onClick={() => run().toggleBlockquote().run()} icon={<TextQuote />} />
      <Tool label={t("mail.format.strike")} on={s.strike} onClick={() => run().toggleStrike().run()} icon={<Strikethrough />} />
      <Tool label={t("mail.format.clear")} onClick={() => run().unsetAllMarks().unsetTextAlign().resetAttributes("paragraph", "indent").run()} icon={<RemoveFormatting />} />
    </div>
  );
}

function Tool({ label, icon, on, disabled, onClick }: { label: string; icon: ReactNode; on?: boolean; disabled?: boolean; onClick: () => void }) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      aria-pressed={on}
      disabled={disabled}
      // The text keeps its selection.
      onMouseDown={(e) => e.preventDefault()}
      onClick={onClick}
      className={cx(
        "flex size-7 shrink-0 items-center justify-center rounded-md text-text2 transition-colors hover:bg-ink/8 hover:text-ink focus-visible:outline-2 focus-visible:outline-sail disabled:opacity-35 [&_svg]:size-4",
        on && "bg-sail-soft text-sail-deep hover:bg-sail-soft hover:text-sail-deep dark:bg-blue-500/25 dark:text-blue-200",
      )}
    >
      {icon}
    </button>
  );
}

function Menu({ editor, label, trigger, wide, onMenu, children }: { editor: Editor; label: string; trigger: ReactNode; wide?: boolean; onMenu?: (open: boolean) => void; children: (close: () => void) => ReactNode }) {
  const [open, setOpen] = useState(false);
  const change = (next: boolean) => {
    setOpen(next);
    onMenu?.(next);
  };
  return (
    <Popover open={open} onOpenChange={change}>
      <PopoverTrigger
        render={
          <button
            type="button"
            aria-label={label}
            title={label}
            className="flex h-7 shrink-0 items-center gap-0.5 rounded-md px-1.5 text-text2 transition-colors hover:bg-ink/8 hover:text-ink focus-visible:outline-2 focus-visible:outline-sail"
          />
        }
      >
        {trigger}
        <ChevronDown className="size-3" aria-hidden="true" />
      </PopoverTrigger>
      <PopoverContent finalFocus={() => editor.view.dom} align="start" side="top" className={cx("gap-0 rounded-xl border-line/80 p-1.5 shadow-lg", wide ? "w-auto max-w-[calc(100vw-1rem)]" : "max-h-80 w-auto min-w-36 overflow-y-auto")}>
        {children(() => change(false))}
      </PopoverContent>
    </Popover>
  );
}

function Choice({ on, onClick, children }: { on: boolean; onClick: () => void; children: ReactNode }) {
  return (
    <button type="button" aria-pressed={on} onClick={onClick} className={cx("rounded-lg px-2.5 py-1.5 text-left text-sm text-ink transition-colors hover:bg-surface-muted", on && "bg-surface-muted font-medium")}>
      {children}
    </button>
  );
}

function Swatches({ title, none, current, onPick }: { title: string; none: string; current: string; onPick: (color: string) => void }) {
  return (
    <div role="group" aria-label={title}>
      <p className="mb-1.5 text-xs font-medium text-text2">{title}</p>
      {COLORS.map((row) => (
        <div key={row[0]} className="flex">
          {row.map((c) => (
            <button
              key={c}
              type="button"
              aria-label={c}
              title={c}
              aria-pressed={hex(current) === c}
              onClick={() => onPick(c)}
              className="size-5 border border-surface hover:border-ink aria-pressed:border-2 aria-pressed:border-sail"
              style={{ backgroundColor: c }}
            />
          ))}
        </div>
      ))}
      <button type="button" className="mt-1.5 rounded-md px-1.5 py-1 text-xs text-ink hover:bg-surface-muted" onClick={() => onPick("")}>
        {none}
      </button>
    </div>
  );
}

/** Adds, changes or removes a link. */
export function LinkButton({ editor, className, onMenu }: { editor: Editor; className?: string; onMenu?: (open: boolean) => void }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [text, setText] = useState("");
  const [url, setUrl] = useState("");
  const active = useEditorState({ editor, selector: ({ editor: e }) => e.isActive("link") });
  const change = (next: boolean) => {
    if (next) {
      if (editor.isActive("link")) editor.commands.extendMarkRange("link");
      const { from, to } = editor.state.selection;
      setText(editor.state.doc.textBetween(from, to, " "));
      setUrl((editor.getAttributes("link").href as string | undefined) ?? "");
    }
    setOpen(next);
    onMenu?.(next);
  };
  // As in Gmail: an email address becomes a mailto link, the rest a web address.
  const href = (() => {
    const v = url.trim();
    if (!v) return "";
    if (/^(https?|mailto|tel):/i.test(v)) return v;
    if (/^[\w-]+:/.test(v) && !/^[\w.-]+:\d/.test(v)) return "";
    return /^[^\s@/]+@[^\s@/]+$/.test(v) ? `mailto:${v}` : `https://${v}`;
  })();
  const apply = () => {
    if (!href) return;
    const { from, to } = editor.state.selection;
    const mark = { type: "link", attrs: { href } };
    const had = editor.state.doc.textBetween(from, to, " ");
    const chain = editor.chain().focus();
    // Text left as it was keeps its formatting.
    if (had && text === had) chain.setLink({ href }).run();
    else chain.insertContent({ type: "text", text: text.trim() || url.trim(), marks: [mark] }).run();
    change(false);
  };
  const keys = (e: React.KeyboardEvent) => {
    if (e.key === "Enter") {
      e.preventDefault();
      e.stopPropagation();
      apply();
    }
  };
  return (
    <Popover open={open} onOpenChange={change}>
      <PopoverTrigger render={<button type="button" aria-label={t("mail.format.link")} title={t("mail.format.link")} aria-pressed={active} className={className} />}>
        <Link2 className="size-4" aria-hidden="true" />
      </PopoverTrigger>
      <PopoverContent finalFocus={() => editor.view.dom} align="start" side="top" className="w-80 max-w-[calc(100vw-1rem)] rounded-xl border-line/80 p-3 shadow-lg" onKeyDown={keys}>
        <label className="flex flex-col gap-1 text-xs font-medium text-text2">
          {t("mail.format.linkText")}
          <input className={cx("h-9 w-full border", inputClass)} value={text} onChange={(e) => setText(e.target.value)} />
        </label>
        <label className="flex flex-col gap-1 text-xs font-medium text-text2">
          {t("mail.format.linkUrl")}
          <input className={cx("h-9 w-full border", inputClass)} value={url} onChange={(e) => setUrl(e.target.value)} inputMode="url" placeholder="https://" />
        </label>
        <div className="flex justify-end gap-2">
          {active && (
            <Button
              size="sm"
              variant="secondary"
              onClick={() => {
                editor.chain().focus().extendMarkRange("link").unsetLink().run();
                change(false);
              }}
            >
              <Unlink className="size-3.5" aria-hidden="true" />
              {t("mail.format.unlink")}
            </Button>
          )}
          <Button size="sm" disabled={!href} onClick={apply}>
            {t("mail.format.apply")}
          </Button>
        </div>
      </PopoverContent>
    </Popover>
  );
}

/** What can be done with the image that is selected. */
export function ImageBar({ editor, onAttach }: { editor: Editor; onAttach: (cid: string) => void }) {
  const { t } = useTranslation();
  const image = useEditorState({ editor, selector: ({ editor: e }) => (e.isActive("image") ? (e.getAttributes("image") as { cid: string; width: number | null }) : null) });
  if (!image) return null;
  const natural = () => {
    const el = editor.view.nodeDOM(editor.state.selection.from);
    return el instanceof HTMLImageElement ? el.naturalWidth : 0;
  };
  const resize = (width: number) => editor.chain().focus().updateAttributes("image", { width: width || null }).run();
  const item = "rounded-md px-2 py-1 text-xs font-medium text-ink transition-colors hover:bg-ink/8";
  return (
    <div role="toolbar" aria-label={t("mail.format.image")} className="flex flex-wrap items-center gap-1 rounded-xl bg-surface-muted px-1.5 py-1" onMouseDown={(e) => e.preventDefault()}>
      <ImageUp className="mx-1 size-4 text-text2" aria-hidden="true" />
      <button type="button" className={item} onClick={() => resize(Math.min(natural() || 200, 200))}>
        {t("mail.format.imageSmall")}
      </button>
      <button type="button" className={item} onClick={() => resize(Math.min(natural() || 640, 640))}>
        {t("mail.format.imageFit")}
      </button>
      <button type="button" className={item} onClick={() => resize(natural())}>
        {t("mail.format.imageOriginal")}
      </button>
      <button type="button" className={cx(item, "flex items-center gap-1")} onClick={() => onAttach(image.cid)}>
        <Paperclip className="size-3.5" aria-hidden="true" />
        {t("mail.format.imageAttach")}
      </button>
      <button type="button" className={cx(item, "flex items-center gap-1")} onClick={() => editor.chain().focus().deleteSelection().run()}>
        <Trash2 className="size-3.5" aria-hidden="true" />
        {t("mail.format.imageRemove")}
      </button>
    </div>
  );
}
