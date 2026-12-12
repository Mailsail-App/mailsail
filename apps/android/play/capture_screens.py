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
        for t, x, y in nodes():
            if (t == text if exact else text in t):
                return x, y
        time.sleep(1)
    raise SystemExit(f"not found on screen: {text}")


def tap(x, y, wait=2.0):
    sh(f"input tap {x} {y}")
    time.sleep(wait)


def typ(text):
    sh("input text " + text.replace(" ", "%s").replace("@", "\\@"))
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


def capture(lang, out):
    os.makedirs(out, exist_ok=True)
    sh(f"cmd locale set-app-locales {PKG} --locales {LOCALES[lang]}")
    sh(f"am force-stop {PKG}")
    sh(f"monkey -p {PKG} -c android.intent.category.LAUNCHER 1"); time.sleep(5)
    find("Harbour walk on Saturday?", tries=20)
    shot(f"{out}/01-inbox.png")
    tap(*find("Lee Wong"), wait=3)          # already read, so the inbox stays the same
    shot(f"{out}/02-message.png")
    sh("input keyevent 4"); time.sleep(2)
    tap(116, 150)                          # the drawer button, left of the search field
    shot(f"{out}/03-mailboxes.png")
    tap(900, 1200)                         # close it
    tap(865, 2220, wait=3)                 # the compose button
    tap(574, 451, wait=0.5); typ("ana@northquay.co")
    tap(540, 601, wait=0.5); typ("Re: Harbour walk on Saturday?")
    tap(540, 1000, wait=0.5); typ("Ten at the ferry terminal works. I will bring the scones!")
    sh("input keyevent 4"); time.sleep(1)  # hide the keyboard
    shot(f"{out}/04-compose.png")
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
