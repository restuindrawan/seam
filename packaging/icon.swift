// Draws the app icon: swift packaging/icon.swift OUTPUT-FOLDER
import AppKit

let out = URL(filePath: CommandLine.arguments[1])

func color(_ hex: UInt32, _ a: CGFloat = 1) -> CGColor {
    CGColor(srgbRed: CGFloat(hex >> 16 & 255) / 255, green: CGFloat(hex >> 8 & 255) / 255, blue: CGFloat(hex & 255) / 255, alpha: a)
}

/// inset leaves the margin macOS icons have; Windows icons fill the square.
func draw(_ size: Int, inset: CGFloat, off: Bool) -> Data {
    let c = CGContext(data: nil, width: size, height: size, bitsPerComponent: 8, bytesPerRow: 0,
        space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
    let s = CGFloat(size)
    let r = CGRect(x: 0, y: 0, width: s, height: s).insetBy(dx: s * inset, dy: s * inset)
    let w = r.width
    let outline = CGPath(roundedRect: r, cornerWidth: w * 0.225, cornerHeight: w * 0.225, transform: nil)
    c.addPath(outline)
    c.clip()
    // Two computers, one surface.
    let left = off ? [color(0x8E939C), color(0x6F747D)] : [color(0x3B4252), color(0x1F2430)]
    let right = off ? [color(0xB4B8BF), color(0x969BA3)] : [color(0x4EA1FF), color(0x0A63E0)]
    let seam = r.midX
    for (rect, colors) in [
        (CGRect(x: r.minX, y: r.minY, width: seam - r.minX, height: w), left),
        (CGRect(x: seam, y: r.minY, width: r.maxX - seam, height: w), right),
    ] {
        c.saveGState()
        c.clip(to: rect)
        c.drawLinearGradient(CGGradient(colorsSpace: nil, colors: colors as CFArray, locations: nil)!,
            start: CGPoint(x: 0, y: r.maxY), end: CGPoint(x: 0, y: r.minY), options: [])
        c.restoreGState()
    }
    // A pointer crossing the seam.
    let p: [(CGFloat, CGFloat)] = [(0, 0), (0, -0.50), (0.118, -0.395), (0.198, -0.575), (0.287, -0.535), (0.208, -0.362), (0.362, -0.362)]
    let origin = CGPoint(x: seam - w * 0.155, y: r.midY + w * 0.285)
    let path = CGMutablePath()
    path.addLines(between: p.map { CGPoint(x: origin.x + $0.0 * w, y: origin.y + $0.1 * w) })
    path.closeSubpath()
    c.setShadow(offset: CGSize(width: 0, height: -w * 0.012), blur: w * 0.04, color: color(0x000000, 0.35))
    c.setLineJoin(.round)
    c.setLineWidth(w * 0.035)
    c.setFillColor(color(0xFFFFFF))
    c.setStrokeColor(color(0xFFFFFF))
    c.addPath(path)
    c.drawPath(using: .fillStroke)
    return NSBitmapImageRep(cgImage: c.makeImage()!).representation(using: .png, properties: [:])!
}

let set = out.appending(path: "Seam.iconset")
try FileManager.default.createDirectory(at: set, withIntermediateDirectories: true)
for n in [16, 32, 128, 256, 512] {
    try draw(n, inset: 0.098, off: false).write(to: set.appending(path: "icon_\(n)x\(n).png"))
    try draw(n * 2, inset: 0.098, off: false).write(to: set.appending(path: "icon_\(n)x\(n)@2x.png"))
}
for n in [16, 20, 24, 32, 40, 48, 64, 256] {
    try draw(n, inset: 0, off: false).write(to: out.appending(path: "on-\(n).png"))
    try draw(n, inset: 0, off: true).write(to: out.appending(path: "off-\(n).png"))
}
