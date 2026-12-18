// Render the existing Remote Screen mark at the sizes required by iconutil.
import AppKit

let directory = URL(fileURLWithPath: CommandLine.arguments[1])
let mark = NSImage(contentsOfFile: "web/icon.svg")!
for size in [16, 32, 128, 256, 512] {
    for scale in [1, 2] {
        let pixels = size * scale
        let bitmap = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: pixels, pixelsHigh: pixels,
            bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
            colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
        NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: bitmap)
        let unit = CGFloat(pixels) / 1024
        NSColor(red: 248/255, green: 247/255, blue: 244/255, alpha: 1).setFill()
        NSBezierPath(roundedRect: NSRect(x: 100*unit, y: 100*unit, width: 824*unit, height: 824*unit),
                     xRadius: 185*unit, yRadius: 185*unit).fill()
        mark.draw(in: NSRect(x: 176*unit, y: 176*unit, width: 672*unit, height: 672*unit))
        NSGraphicsContext.current = nil
        let name = "icon_\(size)x\(size)" + (scale == 2 ? "@2x" : "") + ".png"
        try bitmap.representation(using: .png, properties: [:])!.write(to: directory.appendingPathComponent(name))
    }
}
