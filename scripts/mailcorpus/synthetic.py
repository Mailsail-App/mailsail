#!/usr/bin/env python3
"""Writes the synthetic part of the MIME parsing corpus.

The open-source corpora are light on non-Latin scripts, so this script
builds messages the way common clients encode them: legacy charsets
(GBK, Big5, Shift_JIS, ISO-2022-JP, EUC-KR, KOI8-R, Windows-125x, …),
encoded words split mid-character, raw 8-bit headers, nested and related
multiparts, RFC 2231 filenames. The expected subject and body of each message
are known by construction and written to manifest.json.

Deterministic: re-running produces identical files.

    python3 scripts/mailcorpus/synthetic.py internal/mail/mime/testdata/corpus/synthetic
"""
import base64
import json
import os
import quopri
import sys

OUT = sys.argv[1]
os.makedirs(OUT, exist_ok=True)
manifest = {}

DATE = "Thu, 10 Dec 2026 09:30:00 +0800"
PNG = base64.b64decode(
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
)


def b64(data: bytes) -> str:
    s = base64.b64encode(data).decode()
    return "\n".join(s[i : i + 76] for i in range(0, len(s), 76))


def qp(data: bytes) -> str:
    return quopri.encodestring(data).decode("ascii")


# Python codec name → the label mail clients put in headers.
LABELS = {
    "euc_jp": "EUC-JP", "euc_kr": "EUC-KR", "koi8_r": "KOI8-R", "cp1251": "windows-1251",
    "iso8859_7": "ISO-8859-7", "cp1255": "windows-1255", "cp1256": "windows-1256",
    "iso8859_9": "ISO-8859-9", "latin_1": "ISO-8859-1", "cp1252": "windows-1252",
    "iso8859_2": "ISO-8859-2", "tis_620": "TIS-620", "iso2022_jp": "ISO-2022-JP",
    "shift_jis": "Shift_JIS", "gb18030": "GB18030",
}


def label(codec: str) -> str:
    return LABELS.get(codec, codec)


def enc_word(text: str, charset: str, mode: str = "B") -> str:
    data = text.encode(charset)
    if mode == "B":
        return f"=?{label(charset)}?B?{base64.b64encode(data).decode()}?="
    q = "".join(chr(b) if (0x30 <= b <= 0x39 or 0x41 <= b <= 0x5A or 0x61 <= b <= 0x7A) else "_" if b == 0x20 else f"={b:02X}" for b in data)
    return f"=?{label(charset)}?Q?{q}?="


def header_block(subject_hdr: str, from_hdr: str, extra: str = "") -> str:
    lines = [
        f"From: {from_hdr}",
        "To: team@example.com",
        f"Subject: {subject_hdr}",
        f"Date: {DATE}",
        f"Message-ID: <synthetic-{len(manifest) + 1}@example.com>",
        "MIME-Version: 1.0",
    ]
    if extra:
        lines.append(extra.rstrip("\n"))
    return "\n".join(lines) + "\n"


def write(name: str, raw: bytes, subject: str, body: str, kind: str = "plain"):
    path = os.path.join(OUT, name)
    with open(path, "wb") as f:
        f.write(raw.replace(b"\n", b"\r\n"))
    manifest[name] = {"subject": subject, "body": body, "body_kind": kind}


def single(name, subject, body, charset, cte="base64", subj_mode="B", from_name=None, raw_subject=False):
    if raw_subject:
        subject_hdr = None
    else:
        subject_hdr = enc_word(subject, charset, subj_mode)
    from_hdr = "sender@example.com"
    if from_name:
        from_hdr = f"{enc_word(from_name, charset)} <sender@example.com>"
    data = body.encode(charset)
    encoded = b64(data) if cte == "base64" else qp(data) if cte == "quoted-printable" else None
    head = header_block(subject_hdr or "@@SUBJECT@@", from_hdr,
                        f"Content-Type: text/plain; charset={label(charset)}\nContent-Transfer-Encoding: {cte}")
    raw = head.encode("ascii") + b"\n"
    if raw_subject:
        raw = raw.replace(b"@@SUBJECT@@", subject.encode(charset))
    raw += encoded.encode("ascii") if encoded is not None else data
    raw += b"\n"
    write(name, raw, subject, body)


