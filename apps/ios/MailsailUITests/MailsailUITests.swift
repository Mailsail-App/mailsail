import XCTest

/// Drives the app against a seeded server:
///   apps/ios/scripts/test.sh   (starts the server, then runs these)
final class MailsailUITests: XCTestCase {
    let server = ProcessInfo.processInfo.environment["MAILSAIL_TEST_SERVER"] ?? "http://localhost:8765"
    let password = "correct horse battery staple"
    var app: XCUIApplication!
    var deviceName = ""

    override func setUp() {
        continueAfterFailure = false
        deviceName = "UI test \(UUID().uuidString.prefix(6))"
        app = XCUIApplication()
        app.launchArguments = ["-resetForUITests"]
        app.launchEnvironment["MAILSAIL_DEVICE_NAME"] = deviceName
        app.launch()
    }

    func signIn(_ email: String) {
        let field = app.textFields["server"]
        XCTAssertTrue(field.waitForExistence(timeout: 10))
        field.tap()
        field.typeText(server)
        app.buttons["continue"].tap()
        let emailField = app.textFields["email"]
        XCTAssertTrue(emailField.waitForExistence(timeout: 10))
        emailField.tap()
        emailField.typeText(email)
        app.secureTextFields["password"].tap()
        app.secureTextFields["password"].typeText(password)
        app.buttons["signIn"].tap()
    }

    /// The notification permission prompt comes from SpringBoard.
    func allowNotifications() {
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let allow = springboard.buttons.matching(NSPredicate(format: "label IN {'Allow', '允许'}")).firstMatch
        if allow.waitForExistence(timeout: 5) { allow.tap() }
    }

    /// Opens the inbox, unless the app already did.
    func openInbox() {
        let inbox = app.buttons["mailbox-inbox"].firstMatch
        let list = app.buttons["compose"]
        let end = Date().addingTimeInterval(10)
        while Date() < end {
            if list.exists { return }
            if inbox.exists && inbox.isHittable {
                inbox.tap()
                return
            }
            usleep(50_000)
        }
    }

