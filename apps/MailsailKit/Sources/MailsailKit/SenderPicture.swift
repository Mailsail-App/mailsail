import CoreGraphics
import CoreText
import Foundation
import ImageIO
import UniformTypeIdentifiers
#if os(iOS)
import Intents
#endif

extension PushNotificationContent {
    /// The sender's picture (a contact's photo or a verified brand logo)
    /// from the user's own server, or nil when it has none or does not
    /// answer in a few seconds: a notification must not wait for long.
    public func picture(secrets: any SecretStore, seconds: TimeInterval = 6) async -> Data? {
        guard let avatar, let login,
              let raw = secrets.data(Keys.accounts),
              let account = (try? JSONDecoder().decode([StoredAccount].self, from: raw))?.first(where: { $0.user.id == login }),
              let token = secrets.string(Keys.deviceKey(for: account.id)) ?? (account.legacyStore ? secrets.string(Keys.deviceKey) : nil)
        else { return nil }
        let config = URLSessionConfiguration.ephemeral
        config.timeoutIntervalForResource = seconds
        let http = URLSession(configuration: config)
        defer { http.finishTasksAndInvalidate() }
        guard let data = try? await JMAPClient(sessionURL: account.jmapURL, token: token, http: http).avatar(avatar) else { return nil }
        return SenderPicture.square(data)
    }
}

/// Sender pictures for notifications, as square PNGs. Drawn without UIKit or
/// AppKit: the notification extensions of both apps use this, in little memory.
public enum SenderPicture {
    static let edge = 192

    /// A picture cropped to a square, on white as in the apps.
    static func square(_ data: Data) -> Data? {
        guard let source = CGImageSourceCreateWithData(data as CFData, nil),
              let info = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
              let width = info[kCGImagePropertyPixelWidth] as? Int, let height = info[kCGImagePropertyPixelHeight] as? Int,
              width > 0, height > 0,
              // The system gives a notification extension 24 MB.
              width * height <= 2_000_000 || (CGImageSourceGetType(source) as String?) == UTType.jpeg.identifier
        else { return nil }
        // The shorter side fills the square.
        let longest = min(edge * max(width, height) / min(width, height) + 1, 1024)
        let options: [CFString: Any] = [kCGImageSourceCreateThumbnailFromImageAlways: true, kCGImageSourceCreateThumbnailWithTransform: true,
                                        kCGImageSourceThumbnailMaxPixelSize: longest]
        guard let image = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary) else { return nil }
        return draw(background: 0xFFFFFF) { c in
            let side = CGFloat(edge), w = CGFloat(image.width), h = CGFloat(image.height), scale = side / min(w, h)
            c.interpolationQuality = .high
            c.draw(image, in: CGRect(x: (side - w * scale) / 2, y: (side - h * scale) / 2, width: w * scale, height: h * scale))
        }
    }

    /// The avatar tints of the apps (GmailPalette), in light mode.
    private static let tints: [(background: UInt32, letter: UInt32)] = [
        (0xC2E7FF, 0x001D35), (0xC4EED0, 0x072711), (0xFFDDB3, 0x2B1700), (0xE8DEF8, 0x1D192B), (0xFDD8E0, 0x4F0E20), (0xD3E3FD, 0x041E49),
    ]

    /// The sender's initial, as the apps draw it for one without a picture.
    public static func initial(name: String, email: String) -> Data? {
        let label = (name.isEmpty ? email : name).trimmingCharacters(in: .whitespacesAndNewlines)
        var hash: UInt64 = 5381
        for scalar in (email.isEmpty ? name : email).lowercased().unicodeScalars { hash = ((hash << 5) &+ hash) &+ UInt64(scalar.value) }
        let tint = tints[Int(hash % UInt64(tints.count))]
        guard let font = CTFontCreateUIFontForLanguage(.emphasizedSystem, CGFloat(edge) * 0.43, nil) else { return nil }
        let style: [CFString: Any] = [kCTFontAttributeName: font, kCTForegroundColorAttributeName: color(tint.letter)]
        let letter = label.first.map { String($0).uppercased() } ?? "?"
        guard let text = CFAttributedStringCreate(nil, letter as CFString, style as CFDictionary) else { return nil }
        let line = CTLineCreateWithAttributedString(text)
        return draw(background: tint.background) { c in
            let width = CTLineGetTypographicBounds(line, nil, nil, nil)
            c.textPosition = CGPoint(x: (CGFloat(edge) - CGFloat(width)) / 2, y: (CGFloat(edge) - CTFontGetCapHeight(font)) / 2)
            CTLineDraw(line, c)
        }
    }

    private static func color(_ hex: UInt32) -> CGColor {
        CGColor(srgbRed: CGFloat((hex >> 16) & 0xFF) / 255, green: CGFloat((hex >> 8) & 0xFF) / 255, blue: CGFloat(hex & 0xFF) / 255, alpha: 1)
    }

    private static func draw(background: UInt32, _ body: (CGContext) -> Void) -> Data? {
        guard let space = CGColorSpace(name: CGColorSpace.sRGB),
              let c = CGContext(data: nil, width: edge, height: edge, bitsPerComponent: 8, bytesPerRow: 0, space: space,
                                bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)
        else { return nil }
        c.setFillColor(color(background))
        c.fill(CGRect(x: 0, y: 0, width: edge, height: edge))
        body(c)
        let out = NSMutableData()
        guard let image = c.makeImage(),
              let png = CGImageDestinationCreateWithData(out, UTType.png.identifier as CFString, 1, nil) else { return nil }
        CGImageDestinationAddImage(png, image, nil)
        return CGImageDestinationFinalize(png) ? out as Data : nil
    }
}

/// iOS keeps the sender of each notification shown with a picture, on the
/// device, for its own suggestions. Forgotten when an account goes.
func forgetNotifiedSenders() {
    #if os(iOS)
    INInteraction.deleteAll(completion: nil)
    #endif
}