LANGS = [
    ("zh-gbk", "季度报告：请在周五前确认预算", "各位同事：\n附件是第三季度的财务报告，请在周五前确认预算。\n谢谢！", "gbk"),
    ("zh-gb2312", "会议纪要（十二月）", "本次会议讨论了产品路线图和招聘计划。", "gb2312"),
    ("zh-gb18030", "测试 GB18030 字符：𠀀𠀁", "包含扩展区汉字：𠀀𠀁，以及常用字：你好。", "gb18030"),
    ("zh-big5", "繁體中文郵件測試", "您好，這是一封以 Big5 編碼的郵件。", "big5"),
    ("ja-sjis", "お見積りのご依頼", "お世話になっております。\nお見積りをお願いいたします。", "shift_jis"),
    ("ja-eucjp", "日本語のテストメール", "これは EUC-JP でエンコードされたメールです。", "euc_jp"),
    ("ko-euckr", "회의 일정 안내", "다음 주 월요일 오전 10시에 회의가 있습니다.", "euc_kr"),
    ("ru-koi8r", "Отчёт за квартал", "Добрый день!\nВо вложении отчёт за третий квартал.", "koi8_r"),
    ("ru-cp1251", "Приглашение на встречу", "Приглашаем вас на встречу в пятницу.", "cp1251"),
    ("uk-utf8", "Привіт із Києва", "Це тестовий лист українською мовою: ґ, є, і, ї.", "utf-8"),
    ("el-iso88597", "Συνάντηση την Τρίτη", "Καλημέρα, η συνάντηση θα γίνει την Τρίτη.", "iso8859_7"),
    ("he-cp1255", "פגישה ביום שלישי", "שלום, הפגישה תתקיים ביום שלישי.", "cp1255"),
    ("ar-cp1256", "اجتماع يوم الثلاثاء", "مرحبا، سيعقد الاجتماع يوم الثلاثاء.", "cp1256"),
    ("tr-iso88599", "Toplantı Çarşamba günü", "Merhaba, toplantı Çarşamba günü saat 10:00'da.", "iso8859_9"),
    ("de-latin1", "Grüße aus München", "Schöne Grüße aus München - bis bald!", "latin_1"),
    ("fr-cp1252", "Réunion de l’équipe", "Bonjour, la réunion aura lieu à 14 h « sans faute ».", "cp1252"),
    ("pl-iso88592", "Zażółć gęślą jaźń", "Dzień dobry, spotkanie odbędzie się w środę.", "iso8859_2"),
    ("th-tis620", "การประชุมวันพุธ", "สวัสดีครับ การประชุมจะจัดขึ้นในวันพุธ", "tis_620"),
    ("vi-utf8", "Cuộc họp vào thứ Tư", "Xin chào, cuộc họp sẽ diễn ra vào thứ Tư.", "utf-8"),
    ("hi-utf8", "बुधवार को बैठक", "नमस्ते, बैठक बुधवार को होगी।", "utf-8"),
    ("emoji-utf8", "Launch day 🚀🎉", "We shipped it! 🚢 Thanks everyone 🙏", "utf-8"),
]

for slug, subject, body, cs in LANGS:
    single(f"{slug}-b64.eml", subject, body, cs, "base64", "B", from_name=subject[:4])
    single(f"{slug}-qp.eml", subject, body, cs, "quoted-printable", "Q")

# ISO-2022-JP is 7-bit and usually sent without transfer encoding.
single("ja-iso2022jp-7bit.eml", "打ち合わせの件", "明日の打ち合わせは15時からでお願いします。", "iso2022_jp", "7bit", "B")

# Raw 8-bit headers in the body's charset, as many Chinese and Russian
# clients and spam tools still send them.
single("zh-gbk-raw8bit-subject.eml", "促销活动通知：全场五折", "本周末全场商品五折优惠，欢迎选购。", "gbk", "8bit", raw_subject=True)
single("ru-koi8r-raw8bit-subject.eml", "Срочно: обновление системы", "Обновление системы запланировано на ночь.", "koi8_r", "8bit", raw_subject=True)

# An encoded word split in the middle of a multi-byte UTF-8 character
# (seen from several webmail clients when folding long subjects).
subj = "长主题测试：这是一个非常长的中文主题用于测试折行"
data = subj.encode("utf-8")
cut = 10  # splits a 3-byte character
words = [f"=?UTF-8?B?{base64.b64encode(data[:cut]).decode()}?=",
         f"=?UTF-8?B?{base64.b64encode(data[cut:]).decode()}?="]
raw = header_block("\n ".join(words), "sender@example.com",
                   "Content-Type: text/plain; charset=utf-8\nContent-Transfer-Encoding: 8bit").encode() + b"\n" + "正文。\n".encode()
write("zh-utf8-split-encoded-word.eml", raw, subj, "正文。")

# multipart/alternative with plain and HTML (GBK).
subject, text = "新品发布会邀请", "诚邀您参加我们的新品发布会。\n时间：12月20日"
html = "<html><body><p>诚邀您参加我们的<b>新品发布会</b>。</p><p>时间：12月20日</p></body></html>"
raw = header_block(enc_word(subject, "gbk"), "events@example.com",
                   'Content-Type: multipart/alternative; boundary="ALT"').encode() + (
    "\n--ALT\nContent-Type: text/plain; charset=gbk\nContent-Transfer-Encoding: base64\n\n"
    + b64(text.encode("gbk"))
    + "\n--ALT\nContent-Type: text/html; charset=gbk\nContent-Transfer-Encoding: base64\n\n"
    + b64(html.encode("gbk"))
    + "\n--ALT--\n"
).encode()
write("zh-gbk-alternative.eml", raw, subject, text)

