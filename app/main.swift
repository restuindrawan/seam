import AppKit
import SwiftUI

final class AppDelegate: NSObject, NSApplicationDelegate {
    private let seam = Seam.shared
    private let popover = NSPopover()
    private var item: NSStatusItem?
    private var setup: NSWindow?
    private var promptShown: String?

    func applicationDidFinishLaunching(_ notification: Notification) {
        let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.squareLength)
        item.button?.target = self
        item.button?.action = #selector(togglePanel)
        self.item = item

        popover.behavior = .transient
        let panel = NSHostingController(rootView: PanelView(seam: seam) { [weak self] in self?.connectPC() })
        panel.sizingOptions = .preferredContentSize
        popover.contentViewController = panel

        // Without this macOS slows down background apps, and the pointer with them.
        activity = ProcessInfo.processInfo.beginActivity(
            options: [.userInitiatedAllowingIdleSystemSleep, .latencyCritical],
            reason: "Sharing the keyboard and mouse")

        seam.onChange = { [weak self] in self?.update() }
        seam.start()
        update()
        if seam.failure != nil || seam.state.needsSetup { showSetup() }
    }

    private var activity: (any NSObjectProtocol)?

    /// Opening Seam again is how to find it when the menu bar is hidden.
    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows: Bool) -> Bool {
        if seam.failure != nil || seam.state.needsSetup { showSetup() } else { showPanel() }
        return false
    }

    private func update() {
        let state = seam.state
        let (symbol, text): (String, String) =
            if !state.permission || state.secureInput || seam.failure != nil {
                ("exclamationmark.triangle", "Seam needs your attention")
            } else if !state.connected {
                ("rectangle.split.2x1", "Seam: no PC connected")
            } else if state.pointer == .pc {
                ("rectangle.righthalf.filled", "Seam: the pointer is on \(state.peer)")
            } else {
                ("rectangle.lefthalf.filled", "Seam: connected to \(state.peer)")
            }
        item?.button?.image = NSImage(systemSymbolName: symbol, accessibilityDescription: text)
        item?.button?.toolTip = text

        // A PC wants to pair: show the number, but do not take the keyboard away
        // from whatever is being typed, or a stray Return could answer.
        if let number = state.prompt?.number, number != promptShown {
            popover.performClose(nil)
            showSetup(takeFocus: false)
        }
        promptShown = state.prompt?.number
    }

    @objc private func togglePanel() {
        if popover.isShown { popover.performClose(nil) } else { showPanel() }
    }

    private func showPanel() {
        guard let button = item?.button else { return }
        NSApp.activate()
        // Sized after it opens, a popover grows upwards, off the screen.
        if let view = popover.contentViewController?.view { popover.contentSize = view.fittingSize }
        popover.show(relativeTo: button.bounds, of: button, preferredEdge: .minY)
        popover.contentViewController?.view.window?.makeKey()
    }

    private func connectPC() {
        popover.performClose(nil)
        if seam.state.permission { seam.set("open", true) }
        showSetup()
    }

    private func showSetup(takeFocus: Bool = true) {
        let window = setup ?? makeSetupWindow()
        setup = window
        if !window.isVisible {
            // Its size is not known until SwiftUI has laid it out.
            if let view = window.contentView { window.setContentSize(view.fittingSize) }
            window.center()
        }
        window.level = takeFocus ? .normal : .floating
        if takeFocus {
            NSApp.activate()
            window.makeKeyAndOrderFront(nil)
        } else {
            window.orderFrontRegardless()
        }
    }

    private func makeSetupWindow() -> NSWindow {
        let window = NSWindow(contentViewController: NSHostingController(
            rootView: SetupView(seam: seam) { [weak self] in self?.setup?.close() }))
        window.title = "Seam"
        window.styleMask = [.titled, .closable, .fullSizeContentView]
        window.titlebarAppearsTransparent = true
        window.titleVisibility = .hidden
        window.isMovableByWindowBackground = true
        window.isReleasedWhenClosed = false
        return window
    }
}

let delegate = AppDelegate()
NSApplication.shared.delegate = delegate
NSApplication.shared.setActivationPolicy(.accessory)
NSApplication.shared.run()
