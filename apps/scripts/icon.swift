// Renders the app icon: the web favicon's sail, full-bleed, no alpha.
// swift scripts/icon.swift <out.png> <size>
import CoreGraphics
import Foundation
import ImageIO
import UniformTypeIdentifiers

let out = CommandLine.arguments[1]
let px = Int(CommandLine.arguments[2]) ?? 1024
let ctx = CGContext(data: nil, width: px, height: px, bitsPerComponent: 8, bytesPerRow: 0,
                    space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)!
// The favicon's 120-unit grid, y down.
ctx.translateBy(x: 0, y: CGFloat(px))
ctx.scaleBy(x: CGFloat(px) / 120, y: -CGFloat(px) / 120)
func rgb(_ hex: UInt32) -> CGColor {
    CGColor(srgbRed: CGFloat(hex >> 16 & 0xff) / 255, green: CGFloat(hex >> 8 & 0xff) / 255, blue: CGFloat(hex & 0xff) / 255, alpha: 1)
}
ctx.setFillColor(rgb(0x2563eb))
ctx.fill(CGRect(x: 0, y: 0, width: 120, height: 120))
let sail = CGMutablePath()
sail.move(to: CGPoint(x: 40, y: 18))
sail.addQuadCurve(to: CGPoint(x: 94, y: 84), control: CGPoint(x: 84, y: 46))
sail.addLine(to: CGPoint(x: 40, y: 84))
sail.closeSubpath()
ctx.addPath(sail)
ctx.setFillColor(rgb(0xffffff))
ctx.fillPath()
let jib = CGMutablePath()
jib.addLines(between: [CGPoint(x: 40, y: 18), CGPoint(x: 66, y: 58), CGPoint(x: 40, y: 84)])
jib.closeSubpath()
ctx.addPath(jib)
ctx.setFillColor(rgb(0xbfdbfe))
ctx.fillPath()
let wave = CGMutablePath()
wave.move(to: CGPoint(x: 24, y: 98))
wave.addQuadCurve(to: CGPoint(x: 48, y: 98), control: CGPoint(x: 36, y: 90))
wave.addQuadCurve(to: CGPoint(x: 72, y: 98), control: CGPoint(x: 60, y: 106))
wave.addQuadCurve(to: CGPoint(x: 96, y: 98), control: CGPoint(x: 84, y: 90))
ctx.addPath(wave)
ctx.setStrokeColor(rgb(0xffffff))
ctx.setLineWidth(5)
ctx.setLineCap(.round)
ctx.strokePath()
let dest = CGImageDestinationCreateWithURL(URL(fileURLWithPath: out) as CFURL, UTType.png.identifier as CFString, 1, nil)!
CGImageDestinationAddImage(dest, ctx.makeImage()!, nil)
CGImageDestinationFinalize(dest)