# HTML only (Outlook-style, Windows-1251, quoted-printable).
subject = "Счёт на оплату"
html = "<html><head><style>p{color:red}</style></head><body><p>Добрый день!</p><p>Счёт во вложении.</p></body></html>"
raw = header_block(enc_word(subject, "windows-1251"), "billing@example.com",
                   "Content-Type: text/html; charset=windows-1251\nContent-Transfer-Encoding: quoted-printable").encode() + b"\n" + qp(html.encode("cp1251")).encode() + b"\n"
write("ru-cp1251-html-only.eml", raw, subject, html, "html")

# multipart/mixed › multipart/related › alternative + inline image, plus an
# attachment with an RFC 2231 encoded non-ASCII filename (Apple Mail style).
subject = "設計稿第二版"
text = "附上第二版設計稿，請查收。"
html = '<html><body><p>附上第二版設計稿，請查收。</p><img src="cid:logo@example.com"></body></html>'
raw = header_block(enc_word(subject, "utf-8"), "designer@example.com",
                   'Content-Type: multipart/mixed; boundary="MIX"').encode() + (
    "\n--MIX\nContent-Type: multipart/related; boundary=\"REL\"\n\n"
    "--REL\nContent-Type: multipart/alternative; boundary=\"ALT\"\n\n"
    "--ALT\nContent-Type: text/plain; charset=utf-8\nContent-Transfer-Encoding: base64\n\n" + b64(text.encode()) + "\n"
    "--ALT\nContent-Type: text/html; charset=utf-8\nContent-Transfer-Encoding: base64\n\n" + b64(html.encode()) + "\n"
    "--ALT--\n"
    "--REL\nContent-Type: image/png\nContent-ID: <logo@example.com>\nContent-Disposition: inline; filename=logo.png\nContent-Transfer-Encoding: base64\n\n" + b64(PNG) + "\n"
    "--REL--\n"
    "--MIX\nContent-Type: application/pdf; name=\"draft.pdf\"\n"
    "Content-Disposition: attachment; filename*=utf-8''%E8%A8%AD%E8%A8%88%E7%A8%BF.pdf\n"
    "Content-Transfer-Encoding: base64\n\n" + b64(b"%PDF-1.4\n%\xe2\xe3\xcf\xd3\n") + "\n"
    "--MIX--\n"
).encode()
write("zh-tw-related-attachment.eml", raw, subject, text)

# A forwarded message (message/rfc822) inside multipart/mixed, Japanese.
inner = header_block(enc_word("元のメール", "iso-2022-jp"), "original@example.com",
                     "Content-Type: text/plain; charset=iso-2022-jp\nContent-Transfer-Encoding: 7bit").encode() + b"\n" + "元の本文です。\n".encode("iso2022_jp")
subject, text = "転送: 元のメール", "以下のメールを転送します。"
raw = header_block(enc_word(subject, "iso-2022-jp"), "fwd@example.com",
                   'Content-Type: multipart/mixed; boundary="FWD"').encode() + (
    b"\n--FWD\nContent-Type: text/plain; charset=iso-2022-jp\nContent-Transfer-Encoding: 7bit\n\n" + text.encode("iso2022_jp")
    + b"\n--FWD\nContent-Type: message/rfc822\nContent-Disposition: attachment\n\n" + inner + b"\n--FWD--\n")
write("ja-forwarded-rfc822.eml", raw, subject, text)

# Korean with an EUC-KR display name and a ks_c_5601-1987 label (Outlook).
subject, body = "견적서 송부", "요청하신 견적서를 첨부합니다."
raw = header_block(enc_word(subject, "euc-kr").replace("euc-kr", "ks_c_5601-1987"),
                   f"{enc_word('홍길동', 'euc-kr').replace('euc-kr', 'ks_c_5601-1987')} <hong@example.com>",
                   "Content-Type: text/plain; charset=ks_c_5601-1987\nContent-Transfer-Encoding: base64").encode() + b"\n" + b64(body.encode("euc_kr")).encode() + b"\n"
write("ko-ks_c_5601-outlook.eml", raw, subject, body)

# Body declares a wrong charset label with UTF-8 content (common mistake).
subject, body = "Ünïcödé body, wrong label", "Grüße – naïve café ✓"
raw = header_block(enc_word(subject, "utf-8"), "sender@example.com",
                   "Content-Type: text/plain; charset=us-ascii\nContent-Transfer-Encoding: 8bit").encode() + b"\n" + body.encode() + b"\n"
write("utf8-labelled-ascii.eml", raw, subject, body)

# Deeply nested multipart (25 levels) — must not blow the stack.
subject, body = "Deep nesting", "bottom"
inner = f"Content-Type: text/plain\n\n{body}\n"
for i in range(25):
    inner = f'Content-Type: multipart/mixed; boundary="B{i}"\n\n--B{i}\n{inner}--B{i}--\n'
raw = header_block(subject, "sender@example.com").encode() + inner.encode()
write("deep-nesting.eml", raw, subject, None)

with open(os.path.join(OUT, "manifest.json"), "w", encoding="utf-8") as f:
    json.dump(manifest, f, ensure_ascii=False, indent=1, sort_keys=True)
print(f"{len(manifest)} synthetic messages")
