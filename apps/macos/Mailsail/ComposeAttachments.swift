import MailsailKit
import SwiftUI
import UniformTypeIdentifiers

/// The files on a message being written, each with a button to take it off.
struct AttachmentChips: View {
    @Binding var attachments: [OutboxAttachment]

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                ForEach(attachments) { a in
                    HStack(spacing: 6) {
                        Image(systemName: FileIcon.name(a.type))
                            .font(.system(size: 12))
                            .foregroundStyle(GmailPalette.accent)
                        Text(a.name)
                            .font(.system(size: 12.5, weight: .medium))
                            .foregroundStyle(GmailPalette.ink)
                            .lineLimit(1)
                            .truncationMode(.middle)
                            .frame(maxWidth: 200, alignment: .leading)
                        Text(Int64(a.size), format: .byteCount(style: .file))
                            .font(.system(size: 11.5))
                            .foregroundStyle(GmailPalette.secondaryText)
                        Button {
                            attachments.removeAll { $0.id == a.id }
                        } label: {
                            Image(systemName: "xmark.circle.fill")
                                .font(.system(size: 12))
                                .foregroundStyle(GmailPalette.secondaryText)
                        }
                        .buttonStyle(.plain)
                        .help(Text("Remove \(a.name)"))
                        .accessibilityLabel(Text("Remove \(a.name)"))
                    }
                    .padding(.horizontal, 10)
                    .frame(height: 28)
                    .background(GmailPalette.surfaceSubtle, in: Capsule())
                    .accessibilityElement(children: .combine)
                    .accessibilityIdentifier("attachment")
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 8)
        }
    }

    static var tooLarge: String {
        let limit = Int64(OutboxAttachment.maxTotalSize).formatted(.byteCount(style: .file))
        return String(localized: "Attachments can add up to \(limit) at most.")
    }

    /// Reads files picked or dropped into the message, up to
    /// `OutboxAttachment.maxTotalSize` in all, with the bytes of the message
    /// there are `besides`. Returns an error to show, or nil.
    static func add(_ urls: [URL], to attachments: inout [OutboxAttachment], besides: Int = 0) -> String? {
        for url in urls {
            let scoped = url.startAccessingSecurityScopedResource()
            defer { if scoped { url.stopAccessingSecurityScopedResource() } }
            if (try? url.resourceValues(forKeys: [.isDirectoryKey]))?.isDirectory == true {
                return String(localized: "Folders cannot be attached.")
            }
            let data: Data
            do {
                data = try Data(contentsOf: url)
            } catch {
                return error.localizedDescription
            }
            if besides + attachments.reduce(0, { $0 + $1.size }) + data.count > OutboxAttachment.maxTotalSize { return tooLarge }
            let type = UTType(filenameExtension: url.pathExtension)?.preferredMIMEType ?? "application/octet-stream"
            attachments.append(OutboxAttachment(name: url.lastPathComponent, type: type, data: data))
        }
        return nil
    }
}
