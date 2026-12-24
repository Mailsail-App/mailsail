import AVFoundation
import MailsailKit
import PhotosUI
import SwiftUI
import UniformTypeIdentifiers

/// The files on a message being written, one card each at the end of the
/// message, with a button to take it off.
struct AttachmentCards: View {
    @Binding var attachments: [OutboxAttachment]

    var body: some View {
        VStack(spacing: 8) {
            ForEach(attachments) { a in
                HStack(spacing: 12) {
                    Image(systemName: FileIcon.name(a.type))
                        .font(.title3)
                        .foregroundStyle(GmailPalette.accent)
                        .frame(width: 32)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(a.name).font(.subheadline).lineLimit(1).truncationMode(.middle)
                        Text(Int64(a.size), format: .byteCount(style: .file))
                            .font(.caption).foregroundStyle(.secondary)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    Button {
                        withAnimation { attachments.removeAll { $0.id == a.id } }
                    } label: {
                        Image(systemName: "xmark")
                            .font(.footnote.weight(.semibold))
                            .foregroundStyle(.secondary)
                            .frame(width: 44, height: 44)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(Text("Remove \(a.name)"))
                }
                .padding(.leading, 12)
                .padding(.vertical, 6)
                .background(GmailPalette.searchPill, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                .accessibilityElement(children: .contain)
                .accessibilityIdentifier("attachment")
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
    }
}

/// The photo library and Files pickers for a message being written. Each
/// file is read into memory and kept with the message until it is sent;
/// together they may come to at most `OutboxAttachment.maxTotalSize`.
/// Photos go into the text; videos and files are attached.
struct AttachmentPickers: ViewModifier {
    @Binding var attachments: [OutboxAttachment]
    let editor: ComposeEditor
    @Binding var pickingPhotos: Bool
    @Binding var pickingFiles: Bool
    @Binding var takingPhoto: Bool
    @Binding var scanning: Bool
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
            .onChange(of: takingPhoto) { _, on in whenAllowed(on, $takingPhoto) }
            .onChange(of: scanning) { _, on in whenAllowed(on, $scanning) }
            .fullScreenCover(isPresented: $takingPhoto) {
                CameraPicker { image in
                    guard let data = image.jpegData(compressionQuality: 0.85) else { return }
                    add(OutboxAttachment(name: "IMG_\(Self.stamp.string(from: Date())).jpg", type: "image/jpeg", data: data), showing: UIImage(data: data))
                }
                .ignoresSafeArea()
            }
            .fullScreenCover(isPresented: $scanning) {
                DocumentScanner { data in
                    add(OutboxAttachment(name: "Scan_\(Self.stamp.string(from: Date())).pdf", type: "application/pdf", data: data))
                } failed: { error = $0.localizedDescription }
                .ignoresSafeArea()
            }
    }

    /// The system shows a black camera, and says nothing, when it was refused.
    private func whenAllowed(_ on: Bool, _ show: Binding<Bool>) {
        guard on, [.denied, .restricted].contains(AVCaptureDevice.authorizationStatus(for: .video)) else { return }
        show.wrappedValue = false
        error = String(localized: "Allow Mailsail to use the camera in Settings.")
    }

    /// Attaches a file, or puts it in the text when it comes with the image to show.
    private func add(_ a: OutboxAttachment, showing image: UIImage? = nil) {
        let total = attachments.reduce(0) { $0 + $1.size } + editor.images.reduce(0) { $0 + $1.file.size } + a.size
        guard total <= OutboxAttachment.maxTotalSize else {
            let limit = Int64(OutboxAttachment.maxTotalSize).formatted(.byteCount(style: .file))
            error = String(localized: "Attachments can add up to \(limit) at most.")
            return
        }
        error = nil
        if let image {
            editor.insert(a, image: image)
        } else {
            attachments.append(a)
        }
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
            // Only the formats every mail app shows go into the text.
            let shown = [UTType.jpeg, .png, .gif].contains { type.conforms(to: $0) } ? UIImage(data: data) : nil
            add(OutboxAttachment(name: name, type: type.preferredMIMEType ?? "application/octet-stream", data: data), showing: shown)
        }
    }
}

extension View {
    func attachmentPickers(_ attachments: Binding<[OutboxAttachment]>, editor: ComposeEditor, photos: Binding<Bool>, files: Binding<Bool>,
                           camera: Binding<Bool>, scanner: Binding<Bool>, error: Binding<String?>) -> some View {
        modifier(AttachmentPickers(attachments: attachments, editor: editor, pickingPhotos: photos, pickingFiles: files, takingPhoto: camera, scanning: scanner, error: error))
    }
}
