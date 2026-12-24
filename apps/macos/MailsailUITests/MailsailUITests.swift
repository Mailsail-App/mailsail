import XCTest

/// Drives the Mac app against a seeded server:
///   apps/macos/scripts/test.sh   (starts the server, then runs these)
@MainActor
final class MailsailUITests: XCTestCase {
    let server = ProcessInfo.processInfo.environment["MAILSAIL_TEST_SERVER"] ?? "http://localhost:8765"
    let password = "correct horse battery staple"
    var app: XCUIApplication!
    var deviceName = ""

    override func setUp() async throws {
        continueAfterFailure = false
        deviceName = "UI test \(UUID().uuidString.prefix(6))"
        app = XCUIApplication()
        // Every flag takes a value: a bare one would pair with the next flag
        // and leave a stray argument that AppKit opens as a file.
        app.launchArguments = ["-resetForUITests", "YES", "-ApplePersistenceIgnoreState", "YES", "-AppleLanguages", "(en)"]
        app.launchEnvironment["MAILSAIL_DEVICE_NAME"] = deviceName
        app.launch()
    }

    override func tearDown() async throws {
        app?.terminate()
    }

    /// An element by accessibility identifier, whatever its type.
    func el(_ id: String) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: id).firstMatch
    }

    func type(_ id: String, _ text: String, file: StaticString = #filePath, line: UInt = #line) {
        let field = el(id)
        XCTAssertTrue(field.waitForExistence(timeout: 10), "\(id) not found", file: file, line: line)
        field.click()
        field.typeText(text)
    }

    func signIn(_ email: String) {
        type("server", server)
        el("continue").click()
        type("email", email)
        type("password", password)
        el("signIn").click()
    }

    func row(_ text: String) -> XCUIElement {
        app.descendants(matching: .any).matching(NSPredicate(format: "identifier == 'message' AND label CONTAINS %@", text)).firstMatch
    }

    /// A button in a dialog, by identifier or title.
    func dialogButton(_ id: String, _ title: String) -> XCUIElement {
        app.buttons.matching(NSPredicate(format: "identifier == %@ OR title == %@ OR label == %@", id, title, title)).firstMatch
    }

    func shot(_ name: String) {
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        if let dir = ProcessInfo.processInfo.environment["MAILSAIL_SCREENSHOTS"] {
            try? app.screenshot().pngRepresentation.write(to: URL(filePath: dir).appending(path: "\(name).png"))
        }
    }

    func testSignInOptionsAndServerChange() {
        XCTAssertTrue(el("server").waitForExistence(timeout: 10))
        el("defaultServer").click()
        type("email", "lee@example.org")
        XCTAssertFalse(el("signIn").isEnabled)
        type("password", "sample")
        XCTAssertTrue(el("signIn").isEnabled)

        el("toggleLink").click()
        XCTAssertTrue(el("pairLink").waitForExistence(timeout: 5))
        el("customServer").click()
        XCTAssertTrue(el("server").waitForExistence(timeout: 5))
        el("defaultServer").click()
        XCTAssertTrue(el("password").waitForExistence(timeout: 5))
        XCTAssertFalse(el("signIn").isEnabled)
        XCTAssertFalse(el("pairLink").exists)
    }

    func testSearchAndSidebar() {
        signIn("lee@northquay.co")
        XCTAssertTrue(el("message").waitForExistence(timeout: 10))
        let window = app.windows.firstMatch.frame
        XCTAssertLessThan(el("search").frame.midY - window.minY, 36, "Search should share the title bar")
        XCTAssertGreaterThan(el("toggleSidebar").frame.minX - window.minX, 75, "Keep the window buttons clear")
        app.typeKey("f", modifierFlags: .command)
        app.typeText("nomatch-\(UUID().uuidString)")
        XCTAssertTrue(el("clearSearch").waitForExistence(timeout: 5))
        XCTAssertTrue(el("message").waitForNonExistence(timeout: 5))
        el("clearSearch").click()
        XCTAssertTrue(el("message").waitForExistence(timeout: 5))

        el("toggleSidebar").click()
        XCTAssertTrue(el("compose").waitForNonExistence(timeout: 5))
        el("toggleSidebar").click()
        XCTAssertTrue(el("compose").waitForExistence(timeout: 5))
    }

    /// A folder's context menu marks all its mail read; with nothing
    /// unread the item is off.
    func testFolderContextMenu() {
        signIn("lee@northquay.co")
        XCTAssertTrue(el("message").waitForExistence(timeout: 10))
        let item = app.menuItems["Mark All as Read"]
        el("mailbox-inbox").rightClick()
        XCTAssertTrue(item.waitForExistence(timeout: 5))
        XCTAssertTrue(item.isEnabled)
        shot("folder-menu")
        app.typeKey(.escape, modifierFlags: [])
        el("mailbox-drafts").rightClick()
        XCTAssertTrue(item.waitForExistence(timeout: 5))
        XCTAssertFalse(item.isEnabled)
        app.typeKey(.escape, modifierFlags: [])
        el("mailbox-all-inboxes").rightClick()
        XCTAssertTrue(item.waitForExistence(timeout: 5))
        XCTAssertTrue(item.isEnabled)
        app.typeKey(.escape, modifierFlags: [])
    }

    /// M6: the first 50 messages of a huge mailbox (100,000 here) show
    /// within 3 seconds of signing in.
    func testLargeMailboxShowsQuickly() {
        signIn("lee@northquay.co")
        let start = Date()
        let first = el("message")
        XCTAssertTrue(first.waitForExistence(timeout: 10))
        let took = Date().timeIntervalSince(start)
        print("first messages visible after \(took) s")
        XCTAssertLessThan(took, 3)
        shot("inbox")
    }

    /// Sending from a compose window, reading, settings with the lock
    /// option, account deletion's refusal, and signing out (which erases
    /// the Mac's copy).
    func testSendSettingsAndSignOut() {
        signIn("ana@northquay.co")
        // Ana's inbox starts empty: wait for the mail window instead.
        XCTAssertTrue(el("compose").waitForExistence(timeout: 10))
        app.typeKey("n", modifierFlags: .command)
        type("to", "harriet@northquay.co")
        type("subjectField", "From the Mac app")
        type("bodyField", "Sent through the outbox.")
        shot("compose")
        el("send").click()
        XCTAssertTrue(el("to").waitForNonExistence(timeout: 10), "the compose window stays open")

        // Sent mail shows in Sent once the outbox is empty.
        el("mailbox-sent").click()
        let sent = row("From the Mac app")
        XCTAssertTrue(sent.waitForExistence(timeout: 15))
        sent.click()
        XCTAssertTrue(el("body").waitForExistence(timeout: 10))
        XCTAssertEqual(el("subject").value as? String ?? el("subject").label, "From the Mac app")
        shot("reading")

        // Settings (⌘,).
        app.typeKey(",", modifierFlags: .command)
        XCTAssertTrue(el("lockToggle").waitForExistence(timeout: 5))
        shot("settings")
        // What is typed on a page is still there after a look at another.
        el("noticesSettings").click()
        el("quietHours").click()
        el("storageSettings").click()
        XCTAssertTrue(el("clearCache").waitForExistence(timeout: 5))
        el("noticesSettings").click()
        XCTAssertTrue(el("quietHours").waitForExistence(timeout: 5))
        XCTAssertEqual(el("quietHours").value as? Int, 1)
        shot("settings-notifications")
        el("accountsSettings").click()
        el("deleteAccount").click()
        type("deletePassword", "wrong password")
        el("deleteButton").click()
        dialogButton("confirmDelete", "Delete account and mail").click()
        XCTAssertTrue(el("deleteError").waitForExistence(timeout: 10))
        el("cancelDelete").click()

        el("signOut").click()
        dialogButton("confirmSignOut", "Sign Out").click()
        XCTAssertTrue(el("server").waitForExistence(timeout: 10))
        XCTAssertTrue(app.staticTexts["You signed out. The mail stored on this device was erased."].exists)
    }

    /// A reply from the app shows under the message it answers, in the
    /// inbox: the conversation reads as one, without going to Sent.
    func testReplyShowsInConversation() throws {
        let subject = "Dinner \(UUID().uuidString.prefix(8))"
        let owner = try Web(server: server, email: "owner@northquay.co", password: password)
        try owner.json("POST", "/api/v1/mail/send", ["from": "harriet@northquay.co", "to": ["ana@northquay.co"], "subject": subject,
                                                      "text": "Are you free on Friday?"])
        signIn("ana@northquay.co")
        let message = row(subject)
        XCTAssertTrue(message.waitForExistence(timeout: 20))
        message.click()
        el("reply").click()
        XCTAssertTrue(el("bodyField").waitForExistence(timeout: 10))
        el("bodyField").click()
        app.typeKey(.upArrow, modifierFlags: .command)
        el("bodyField").typeText("See you there.")
        el("send").click()
        XCTAssertTrue(el("to").waitForNonExistence(timeout: 10), "the compose window stays open")

        // Still in the inbox, the reply shows below the question.
        let reply = app.descendants(matching: .any).matching(NSPredicate(format: "value CONTAINS %@ OR label CONTAINS %@",
                                                                          "See you there.", "See you there.")).firstMatch
        let shown = reply.waitForExistence(timeout: 30)
        shot("conversation")
        XCTAssertTrue(shown, "the reply does not show in the conversation")
        XCTAssertTrue(app.descendants(matching: .any).matching(NSPredicate(format: "value CONTAINS %@ OR label CONTAINS %@",
                                                                           "Are you free on Friday?", "Are you free on Friday?")).firstMatch.exists)
        let replied = message.descendants(matching: .any).matching(NSPredicate(format: "label == 'Replied'")).firstMatch
        XCTAssertTrue(replied.waitForExistence(timeout: 30) || message.label.contains("Replied"), "no replied mark in the list")
    }

    /// Delete moves the open message to Trash, and asks before deleting it
    /// there for good.
    func testDeleteKey() throws {
        let subject = "Delete \(UUID().uuidString.prefix(8))"
        let ana = try Web(server: server, email: "ana@northquay.co", password: password)
        try ana.json("POST", "/api/v1/mail/send", ["from": "ana@northquay.co", "to": ["ana@northquay.co"], "subject": subject, "text": "Bye."])
        signIn("ana@northquay.co")
        let message = row(subject)
        XCTAssertTrue(message.waitForExistence(timeout: 20))
        message.click()
        XCTAssertTrue(el("body").waitForExistence(timeout: 10))
        app.typeKey(.delete, modifierFlags: [])
        XCTAssertTrue(message.waitForNonExistence(timeout: 10), "Delete left the message in the list")
        el("mailbox-trash").click()
        XCTAssertTrue(message.waitForExistence(timeout: 15))
        message.click()
        XCTAssertTrue(el("body").waitForExistence(timeout: 10))
        app.typeKey(.delete, modifierFlags: [])
        dialogButton("confirmErase", "Delete for good").click()
        XCTAssertTrue(message.waitForNonExistence(timeout: 10))
    }

    /// Mail laid out in a table with align="left" (which floats it), as
    /// Foundation for Emails does, shows at its full height.
    func testFloatedLayoutTableShows() throws {
        let subject = "Floated \(UUID().uuidString.prefix(8))"
        let lines = (1...12).map { "<p>Line \($0) of the message.</p>" }.joined()
        let html = """
            <html><body style="margin:0"><table class="body" align="left" width="100%" height="100%" bgcolor="#F7F8FA"
            style="height:100%;width:100%"><tr><td><center style="min-width:580px"><table align="center" width="580">
            <tr><td>\(lines)</td></tr></table></center></td></tr></table></body></html>
            """
        let ana = try Web(server: server, email: "ana@northquay.co", password: password)
        try ana.json("POST", "/api/v1/mail/send", ["from": "ana@northquay.co", "to": ["ana@northquay.co"], "subject": subject,
                                                     "text": "Line 1 of the message.", "html": html])
        signIn("ana@northquay.co")
        let message = row(subject)
        XCTAssertTrue(message.waitForExistence(timeout: 20))
        message.click()
        let body = el("htmlBody")
        XCTAssertTrue(body.waitForExistence(timeout: 10))
        let end = Date().addingTimeInterval(10)
        while body.frame.height <= 250, Date() < end { usleep(200_000) }
        shot("floated-table")
        XCTAssertGreaterThan(body.frame.height, 250)
    }

    /// M6: signing the Mac out from the web makes its next request fail,
    /// and the app erases its mail and returns to sign-in.
    func testSignedOutFromTheWeb() throws {
        signIn("ana@northquay.co")
        // Ana's inbox starts empty: wait for the mail window instead.
        XCTAssertTrue(el("compose").waitForExistence(timeout: 10))

        let web = try Web(server: server, email: "ana@northquay.co", password: password)
        let devices = try web.json("GET", "/api/v1/account/devices") as? [[String: Any]] ?? []
        let me = try XCTUnwrap(devices.first { $0["name"] as? String == deviceName })
        XCTAssertEqual(me["platform"] as? String, "macos")
        _ = try web.json("DELETE", "/api/v1/account/devices/\(try XCTUnwrap(me["id"] as? String))")

        // Message → Get New Mail (⇧⌘N).
        app.typeKey("n", modifierFlags: [.command, .shift])
        XCTAssertTrue(el("server").waitForExistence(timeout: 15))
        XCTAssertTrue(app.staticTexts["This device was signed out, and the mail stored on it was erased."].exists)
    }

    /// The web app's sign-in link signs the Mac in without a password.
    func testPairingLink() throws {
        let web = try Web(server: server, email: "ana@northquay.co", password: password)
        let pairing = try web.json("POST", "/api/v1/account/devices/pairing") as? [String: Any]
        let link = try XCTUnwrap(pairing?["url"] as? String)
        XCTAssertTrue(link.hasPrefix("mailsail://pair?"))
        type("pairLink", link)
        el("openLink").click()
        let confirm = dialogButton("confirmPair", "Sign in")
        XCTAssertTrue(confirm.waitForExistence(timeout: 10))
        confirm.click()
        XCTAssertTrue(el("compose").waitForExistence(timeout: 10))
        XCTAssertFalse(el("server").exists)
    }
}

