import MailsailKit
import QuickLook
import SwiftUI

#if os(macOS)
import AppKit
#endif

/// Files taken out of the encrypted store to be shown by the system.
enum OpenedFiles {
    private static var folder: URL { FileManager.default.temporaryDirectory.appending(path: "opened", directoryHint: .isDirectory) }

    static func write(_ data: Data, name: String) throws -> URL {
        let dir = folder.appending(path: UUID().uuidString, directoryHint: .isDirectory)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let url = dir.appending(path: safe(name), directoryHint: .notDirectory)
        #if os(iOS)
        try data.write(to: url, options: .completeFileProtection)
        #else
        try data.write(to: url)
        #endif
        return url
    }

    static func clear() { try? FileManager.default.removeItem(at: folder) }

    /// The sender chose the name: keep it to a single file name.
    static func safe(_ name: String) -> String {
        let clean = name.components(separatedBy: CharacterSet(charactersIn: "/\\:").union(.controlCharacters)).joined(separator: "_")
            .trimmingCharacters(in: CharacterSet(charactersIn: ". "))
        return clean.isEmpty ? "file" : String(clean.suffix(120))
    }
}

/// The files that came with a message: tap one to see it, from where it can
/// be saved or shared.
struct ReceivedAttachments: View {
    let account: Account
    let email: Email
    @State private var fetched: [Sync.Part]?
    @State private var opening: String?
    @State private var preview: URL?
    @State private var failure: String?

    private var files: [Sync.Part] { (email.files ?? fetched ?? []).filter(\.isFile) }

    /// Files to show, or not yet known: without, the view is left out, and
    /// leaves no gap under the message.
    private var shown: Bool { !files.isEmpty || (email.hasAttachment && email.files == nil && fetched == nil) }

    var body: some View {
        if shown { list }
    }

    private var list: some View {
        VStack(alignment: .leading, spacing: 8) {
            ForEach(Array(files.enumerated()), id: \.offset) { _, file in
                card(file)
            }
        }
        .task(id: email.id) {
            // Mail stored before files were kept with it.
            guard email.hasAttachment, email.files == nil else { return }
            fetched = try? await account.sync.attachments(of: email)
        }
        .quickLookPreview($preview)
        #if os(iOS)
        .onChange(of: preview) { _, url in if url == nil { OpenedFiles.clear() } }
        #endif
        .alert("The attachment could not be opened", isPresented: Binding(get: { failure != nil }, set: { if !$0 { failure = nil } })) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(failure ?? "")
        }
    }

    private func card(_ file: Sync.Part) -> some View {
        HStack(spacing: 0) {
            Button { open(file) } label: {
                HStack(spacing: 12) {
                    Group {
                        if opening == file.blobId {
                            ProgressView().controlSize(.small)
                        } else {
                            Image(systemName: FileIcon.name(file.type)).font(.title3).foregroundStyle(.tint)
                        }
                    }
                    .frame(width: 32)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(OpenedFiles.safe(file.name)).font(.subheadline).lineLimit(1).truncationMode(.middle)
                        Text(Int64(file.size), format: .byteCount(style: .file)).font(.caption).foregroundStyle(.secondary)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 10)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .disabled(opening != nil)
            .accessibilityIdentifier("receivedAttachment")
            #if os(macOS)
            Button { save(file) } label: {
                Image(systemName: "square.and.arrow.down").padding(12).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .disabled(opening != nil)
            .help("Save As…")
            .accessibilityLabel("Save As…")
            #endif
        }
        .background(Color.secondary.opacity(0.1), in: RoundedRectangle(cornerRadius: 14, style: .continuous))
    }

    private func open(_ file: Sync.Part) {
        load(file) { data in preview = try OpenedFiles.write(data, name: file.name) }
    }

    #if os(macOS)
    private func save(_ file: Sync.Part) {
        let panel = NSSavePanel()
        panel.nameFieldStringValue = OpenedFiles.safe(file.name)
        guard panel.runModal() == .OK, let url = panel.url else { return }
        load(file) { data in try data.write(to: url) }
    }
    #endif

    private func load(_ file: Sync.Part, then use: @escaping (Data) throws -> Void) {
        opening = file.blobId
        Task {
            defer { opening = nil }
            do {
                try use(try await account.sync.download(file, accountId: email.accountId))
            } catch {
                failure = error.localizedDescription
            }
        }
    }
}

/// The names of a conversation's files, small, under its row in a list.
struct FileChips: View {
    let files: [Sync.Part]
    var max = 2

    var body: some View {
        if !files.isEmpty {
            HStack(spacing: 6) {
                ForEach(Array(files.prefix(max).enumerated()), id: \.offset) { _, f in
                    HStack(spacing: 4) {
                        Image(systemName: FileIcon.name(f.type)).foregroundStyle(.tint)
                        Text(OpenedFiles.safe(f.name)).lineLimit(1).truncationMode(.middle)
                    }
                    .font(.caption)
                    .padding(.horizontal, 9)
                    .padding(.vertical, 5)
                    .overlay(Capsule().strokeBorder(Color.secondary.opacity(0.35), lineWidth: 1))
                }
                if files.count > max {
                    Text(verbatim: "+\(files.count - max)").font(.caption).foregroundStyle(.secondary)
                }
            }
            .padding(.top, 4)
        }
    }
}

enum FileIcon {
    static func name(_ type: String) -> String {
        if type.hasPrefix("image/") { return "photo" }
        if type.hasPrefix("video/") { return "film" }
        if type.hasPrefix("audio/") { return "waveform" }
        if type == "application/pdf" { return "doc.richtext" }
        if type.contains("spreadsheet") || type.contains("excel") || type == "text/csv" { return "tablecells" }
        if type.contains("zip") { return "doc.zipper" }
        return "doc"
    }
}
