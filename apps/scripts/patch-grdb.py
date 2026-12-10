"""Switches GRDB's Package.swift to SQLCipher, as its GRDB+SQLCipher comments say."""
import sys

path = sys.argv[1]
src = open(path).read()
edits = [
    ('//dependencies.append(.package(url: "https://github.com/sqlcipher/SQLCipher.swift.git"',
     'dependencies.append(.package(url: "https://github.com/sqlcipher/SQLCipher.swift.git"'),
    ('//cSettings.append(.define("SQLITE_HAS_CODEC"))', 'cSettings.append(.define("SQLITE_HAS_CODEC"))'),
    ('//swiftSettings.append(.define("SQLITE_HAS_CODEC"))', 'swiftSettings.append(.define("SQLITE_HAS_CODEC"))'),
    ('//swiftSettings.append(.define("SQLCipher"))', 'swiftSettings.append(.define("SQLCipher"))'),
    ('        .library(name: "GRDBSQLite", targets: ["GRDBSQLite"]),\n', ''),
    ('        .systemLibrary(\n            name: "GRDBSQLite",\n            providers: [.apt(["libsqlite3-dev"])]),\n', ''),
    ('        //.target(\n        //    name: "GRDBSQLCipher",\n        //    dependencies: [.product(name: "SQLCipher", package: "SQLCipher.swift")]\n        //),\n',
     '        .target(\n            name: "GRDBSQLCipher",\n            dependencies: [.product(name: "SQLCipher", package: "SQLCipher.swift")]\n        ),\n'),
    ('                .target(name: "GRDBSQLite"),\n', ''),
    ('                //.product(name: "SQLCipher", package: "SQLCipher.swift"),\n                //.target(name: "GRDBSQLCipher"),\n',
     '                .product(name: "SQLCipher", package: "SQLCipher.swift"),\n                .target(name: "GRDBSQLCipher"),\n'),
]
for old, new in edits:
    if src.count(old) != 1:
        sys.exit(f"patch-grdb: cannot find {old[:60]!r}; GRDB's Package.swift changed")
    src = src.replace(old, new)
open(path, "w").write(src)