    /// Taps until something appears: a tap during an animation is lost.
    func tap(_ button: XCUIElement, until shown: XCUIElement, file: StaticString = #filePath, line: UInt = #line) {
        for _ in 0..<5 {
            if shown.exists { return }
            if button.waitForExistence(timeout: 5) {
                // Toolbar buttons can report not hittable; tap their middle.
                button.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).tap()
            }
            if shown.waitForExistence(timeout: 2) { return }
        }
        XCTFail("\(shown) did not appear", file: file, line: line)
    }

    func row(_ text: String) -> XCUIElement {
        app.buttons.matching(NSPredicate(format: "label CONTAINS %@", text)).firstMatch
    }

    /// M6: the first 50 messages of a huge mailbox (100,000 here) show
    /// within 3 seconds of signing in.
    func testLargeMailboxShowsQuickly() {
        signIn("lee@northquay.co")
        let start = Date()
        openInbox()
        let first = app.buttons["message"].firstMatch
        XCTAssertTrue(first.waitForExistence(timeout: 10))
        let took = Date().timeIntervalSince(start)
        print("first messages visible after \(took) s")
        XCTAssertLessThan(took, 3)
        allowNotifications()
    }

    /// A long press on a folder offers Mark All as Read, off when nothing
    /// is unread.
    func testFolderLongPressMenu() {
        signIn("lee@northquay.co")
        openInbox()
        XCTAssertTrue(app.buttons["message"].firstMatch.waitForExistence(timeout: 10))
        allowNotifications()
        let drawerButton = app.buttons["menu"].exists ? app.buttons["menu"] : app.navigationBars.buttons["BackButton"]
        let inbox = app.buttons["mailbox-inbox"].firstMatch
        tap(drawerButton, until: inbox)
        let item = app.buttons["Mark All as Read"]
        inbox.press(forDuration: 1.2)
        XCTAssertTrue(item.waitForExistence(timeout: 5))
        XCTAssertTrue(item.isEnabled)
        let menu = XCTAttachment(screenshot: app.screenshot())
        menu.name = "folder-menu"
        menu.lifetime = .keepAlways
        add(menu)
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.9, dy: 0.1)).tap()
        XCTAssertTrue(item.waitForNonExistence(timeout: 5))
        app.buttons["mailbox-drafts"].firstMatch.press(forDuration: 1.2)
        XCTAssertTrue(item.waitForExistence(timeout: 5))
        XCTAssertFalse(item.isEnabled)
    }

    /// Sending, settings, the Face ID option, account deletion's entry, and
    /// signing out (which erases the device).
    func testSendSettingsAndSignOut() {
        signIn("ana@northquay.co")
        allowNotifications()
        openInbox()
        let to = app.textFields["to"]
        tap(app.buttons["compose"], until: to)
        to.tap()
        to.typeText("harriet@northquay.co")
        app.textFields["subjectField"].tap()
        app.textFields["subjectField"].typeText("From the iPhone app")
        app.textViews["bodyField"].tap()
        app.textViews["bodyField"].typeText("Sent through the outbox.")
        app.buttons["send"].tap()
        XCTAssertTrue(app.buttons["compose"].waitForExistence(timeout: 10))
        // Sent mail shows in Sent once the outbox is empty.
        let drawerButton = app.buttons["menu"].exists ? app.buttons["menu"] : app.navigationBars.buttons["BackButton"]
        tap(drawerButton, until: app.buttons["mailbox-sent"].firstMatch)
        app.buttons["mailbox-sent"].firstMatch.tap()
        XCTAssertTrue(row("From the iPhone app").waitForExistence(timeout: 15))

        tap(drawerButton, until: app.buttons["settings"])
        tap(app.buttons["settings"], until: app.switches["lockToggle"])
        app.buttons["deleteAccount"].tap()
        let pw = app.secureTextFields["deletePassword"]
        XCTAssertTrue(pw.waitForExistence(timeout: 5))
        pw.tap()
        pw.typeText("wrong password")
        app.buttons["deleteButton"].tap()
        app.buttons["Delete account and mail"].firstMatch.tap()
        XCTAssertTrue(app.staticTexts["deleteError"].waitForExistence(timeout: 10))
        app.navigationBars.buttons.element(boundBy: 0).tap()

        app.buttons["signOut"].tap()
        app.buttons["confirmSignOut"].firstMatch.tap()
        XCTAssertTrue(app.textFields["server"].waitForExistence(timeout: 10))
        XCTAssertTrue(app.staticTexts["You signed out. The mail stored on this device was erased."].exists)
    }

    /// A label made from a message goes on it, shows on its row, and lists
    /// its mail from the drawer.
    func testLabels() {
        signIn("lee@northquay.co")
        allowNotifications()
        openInbox()
        let first = app.buttons["message"].firstMatch
        XCTAssertTrue(first.waitForExistence(timeout: 15))
        let newLabel = app.textFields["newLabel"]
        tap(first, until: app.buttons["readerMore"])
        tap(app.buttons["readerMore"], until: app.buttons["labels"])
        tap(app.buttons["labels"], until: newLabel)
        let name = "Trip \(UUID().uuidString.prefix(4))"
        newLabel.tap()
        newLabel.typeText(name)
        app.buttons["createLabel"].tap()
        let ticked = app.buttons.matching(NSPredicate(format: "label CONTAINS %@ AND selected == true", name)).firstMatch
        XCTAssertTrue(ticked.waitForExistence(timeout: 10))
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = "label-picker"
        shot.lifetime = .keepAlways
        add(shot)
        app.navigationBars["Labels"].buttons["Done"].tap()
        let chip = app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", name)).firstMatch
        XCTAssertTrue(chip.waitForExistence(timeout: 5))
        app.navigationBars.buttons.element(boundBy: 0).tap()

        let drawerButton = app.buttons["menu"].exists ? app.buttons["menu"] : app.navigationBars.buttons["BackButton"]
        let entry = app.buttons.matching(identifier: "label").matching(NSPredicate(format: "label CONTAINS %@", name)).firstMatch
        tap(drawerButton, until: entry)
        let drawer = XCTAttachment(screenshot: app.screenshot())
        drawer.name = "drawer"
        drawer.lifetime = .keepAlways
        add(drawer)
        entry.tap()
        XCTAssertTrue(app.buttons["message"].firstMatch.waitForExistence(timeout: 10))
        let list = XCTAttachment(screenshot: app.screenshot())
        list.name = "label-list"
        list.lifetime = .keepAlways
        add(list)

        // Forward fills the subject and quotes the message.
        let subjectField = app.textFields["subjectField"]
        tap(app.buttons["message"].firstMatch, until: app.buttons["forward"])
        let reader = XCTAttachment(screenshot: app.screenshot())
        reader.name = "reader-labelled"
        reader.lifetime = .keepAlways
        add(reader)
        tap(app.buttons["forward"], until: subjectField)
        XCTAssertTrue((subjectField.value as? String)?.hasPrefix("Fwd: ") == true)
        let fwd = XCTAttachment(screenshot: app.screenshot())
        fwd.name = "forward"
        fwd.lifetime = .keepAlways
        add(fwd)
    }

    /// M6: signing the phone out from the web makes its next request fail,
    /// and the app erases its mail and returns to sign-in.
    func testSignedOutFromTheWeb() throws {
        signIn("ana@northquay.co")
        allowNotifications()
        openInbox()
        XCTAssertTrue(app.buttons["compose"].waitForExistence(timeout: 10))

        let web = try Web(server: server, email: "ana@northquay.co", password: password)
        let devices = try web.json("GET", "/api/v1/account/devices") as? [[String: Any]] ?? []
        let id = try XCTUnwrap(devices.first { $0["name"] as? String == deviceName }?["id"] as? String)
        _ = try web.json("DELETE", "/api/v1/account/devices/\(id)")

        // Back to the app: it syncs on becoming active.
        XCUIDevice.shared.press(.home)
        app.activate()
        XCTAssertTrue(app.textFields["server"].waitForExistence(timeout: 15))
        XCTAssertTrue(app.staticTexts["This device was signed out, and the mail stored on it was erased."].exists)
    }

    /// The QR code in the web app opens a mailsail://pair link that signs
    /// the app in without a password.
    func testPairingLink() throws {
        let web = try Web(server: server, email: "ana@northquay.co", password: password)
        let pairing = try web.json("POST", "/api/v1/account/devices/pairing") as? [String: Any]
        let link = try XCTUnwrap((pairing?["url"] as? String).flatMap(URL.init(string:)))
        app.open(link)
        // iOS asks before handing a link to an app.
        let open = XCUIApplication(bundleIdentifier: "com.apple.springboard").buttons["Open"]
        if open.waitForExistence(timeout: 5) { open.tap() }
        let confirm = app.alerts.buttons["Sign in"]
        XCTAssertTrue(confirm.waitForExistence(timeout: 10))
        confirm.tap()
        allowNotifications()
        // Signed in: the mailboxes, or the inbox the app opened.
        let signedIn = app.buttons.matching(NSPredicate(format: "identifier IN {'settings', 'compose'}")).firstMatch
        XCTAssertTrue(signedIn.waitForExistence(timeout: 10))
        XCTAssertFalse(app.textFields["server"].exists)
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
