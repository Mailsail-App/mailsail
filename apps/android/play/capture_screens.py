#!/usr/bin/env python3
"""Drive the app on the emulator and take the store screens, for every listing language.

    MAILSAIL_E2E_DEMO=1 apps/scripts/with-test-server.sh \
        python3 apps/android/play/capture_screens.py apps/android/play/raw [lang ...]

Needs a running emulator with the debug build installed (./gradlew :app:installDebug).
The test server's demo inbox (MAILSAIL_E2E_DEMO) is made-up mail for harriet@northquay.co.
Writes <raw-dir>/<lang>/01-inbox.png ... ; then run play/make_screenshots.py <raw-dir>.
"""
import os, re, subprocess, sys, time, urllib.parse

ADB = os.path.expanduser("~/Library/Android/sdk/platform-tools/adb")
PKG = "app.mailsail.android"
SERVER = os.environ.get("MAILSAIL_TEST_SERVER", "http://localhost:8765")
# Play listing language -> app locale.
LOCALES = {"en-US": "en-US", "zh-CN": "zh-CN", "zh-TW": "zh-TW", "ja-JP": "ja-JP", "ko-KR": "ko-KR",
           "de-DE": "de-DE", "es-ES": "es-ES", "fr-FR": "fr-FR", "it-IT": "it-IT", "pt-BR": "pt-BR",
           "ru-RU": "ru-RU", "tr-TR": "tr-TR"}


def adb(*a, out=False):
    r = subprocess.run([ADB, *a], capture_output=True)
    return r.stdout if out else None


def sh(cmd):
    adb("shell", cmd)


def nodes():
    adb("shell", "uiautomator dump /sdcard/ui.xml")
    xml = adb("exec-out", "cat /sdcard/ui.xml", out=True).decode("utf-8", "replace")
    res = []
    for m in re.finditer(r'<node [^>]*>', xml):
        n = m.group(0)
        b = re.search(r'bounds="\[(\d+),(\d+)\]\[(\d+),(\d+)\]"', n)
        if not b:
            continue
        x1, y1, x2, y2 = map(int, b.groups())
        for attr in ("text", "content-desc", "resource-id"):
            v = re.search(fr'{attr}="([^"]*)"', n)
            if v and v.group(1):
                res.append((v.group(1).replace("&amp;", "&"), (x1 + x2) // 2, (y1 + y2) // 2))
    return res


def find(text, exact=True, tries=10):
    for _ in range(tries):
        here = nodes()
        if any(t == "android:id/aerr_close" for t, _, _ in here):  # a slow emulator's "isn't responding"
            ours = any("Mailsail" in t for t, _, _ in here)
            tap(*[(x, y) for t, x, y in here if t == ("android:id/aerr_wait" if ours else "android:id/aerr_close")][0])
            continue
        for t, x, y in here:
            if (t == text if exact else text in t):
                return x, y
        time.sleep(1)
    raise SystemExit(f"not found on screen: {text}")


def tap(x, y, wait=2.0):
    sh(f"input tap {x} {y}")
    time.sleep(wait)


GBOARD = "com.google.android.inputmethod.latin/com.android.inputmethod.latin.LatinIME"


def typ(text):
    # With the keyboard off, keys reach the field as typed: Gboard would turn
    # them into pinyin or kana in the Chinese and Japanese locales.
    sh(f"ime disable {GBOARD}")
    sh("input text " + text.replace(" ", "%s").replace("@", "\\@").replace("'", ""))
    sh(f"ime enable {GBOARD}"); sh(f"ime set {GBOARD}")
    time.sleep(0.5)


def status_bar():
    def b(args): sh(f"am broadcast -a com.android.systemui.demo -e command {args}")
    sh("settings put global sysui_demo_allowed 1")
    b("enter"); b("clock -e hhmm 0941"); b("battery -e level 100 -e plugged false")
    b("network -e wifi show -e level 4 -e fully true"); b("network -e mobile hide")
    b("notifications -e visible false")
    time.sleep(1)


def shot(path):
    status_bar()
    with open(path, "wb") as f:
        f.write(adb("exec-out", "screencap -p", out=True))


def sign_in():
    sh(f"pm clear {PKG}")
    sh(f"pm grant {PKG} android.permission.POST_NOTIFICATIONS")
    sh(f"cmd locale set-app-locales {PKG} --locales en-US")
    sh(f"monkey -p {PKG} -c android.intent.category.LAUNCHER 1"); time.sleep(4)
    # The QR link fills in the server and skips the server step; here we type it.
    tap(*find("Custom server"))
    tap(*find("Server address", exact=False)); typ(SERVER)
    tap(*find("Continue"), wait=3)
    tap(*find("Email")); typ("owner@northquay.co")
    tap(*find("Password")); typ("correct horse battery staple")
    sh("input keyevent 4"); time.sleep(1)  # hide the keyboard
    tap(*find("Sign in"), wait=8)
    find("Harbour walk on Saturday?", tries=30)


def front():
    """True when the app is the window in front (an emulator hang can push it back)."""
    return PKG in adb("shell", "dumpsys window | grep mCurrentFocus", out=True).decode()


def checked_shot(path, *expect):
    """Take the shot only when the app is in front and shows every expected text."""
    for _ in range(3):
        find(expect[0], exact=False)
        time.sleep(1.5)
        texts = [t for t, _, _ in nodes()]
        if front() and all(any(e in t for t in texts) for e in expect):
            shot(path)
            return
        time.sleep(2)
    raise SystemExit(f"{path}: the screen did not show {expect}")


def capture(lang, out):
    os.makedirs(out, exist_ok=True)
    sh(f"cmd locale set-app-locales {PKG} --locales {LOCALES[lang]}")
    sh(f"am force-stop {PKG}")
    sh(f"monkey -p {PKG} -c android.intent.category.LAUNCHER 1"); time.sleep(5)
    checked_shot(f"{out}/01-inbox.png", "Harbour walk on Saturday?", "Coastline Rail")
    tap(*find("Lee Wong"), wait=3)         # already read, so the inbox stays the same
    checked_shot(f"{out}/02-message.png", "Q4 budget: final numbers", "Final numbers are in")
    sh("input keyevent 4"); time.sleep(2)
    find("Harbour walk on Saturday?")
    tap(116, 150, wait=3)                  # the drawer button, left of the search field
    checked_shot(f"{out}/03-mailboxes.png", "Mailsail")
    tap(900, 1200)                         # close it
    find("Harbour walk on Saturday?")
    tap(865, 2220, wait=3)                 # the compose button
    find("owner@northquay.co")
    tap(574, 451, wait=0.5); typ("ana@northquay.co")
    tap(540, 601, wait=0.5); typ("Re: Harbour walk on Saturday?")
    tap(540, 1000, wait=0.5); typ("Ten at the ferry terminal works. I will bring the scones!")
    time.sleep(2)
    sh("input keyevent 4"); time.sleep(1)  # hide the keyboard
    checked_shot(f"{out}/04-compose.png", "owner@northquay.co", "scones!")
    sh(f"am force-stop {PKG}")
    print("done", lang)


def main():
    raw = sys.argv[1]
    langs = sys.argv[2:] or list(LOCALES)
    sh(f"am force-stop {PKG}")
    sign_in()
    for lang in langs:
        capture(lang, os.path.join(raw, lang))
    sh("am broadcast -a com.android.systemui.demo -e command exit")


if __name__ == "__main__":
    main()
