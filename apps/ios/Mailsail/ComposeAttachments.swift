import MailsailKit
import PhotosUI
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
                        Image(systemName: Self.icon(a.type))
                            .foregroundStyle(GmailPalette.accent)
                        VStack(alignment: .leading, spacing: 0) {
                            Text(a.name).font(.subheadline).lineLimit(1).truncationMode(.middle)
                            Text(Int64(a.size), format: .byteCount(style: .file))
                                .font(.caption2).foregroundStyle(.secondary)
                        }
                        .frame(maxWidth: 160, alignment: .leading)
                        Button {
                            withAnimation { attachments.removeAll { $0.id == a.id } }
                        } label: {
                            Image(systemName: "xmark.circle.fill")
                                .foregroundStyle(.secondary)
                                .frame(width: 28, height: 28)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(Text("Remove \(a.name)"))
                    }
                    .padding(.leading, 10)
                    .padding(.trailing, 2)
                    .padding(.vertical, 4)
                    .background(GmailPalette.searchPill, in: Capsule())
                    .accessibilityElement(children: .combine)
                    .accessibilityIdentifier("attachment")
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 8)
        }
        .overlay(alignment: .bottom) { Divider().padding(.leading, 16) }
    }

    static func icon(_ type: String) -> String {
        if type.hasPrefix("image/") { return "photo" }
        if type.hasPrefix("video/") { return "film" }
        if type.hasPrefix("audio/") { return "waveform" }
        if type == "application/pdf" { return "doc.richtext" }
        if type.contains("zip") { return "doc.zipper" }
        return "doc"
    }
}

/// The photo library and Files pickers for a message being written. Each
/// file is read into memory and kept with the message until it is sent;
/// together they may come to at most `OutboxAttachment.maxTotalSize`.
struct AttachmentPickers: ViewModifier {
    @Binding var attachments: [OutboxAttachment]
    @Binding var pickingPhotos: Bool
    @Binding var pickingFiles: Bool
    @Binding var error: String?
    @State private var photoItems: [PhotosPickerItem] = []

    func body(content: Content) -> some View {
        content
            .photosPicker(isPresented: $pickingPhotos, selection: $photoItems, matching: .any(of: [.images, .videos]))
            .onChange(of: photoItems) { _, items in
                guard !items.isEmpty else { return }
                photoItems = []
                Task { await addPhotos(items) }
            }
            .fileImporter(isPresented: $pickingFiles, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
                switch result {
                case let .success(urls): addFiles(urls)
                case let .failure(e): error = e.localizedDescription
                }
            }
    }

    private func add(_ a: OutboxAttachment) {
        let total = attachments.reduce(0) { $0 + $1.size } + a.size
        guard total <= OutboxAttachment.maxTotalSize else {
            let limit = Int64(OutboxAttachment.maxTotalSize).formatted(.byteCount(style: .file))
            error = String(localized: "Attachments can add up to \(limit) at most.")
            return
        }
        error = nil
        attachments.append(a)
    }

    private func addFiles(_ urls: [URL]) {
        for url in urls {
            let scoped = url.startAccessingSecurityScopedResource()
            defer { if scoped { url.stopAccessingSecurityScopedResource() } }
            do {
                let data = try Data(contentsOf: url)
                let type = UTType(filenameExtension: url.pathExtension)?.preferredMIMEType ?? "application/octet-stream"
                add(OutboxAttachment(name: url.lastPathComponent, type: type, data: data))
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    /// Names picked photos like the camera does: IMG_20261221_153000.jpg.
    private static let stamp: DateFormatter = {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "yyyyMMdd_HHmmss"
        return f
    }()

    private func addPhotos(_ items: [PhotosPickerItem]) async {
        for (i, item) in items.enumerated() {
            guard var data = try? await item.loadTransferable(type: Data.self) else {
                error = String(localized: "The photo could not be read.")
                continue
            }
            var type = item.supportedContentTypes.first ?? .jpeg
            // HEIC photos are sent as JPEG, which every mail app opens.
            if type.conforms(to: .heic) || type.conforms(to: .heif),
               let jpeg = UIImage(data: data)?.jpegData(compressionQuality: 0.85) {
                data = jpeg
                type = .jpeg
            }
            let ext = type.preferredFilenameExtension ?? "jpg"
            let stamp = Self.stamp.string(from: Date())
            let name = items.count > 1 ? "IMG_\(stamp)_\(i + 1).\(ext)" : "IMG_\(stamp).\(ext)"
            add(OutboxAttachment(name: name, type: type.preferredMIMEType ?? "application/octet-stream", data: data))
        }
    }
}

extension View {
    func attachmentPickers(_ attachments: Binding<[OutboxAttachment]>, photos: Binding<Bool>, files: Binding<Bool>, error: Binding<String?>) -> some View {
        modifier(AttachmentPickers(attachments: attachments, pickingPhotos: photos, pickingFiles: files, error: error))
    }
}
