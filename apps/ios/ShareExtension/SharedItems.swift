import ImageIO
import MailsailKit
import UIKit
import UniformTypeIdentifiers

/// What another app shared: files to attach, and text and links for the message.
struct SharedItems {
    var files: [OutboxAttachment] = []
    var text = ""
    var subject = ""
    var problem: String?

    @MainActor
    static func load(_ items: [NSExtensionItem]) async -> SharedItems {
        var all = SharedItems()
        var lines: [String] = []
        for item in items {
            var hasLink = false
            for provider in item.attachments ?? [] {
                if let type = fileType(of: provider) {
                    await all.addFile(provider, type)
                } else if provider.hasItemConformingToTypeIdentifier(UTType.url.identifier) {
                    if let link = await link(provider) {
                        lines.append(link)
                        hasLink = true
                    }
                } else if let text = await string(provider) {
                    lines.append(text)
                }
            }
            // A page's title comes beside its link.
            if hasLink, all.subject.isEmpty {
                all.subject = (item.attributedTitle ?? item.attributedContentText)?.string.split(whereSeparator: \.isNewline).first.map(String.init) ?? ""
            }
        }
        all.text = lines.joined(separator: "\n")
        return all
    }

    /// The type to read a file as; nil for a link or a piece of text.
    private static func fileType(of provider: NSItemProvider) -> UTType? {
        let types = provider.registeredTypeIdentifiers.compactMap { UTType($0) }
        let onDisk = types.contains { $0.conforms(to: .fileURL) }
        return types.first { $0.conforms(to: .data) && !$0.conforms(to: .url) && (onDisk || !$0.conforms(to: .text) || $0.conforms(to: .vCard)) }
    }

    @MainActor
    private static func link(_ provider: NSItemProvider) async -> String? {
        await withCheckedContinuation { done in
            _ = provider.loadObject(ofClass: URL.self) { @Sendable url, _ in done.resume(returning: url?.absoluteString) }
        }
    }

    @MainActor
    private static func string(_ provider: NSItemProvider) async -> String? {
        guard provider.canLoadObject(ofClass: String.self) else { return nil }
        return await withCheckedContinuation { done in
            _ = provider.loadObject(ofClass: String.self) { @Sendable text, _ in done.resume(returning: text) }
        }
    }

    private enum Read: Sendable {
        case file(OutboxAttachment)
        case tooBig
        case failed
    }

    @MainActor
    private mutating func addFile(_ provider: NSItemProvider, _ type: UTType) async {
        let room = OutboxAttachment.maxTotalSize - files.reduce(0) { $0 + $1.size }
        let suggested = provider.suggestedName
        let read = await withCheckedContinuation { (done: CheckedContinuation<Read, Never>) in
            // The file is there only until the closure returns.
            _ = provider.loadFileRepresentation(forTypeIdentifier: type.identifier) { @Sendable url, _ in
                done.resume(returning: url.map { Self.read($0, type, suggested, room: room) } ?? .failed)
            }
        }
        switch read {
        case .file(let file): files.append(file)
        case .tooBig:
            let limit = Int64(OutboxAttachment.maxTotalSize).formatted(.byteCount(style: .file))
            problem = String(localized: "Attachments can add up to \(limit) at most.")
        case .failed:
            problem = String(localized: "Could not read “\(suggested ?? type.localizedDescription ?? "")”.")
        }
    }

    private static func read(_ url: URL, _ type: UTType, _ suggested: String?, room: Int) -> Read {
        var name = url.lastPathComponent
        if let suggested, !suggested.isEmpty {
            name = (suggested as NSString).pathExtension.isEmpty && !url.pathExtension.isEmpty ? "\(suggested).\(url.pathExtension)" : suggested
        }
        var type = UTType(filenameExtension: url.pathExtension) ?? type
        let data: Data
        // HEIC photos are sent as JPEG, which every mail app opens.
        if type.conforms(to: .heic) || type.conforms(to: .heif), let jpeg = jpeg(url) {
            data = jpeg
            type = .jpeg
            name = (name as NSString).deletingPathExtension + ".jpg"
        } else {
            // Checked before it is read: an extension has little memory.
            if let size = try? url.resourceValues(forKeys: [.fileSizeKey]).fileSize, size > room { return .tooBig }
            guard let read = try? Data(contentsOf: url) else { return .failed }
            data = read
        }
        if data.count > room { return .tooBig }
        return .file(OutboxAttachment(name: name, type: type.preferredMIMEType ?? "application/octet-stream", data: data))
    }

    /// The photo the right way up, no larger than the memory of an extension allows.
    private static func jpeg(_ url: URL) -> Data? {
        let options: [CFString: Any] = [kCGImageSourceCreateThumbnailFromImageAlways: true, kCGImageSourceCreateThumbnailWithTransform: true,
                                        kCGImageSourceThumbnailMaxPixelSize: 4032]
        guard let source = CGImageSourceCreateWithURL(url as CFURL, nil),
              let image = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary) else { return nil }
        let out = NSMutableData()
        guard let to = CGImageDestinationCreateWithData(out, UTType.jpeg.identifier as CFString, 1, nil) else { return nil }
        CGImageDestinationAddImage(to, image, [kCGImageDestinationLossyCompressionQuality: 0.85] as CFDictionary)
        return CGImageDestinationFinalize(to) ? out as Data : nil
    }
}