/// The web app's API, signed in with a session cookie, as a browser would.
final class Web {
    let base: URL
    let session = URLSession(configuration: .ephemeral)
    var cookie = ""

    init(server: String, email: String, password: String) throws {
        base = URL(string: server)!
        _ = try json("POST", "/api/v1/auth/login", ["email": email, "password": password])
    }

    @discardableResult
    func json(_ method: String, _ path: String, _ body: [String: Any]? = nil) throws -> Any? {
        var req = URLRequest(url: base.appending(path: path))
        req.httpMethod = method
        if !cookie.isEmpty { req.setValue(cookie, forHTTPHeaderField: "Cookie") }
        req.setValue(base.absoluteString.trimmingCharacters(in: CharacterSet(charactersIn: "/")), forHTTPHeaderField: "Origin")
        if let body {
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
            req.httpBody = try JSONSerialization.data(withJSONObject: body)
        }
        let done = DispatchSemaphore(value: 0)
        nonisolated(unsafe) var out: (Data?, URLResponse?, Error?)
        session.dataTask(with: req) { d, r, e in
            out = (d, r, e)
            done.signal()
        }.resume()
        done.wait()
        if let e = out.2 { throw e }
        let http = out.1 as? HTTPURLResponse
        if let set = http?.value(forHTTPHeaderField: "Set-Cookie"), let pair = set.split(separator: ";").first {
            cookie = String(pair)
        }
        let status = http?.statusCode ?? 0
        guard (200..<300).contains(status) else {
            throw NSError(domain: "web", code: status, userInfo: [NSLocalizedDescriptionKey: String(data: out.0 ?? Data(), encoding: .utf8) ?? ""])
        }
        guard let d = out.0, !d.isEmpty else { return nil }
        return try JSONSerialization.jsonObject(with: d)
    }
}
