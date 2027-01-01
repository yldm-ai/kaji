import AppKit
setvbuf(stdout, nil, _IONBF, 0)
final class V: NSTextView {
  override func acceptsFirstMouse(for e: NSEvent?) -> Bool { true }
  override func mouseDown(with e: NSEvent) {
    print("down clickCount=\(e.clickCount)")
    super.mouseDown(with: e)
    print("selected=\"\((string as NSString).substring(with: selectedRange()))\"")
  }
}
let app = NSApplication.shared
app.setActivationPolicy(.regular)
let h = NSScreen.screens[0].frame.height
let w = NSWindow(contentRect: NSRect(x: 300, y: h - 500, width: 600, height: 200), styleMask: [.borderless], backing: .buffered, defer: false)
let v = V(frame: NSRect(x: 0, y: 0, width: 600, height: 200))
v.font = .systemFont(ofSize: 40); v.string = "wonderful world"
w.contentView = v; w.level = .statusBar
w.orderFrontRegardless(); app.activate(ignoringOtherApps: true)
print("ready")
app.run()
