# M6 verification

Every item on M6's acceptance list has an automated test. The server and
relay tests run in CI; the app tests run on a simulator or emulator
against a seeded server (Docker); what only real devices and the stores
can show is in the checklist below.

```sh
make test-integration                 # Go: mobile API, pairing, push, relay, deletion, isolation (needs Docker)
go test ./pushrelay/...               # the relay against fake APNs and FCM
pnpm --dir web e2e                    # Playwright: devices and QR pairing in the web app
apps/scripts/with-test-server.sh swift test --package-path apps/MailsailKit   # the Apple apps' core
apps/ios/scripts/test.sh              # iOS UI tests on a simulator
apps/android/scripts/test.sh          # Android unit tests, then core and UI tests on an emulator
```

The seeded server (`TestE2EServer`) has `lee@northquay.co` with 100,000
messages in the inbox. The Android emulator reaches it at `localhost`
through `adb reverse`.

| Acceptance criterion | Test |
| --- | --- |
| Apps use only JMAP and `/api/mobile/*`; connect to any instance by address | `TestMobileSignIn` (server info, device keys used on JMAP), MailsailKit `ServerTests.signInWrongPasswordAndInfo`, Android `SyncTest`; address parsing: MailsailKit `ServerAddressTests`, Android `AddressTest` |
| Sign in by password + TOTP, or by QR code | `TestMobileSignIn`, `TestMobileSignInWithTOTP`, `web/e2e/devices.spec.ts`; in the apps: iOS `testPairingLink`, Android `PairingTest` |
| Last 30 days readable offline; mail written offline is queued and sent when the network returns, never twice | MailsailKit `ServerTests.offlineBodiesAndChanges` and `outboxSendsWhenBackOnline`, Android `SyncTest.outboxAndRevocation`; in the apps: iOS `testSendSettingsAndSignOut`, Android `AppUiTest.sendSettingsAndSignOut` |
| First sync of a 10k-message mailbox shows the first 50 within 3 s, the rest incrementally | 100,000 messages: MailsailKit `ServerTests.firstFiftyOfALargeMailboxQuickly` (0.26 s), Android `SyncTest.firstSyncOfAHugeMailbox` (0.3 s); on screen after signing in: iOS `testLargeMailboxShowsQuickly` (1.7 s), Android `AppUiTest.largeMailboxShowsQuickly` (1.5–2.3 s) |
| New-mail notification within 10 s (p95); the preview is encrypted to the device's key | `TestMobilePush` (p95 over 20 messages, payload opened with the device's key), `TestJMAPPushLatency`; the apps open what the Go code seals: MailsailKit `PushCryptoTests` (`notificationContent`), Android `PushCryptoTest` |
| A self-hosted instance with no Apple/Google keys pushes through the official relay | `TestMobilePushThroughOfficialRelay` (the real relay with a fake APNs), `TestRelayAPNs`, `TestRelayFCM`, `TestRelayRegistration` |
| Revoking a device on the web: next request 401, the app wipes its data, its push registration is deleted | `TestMobileSignIn`, `web/e2e/devices.spec.ts`; in the apps: iOS `testSignedOutFromTheWeb`, MailsailKit `ServerTests.revokedDeviceWipesItself`, Android `AppUiTest.signedOutFromTheWeb` and `SyncTest.outboxAndRevocation` |
| Local cache encrypted; Face ID lock on iOS | Android `SyncTest.cacheIsEncrypted` (no SQLite header, wrong key fails); MailsailKit `StoreTests.encryptedAtRest` (the same); lock: MailsailKit `AppLockTests`, toggle reached in both UI suites |
| Store requirements: privacy manifest, in-app account deletion | `apps/ios/Mailsail/PrivacyInfo.xcprivacy` and the extension's; `TestMobileDeleteAccount` (last owner refused); deletion entry and wrong-password refusal in iOS `testSendSettingsAndSignOut` and Android `AppUiTest.sendSettingsAndSignOut` |
| Tenant isolation of devices, pairing codes and push registrations | `TestTenantIsolationOnEveryEndpoint`, `TestRowLevelSecurityWithoutApplicationFiltering` |

The simulator does not run Notification Service Extensions for `simctl
push`, and an emulator without the official Firebase project gets no FCM
messages, so delivery to a real notification is in the checklist.

## On real devices and in the stores

Before a release, against a server reachable over HTTPS, with the
official relay:

**iPhone (release build from TestFlight)**

- [ ] Sign in by password with TOTP, and by scanning the web app's QR code.
- [ ] Send yourself mail from another account with the app in the
      background and the phone locked: the notification shows sender,
      subject and first line within 10 s; with previews set to "Never" in
      iOS settings, only "Mailsail".
- [ ] Tap the notification: the message opens.
- [ ] Airplane mode: recent mail and its bodies open; write a message; turn
      the network back on: it is sent once.
- [ ] Turn on Face ID in Settings; leave and reopen the app: it asks.
- [ ] Sign the phone out on the web: on its next request the app returns
      to sign-in with the erased-data message; the device is gone from the
      list and pushes stop.
- [ ] Delete a test account from the app.

**Android (release build from the Play internal track)**

- [ ] The same, with the screen-lock check in place of Face ID, and the
      lock screen showing only "New mail".
- [ ] After a reboot, with the app not opened, a push still arrives.

**Store review**

- [ ] App Store Connect: privacy nutrition labels match the privacy
      manifest (email address and user content, app functionality only,
      not linked to tracking); account deletion is reachable in the app;
      a review account on a demo server is provided.
- [ ] Play Console: Data safety form (the same data, encrypted in
      transit); account deletion in the app and the web link; target API
      level current.
