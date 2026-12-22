// @vitest-environment jsdom
import { Editor } from "@tiptap/core";
import { describe, expect, it } from "vitest";

import { dropImages, editorHtml, htmlText, textToHtml, unwrapQuote } from "./compose-html";
import { contentHtml, extensions } from "./editor-schema";

const file = { cid: "p@web", blobId: "b", name: "p.png", type: "image/png", size: 1 };
const open = (html: string) => new Editor({ extensions, content: editorHtml(html, "acct", [file]), injectCSS: false });
const again = (html: string) => contentHtml(open(html));

describe("the editor", () => {
  it("gives back what it was given", () => {
    for (const html of [
      '<div dir="auto">a</div><div dir="auto"><br></div><div dir="auto">b&nbsp; c&nbsp;</div>',
      '<div dir="auto"><strong>b</strong><em>i</em><u>u</u><s>s</s></div>',
      '<div dir="auto"><span style="color: rgb(255, 0, 0); background-color: rgb(255, 255, 0); font-family: georgia, serif; font-size: large;">x</span></div>',
      '<ol><li><div dir="auto">one</div><ul><li><div dir="auto">two</div></li></ul></li></ol>',
      '<div dir="auto"><a href="https://x.org">x</a></div>',
      '<div dir="auto"><img style="max-width: 100%; height: auto;" src="cid:p@web" alt="p.png" width="320"></div>',
      '<div class="gmail_signature"><div dir="auto">--&nbsp;</div><div dir="auto">Me</div></div>',
    ]) {
      expect(again(html)).toBe(html);
    }
    expect(again('<div dir="auto" style="text-align: center; margin-left: 80px;">x</div>')).toMatch(/margin-left: ?80px/);
  });

  it("takes in what other programs write", () => {
    expect(again('<font color="#ff0000" size="5">x</font>')).toMatch(/color: rgb\(255, 0, 0\); font-size: x-large/);
    expect(again("<h1>T</h1><p>a</p>")).toBe('<div dir="auto"><span style="font-size: xx-large;"><strong>T</strong></span></div><div dir="auto">a</div>');
    expect(again('<b style="font-weight:normal"><p>doc</p></b>')).toBe('<div dir="auto">doc</div>');
    expect(again('<span style="font-weight:700;text-decoration:underline">x</span>')).toMatch(/<(strong|u)><(strong|u)>x/);
    expect(again('<p>a<img src="https://x.org/t.gif"><script>x()</script></p>')).toBe('<div dir="auto">a</div>');
  });

  it("formats, clears, indents and puts a template at the cursor", () => {
    const e = open('<div>Hi</div><div class="gmail_signature"><div>Me</div></div>');
    e.chain().setTextSelection({ from: 1, to: 3 }).toggleBold().setFontSize("large").changeIndent(1).run();
    expect(contentHtml(e)).toMatch(/margin-left: ?40px.*font-size: large.*<strong>Hi/);
    e.chain().unsetAllMarks().resetAttributes("paragraph", "indent").run();
    expect(contentHtml(e)).toContain('<div dir="auto">Hi</div>');
    e.chain().setTextSelection(3).insertContent(textToHtml(", there.\nBye")).run();
    expect(htmlText(contentHtml(e))).toMatch(/^Hi\n?, there\.\nBye\nMe$/);
  });
});

describe("plain text", () => {
  it("says what the HTML says", () => {
    expect(htmlText('<div>a</div><ol><li><div>one</div><ul><li>in</li></ul></li><li>two</li></ol><blockquote><div>q</div><blockquote>r</blockquote></blockquote><div>see <a href="https://x.org/">here</a> <a href="https://x.org">x.org</a></div><img alt="p.png">')).toBe(
      "a\n1. one\n   - in\n2. two\n> q\n>> r\nsee here <https://x.org/> x.org\n[p.png]",
    );
    expect(htmlText("<style>p{}</style><p>a\n  b</p><p>c</p><table><tr><td>1</td><td>2</td></tr></table>")).toBe("a b\n\nc\n\n1 2");
  });

  it("goes to HTML and back", () => {
    const text = "Hi  there\n\n  <b> & https://x.org/a?b=1&c=2.\n-- \nMe";
    expect(htmlText(textToHtml(text))).toBe(text);
    expect(textToHtml("https://x.org.")).toBe('<div dir="auto"><a href="https://x.org">https://x.org</a>.</div>');
  });
});

it("drops named images and opens a quote for editing", () => {
  expect(dropImages('<div>a<img src="cid:P@web"></div>', [file])).toBe("<div>a</div>");
  expect(unwrapQuote({ html: '<div class="gmail_quote"><div>Ana wrote:</div></div>', text: "" })).toBe('<div dir="auto"><br></div><div>Ana wrote:</div>');
});
