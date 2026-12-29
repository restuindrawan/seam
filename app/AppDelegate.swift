import SwiftUI

final class AppDelegate: NSObject, NSApplicationDelegate {
    /// Only SwiftUI views can open the Settings scene, so one of them leaves this here.
    static var openSettings: OpenSettingsAction?

    private let seam = Seam.shared
    private var activity: (any NSObjectProtocol)?
    private var setup: NSWindow?
    private var pairing: PairingAlert?

    func applicationDidFinishLaunching(_ notification: Notification) {
        // Without this macOS slows down background apps, and the pointer with them.
        activity = ProcessInfo.processInfo.beginActivity(
            options: [.userInitiatedAllowingIdleSystemSleep, .latencyCritical],
            reason: "Sharing the keyboard and mouse")

        seam.onChange = { [weak self] in self?.updatePairing() }
        if let failure = seam.start() {
            let alert = NSAlert()
            alert.alertStyle = .critical
            alert.messageText = "Seam can’t start"
            alert.informativeText = failure
            alert.addButton(withTitle: "Quit")
            NSApp.activate()
            alert.runModal()
            NSApp.terminate(nil)
            return
        }
        updatePairing()
        if seam.state.needsSetup { showSetup() }
    }

    /// Opening Seam again is the way in when macOS hides its menu bar icon.
    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows: Bool) -> Bool {
        if seam.state.needsSetup { showSetup() } else { Self.showSettings() }
        return false
    }

    static func showSettings() {
        NSApp.activate()
        openSettings?()
    }

    func showSetup() {
        let window = setup ?? makeSetupWindow()
        setup = window
        if !window.isVisible {
            // Its size is not known until SwiftUI has laid it out.
            if let view = window.contentView { window.setContentSize(view.fittingSize) }
            window.center()
        }
        NSApp.activate()
        window.makeKeyAndOrderFront(nil)
    }

    private func makeSetupWindow() -> NSWindow {
        let window = NSWindow(contentViewController: NSHostingController(
            rootView: SetupView(seam: seam) { [weak self] in self?.setup?.close() }))
        window.title = "Set Up Seam"
        window.styleMask = [.titled, .closable, .fullSizeContentView]
        window.titlebarAppearsTransparent = true
        window.titleVisibility = .hidden
        window.isReleasedWhenClosed = false
        return window
    }

    private func updatePairing() {
        let prompt = seam.state.prompt
        if pairing?.number != prompt?.number {
            pairing?.close()
            pairing = prompt.map { PairingAlert($0, seam: seam) }
        }
        if let prompt { pairing?.update(prompt) }
    }
}

/// Asks whether the PC shows the same number. This is a normal alert, except that
/// it does not stop the rest of the app or take the keyboard away from whatever
/// is being typed, where a stray Return could answer it.
private final class PairingAlert: NSObject {
    let number: String
    private let seam: Seam
    private let alert = NSAlert()
    private var answered = false

    init(_ prompt: SeamState.Prompt, seam: Seam) {
        number = prompt.number
        self.seam = seam
        super.init()
        alert.messageText = "“\(prompt.name)” would like to connect to this Mac"
        alert.informativeText = "Choose Allow if the PC shows the same number."
        let label = NSTextField(labelWithString: number)
        label.font = .monospacedDigitSystemFont(ofSize: 34, weight: .semibold)
        label.alignment = .center
        label.setAccessibilityLabel(number.map(String.init).joined(separator: " "))
        label.sizeToFit()
        label.frame.size.width = 228
        alert.accessoryView = label
        for (title, action) in [("Allow", #selector(allow)), ("Don’t Allow", #selector(decline))] {
            let button = alert.addButton(withTitle: title)
            button.target = self
            button.action = action
        }
        alert.layout()
        alert.window.level = .floating
        alert.window.center()
        alert.window.orderFrontRegardless()
    }

    func update(_ prompt: SeamState.Prompt) {
        guard prompt.answered, !answered else { return }
        answered = true
        alert.informativeText = "Now choose Connect on the PC."
        alert.buttons[0].isEnabled = false
        alert.buttons[1].title = "Close"
        alert.layout()
    }

    func close() { alert.window.orderOut(nil) }

    @objc private func allow() { seam.set("accept", number) }

    @objc private func decline() {
        seam.set("decline", number)  // does nothing once it has been allowed
        close()
    }
}
