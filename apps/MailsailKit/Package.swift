// swift-tools-version:6.1
// MailsailKit is everything the Apple apps share besides their UI: the
// mobile API and JMAP clients, the encrypted offline store, sync, the
// outbox and push decryption. Run ../scripts/grdb-sqlcipher.sh first.
import PackageDescription

let package = Package(
    name: "MailsailKit",
    defaultLocalization: "en",
    platforms: [.iOS(.v18), .macOS(.v15)],
    products: [
        .library(name: "MailsailKit", targets: ["MailsailKit"]),
    ],
    dependencies: [
        .package(name: "GRDB", path: "../.deps/GRDB.swift"),
    ],
    targets: [
        .target(
            name: "MailsailKit",
            dependencies: [.product(name: "GRDB", package: "GRDB")],
            exclude: ["Resources/strings.json"],
            resources: [.process("Resources/Localizable.xcstrings")],
            swiftSettings: [.define("SQLITE_HAS_CODEC")]
        ),
        .testTarget(
            name: "MailsailKitTests",
            dependencies: ["MailsailKit"]
        ),
    ]
)
