import AppKit
import Observation
import ServiceManagement

/// What the Go side reports. Field names match its JSON.
nonisolated struct SeamState: Decodable, Equatable {
    enum Computer: String, Decodable { case mac, pc }

    struct Prompt: Decodable, Equatable {
        var name: String
        var number: String
        var answered: Bool
    }

    struct Peer: Decodable, Equatable, Identifiable {
        var id: String
        var name: String
        var connected: Bool
    }

    struct Device: Decodable, Equatable, Identifiable {
        var id: String
        var name: String
        var kind: String
        var shared: Bool

        var symbol: String {
            switch kind {
            case "keyboard": "keyboard"
            case "trackpad": "rectangle.and.hand.point.up.left"
            case "combo": "keyboard.badge.ellipsis"
            default: "computermouse"
            }
        }
    }

    var name = "Mac"
    var connected = false
    var peer = ""
    /// Which computer the pointer is on.
    var pointer = Computer.mac
    var host = Computer.mac
    var problem = ""
    var prompt: Prompt?
    var open = false
    var peers: [Peer] = []
    var devices: [Device] = []
    var clipboard = true
    var pointerSpeed = 1.0
    var scrollSpeed = 1.0
    var command = "ctrl"
    var option = "alt"
    var control = "win"
    var permission = false
    var secureInput = false
    var clipBlocked = false

    var needsSetup: Bool { !permission || peers.isEmpty }
}

@Observable
final class Seam {
    static let shared = Seam()

    private(set) var state = SeamState()
    /// Set if Seam could not start at all.
    private(set) var failure: String?
    var onChange: () -> Void = {}

    func start() {
        // Called from Go on any thread.
        let changed: @convention(c) () -> Void = {
            Task { @MainActor in Seam.shared.refresh() }
        }
        if let message = SeamStart(changed) {
            failure = String(cString: message)
            free(message)
        } else {
            refresh()
        }
    }

    private func refresh() {
        guard let json = SeamStateJSON() else { return }
        defer { free(json) }
        let data = Data(bytes: json, count: strlen(json))
        guard let new = try? JSONDecoder().decode(SeamState.self, from: data), new != state else { return }
        state = new
        onChange()
    }

    func set(_ key: String, _ value: String) {
        key.withCString { k in
            value.withCString { v in
                SeamSet(UnsafeMutablePointer(mutating: k), UnsafeMutablePointer(mutating: v))
            }
        }
    }

    func set(_ key: String, _ value: Bool) { set(key, value ? "true" : "false") }
    func set(_ key: String, _ value: Double) { set(key, String(value)) }

    func setModifiers(command: String? = nil, option: String? = nil, control: String? = nil) {
        set("modifiers", [command ?? state.command, option ?? state.option, control ?? state.control].joined(separator: ","))
    }

    var opensAtLogin: Bool {
        get {
            access(keyPath: \.opensAtLogin)
            return SMAppService.mainApp.status == .enabled
        }
        set {
            withMutation(keyPath: \.opensAtLogin) {
                do {
                    if newValue { try SMAppService.mainApp.register() } else { try SMAppService.mainApp.unregister() }
                } catch {
                    // Usually turned off in System Settings, where only the person can turn it on.
                    SMAppService.openSystemSettingsLoginItems()
                }
            }
        }
    }

    // MARK: System Settings

    func openAccessibilitySettings() {
        set("askPermission", true)  // puts Seam on the list
        open("x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility")
    }

    func openClipboardSettings() {
        open("x-apple.systempreferences:com.apple.preference.security?Privacy_Pasteboard")
    }

    private func open(_ url: String) {
        if let url = URL(string: url) { NSWorkspace.shared.open(url) }
    }
}
