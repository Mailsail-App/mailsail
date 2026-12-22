import { DOMSerializer } from "@tiptap/pm/model";
import { Extension, getStyleProperty, mergeAttributes, Node, type Editor } from "@tiptap/core";
import { TextAlign } from "@tiptap/extension-text-align";
import { BackgroundColor, Color, FontFamily, FontSize, TextStyle } from "@tiptap/extension-text-style";
import StarterKit from "@tiptap/starter-kit";

import { finishHtml, SIGNATURE } from "./compose-html";

/** One line of text: a <div>, which mail apps show without space around it. */
const Line = Node.create({
  name: "paragraph",
  priority: 1000,
  group: "block",
  content: "inline*",
  parseHTML: () => [{ tag: "p" }, { tag: "div" }],
  renderHTML: ({ HTMLAttributes }) => ["div", mergeAttributes({ dir: "auto" }, HTMLAttributes), 0],
  addCommands() {
    return { setParagraph: () => ({ commands }) => commands.setNode(this.name) };
  },
});

const Signature = Node.create({
  name: "signature",
  group: "block",
  content: "block+",
  defining: true,
  parseHTML: () => [{ tag: `div.${SIGNATURE}`, priority: 60 }],
  renderHTML: () => ["div", { class: SIGNATURE }, 0],
});

/** An image among the text, named by its cid. */
const InlineImage = Node.create({
  name: "image",
  group: "inline",
  inline: true,
  draggable: true,
  addAttributes: () => ({
    src: { default: null },
    cid: { default: null, parseHTML: (el) => el.getAttribute("data-cid"), renderHTML: (a) => ({ "data-cid": a.cid as string }) },
    alt: { default: "" },
    width: { default: null, parseHTML: (el) => Number.parseInt(el.getAttribute("width") ?? "", 10) || null },
  }),
  parseHTML: () => [{ tag: "img[data-cid]" }],
  // The width attribute is for mail apps that ignore max-width.
  renderHTML: ({ HTMLAttributes }) => ["img", mergeAttributes({ style: "max-width:100%;height:auto" }, HTMLAttributes)],
});

const STEP = 40;
const MAX_INDENT = 8;

declare module "@tiptap/core" {
  interface Commands<ReturnType> {
    indent: { changeIndent: (by: 1 | -1) => ReturnType };
  }
}

/** Indent more or less: a list item a level, a line by a step. */
const Indent = Extension.create({
  name: "indent",
  addGlobalAttributes: () => [
    {
      types: ["paragraph"],
      attributes: {
        indent: {
          default: 0,
          parseHTML: (el) => {
            const px = /^([\d.]+)px$/.exec(getStyleProperty(el, "margin-left") ?? "");
            return px ? Math.min(MAX_INDENT, Math.round(Number(px[1]) / STEP)) : 0;
          },
          renderHTML: (a) => (a.indent ? { style: `margin-left:${(a.indent as number) * STEP}px` } : {}),
        },
      },
    },
  ],
  addCommands: () => ({
    changeIndent:
      (by) =>
      ({ editor, commands, tr, state, dispatch }) => {
        if (editor.isActive("listItem")) return by > 0 ? commands.sinkListItem("listItem") : commands.liftListItem("listItem");
        let changed = false;
        state.doc.nodesBetween(state.selection.from, state.selection.to, (node, pos) => {
          if (node.type.name !== "paragraph") return true;
          const next = Math.max(0, Math.min(MAX_INDENT, (node.attrs.indent as number) + by));
          if (next !== node.attrs.indent) {
            changed = true;
            if (dispatch) tr.setNodeAttribute(pos, "indent", next);
          }
          return false;
        });
        return changed;
      },
  }),
  addKeyboardShortcuts() {
    return {
      "Mod-]": () => this.editor.commands.changeIndent(1) || true,
      "Mod-[": () => this.editor.commands.changeIndent(-1) || true,
    };
  },
});

const BAR = "margin:0 0 0 .8ex;border-left:1px solid #ccc;padding-left:1ex";

export const extensions = [
  StarterKit.configure({
    paragraph: false,
    heading: false,
    code: false,
    codeBlock: false,
    trailingNode: false,
    hardBreak: false,
    blockquote: { HTMLAttributes: { style: BAR } },
    link: { openOnClick: false, autolink: true, linkOnPaste: true, defaultProtocol: "https", HTMLAttributes: { target: null, rel: null, class: null } },
  }),
  // Shift+Enter only: Ctrl+Enter sends.
  Node.create({
    name: "hardBreak",
    group: "inline",
    inline: true,
    selectable: false,
    linebreakReplacement: true,
    parseHTML: () => [{ tag: "br" }],
    renderHTML: () => ["br"],
    addKeyboardShortcuts() {
      return { "Shift-Enter": () => this.editor.commands.first(({ commands }) => [() => commands.exitCode(), () => commands.insertContent({ type: "hardBreak" })]) };
    },
  }),
  Line,
  Signature,
  InlineImage,
  Indent,
  TextStyle,
  Color,
  BackgroundColor,
  FontFamily,
  FontSize,
  TextAlign.configure({ types: ["paragraph"] }),
];

/** Only these turn typed marks into formatting ("1. ", "- "), as Gmail does. */
export const inputRules = ["bulletList", "orderedList"];
export const pasteRules = ["link"];

/** The content as it is sent. */
export function contentHtml(editor: Editor): string {
  const doc = document.implementation.createHTMLDocument("");
  doc.body.append(DOMSerializer.fromSchema(editor.schema).serializeFragment(editor.state.doc.content, { document: doc }));
  return finishHtml(doc.body);
}
