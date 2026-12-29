import SwiftUI

/// What clicking the menu bar icon shows.
struct PanelView: View {
    @Bindable var seam: Seam
    var openSetup: () -> Void
    @State private var showsMore = false

    private var state: SeamState { seam.state }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            ScreensView(state: state)
            status
            Divider()
            hostPicker
            Divider()
            toggles
            Divider()
            more
            footer
        }
        .padding(14)
        .frame(width: 320)
        .tint(.accentColor)
    }

    // MARK: Status

    @ViewBuilder private var status: some View {
        if !state.permission {
            notice("Seam needs permission to use the keyboard and mouse.", "Set Up…", openSetup)
        } else if state.peers.isEmpty {
            notice("No PC is paired yet.", "Set Up…", openSetup)
        } else if state.secureInput {
            notice("A password field on this Mac is keeping the keyboard. Click somewhere else on the Mac.")
        } else if state.problem == "version" {
            notice("The PC runs a different version of Seam. Update both computers.")
        } else if state.clipBlocked && state.clipboard {
            notice("Copies from this Mac cannot reach the PC until you allow Seam to paste.", "Allow…") {
                seam.openClipboardSettings()
            }
        } else {
            Label {
                Text(state.connected ? "Connected to \(state.peer)" : "Looking for \(state.peer)…")
            } icon: {
                Circle().fill(state.connected ? Color.green : .secondary).frame(width: 8, height: 8)
            }
            .font(.callout)
        }
    }

    private func notice(_ text: String, _ button: String? = nil, _ action: @escaping () -> Void = {}) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(.orange)
            Text(text).font(.callout).fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
            if let button { Button(button, action: action).controlSize(.small) }
        }
    }

    // MARK: Keyboard and mouse

    private var hostPicker: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text("Keyboard and mouse").font(.headline)
            Picker("Use the ones connected to", selection: Binding(
                get: { state.host },
                set: { seam.set("host", $0.rawValue) }
            )) {
                Text("This Mac").tag(SeamState.Computer.mac)
                Text("The PC").tag(SeamState.Computer.pc)
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .accessibilityLabel("Use the keyboard and mouse connected to")

            if state.host == .pc {
                caption("The PC’s keyboard and mouse control both. Push the pointer past the left edge of the PC to come here.")
            } else {
                ForEach(state.devices) { device in
                    row(device.name, symbol: device.symbol, isOn: Binding(
                        get: { device.shared },
                        set: { seam.set($0 ? "shareDevice" : "keepDevice", device.id) }
                    ))
                }
                caption(state.devices.isEmpty
                    ? "No keyboard or mouse is connected to this Mac."
                    : "Turned off, a device only ever controls this Mac.")
            }
        }
    }

    // MARK: Options

    private var toggles: some View {
        VStack(alignment: .leading, spacing: 10) {
            row("Share copy and paste", symbol: "doc.on.clipboard", isOn: Binding(
                get: { state.clipboard }, set: { seam.set("clipboard", $0) }))
            row("Open at login", symbol: "power", isOn: $seam.opensAtLogin)
        }
    }

    private func row(_ title: String, symbol: String, isOn: Binding<Bool>) -> some View {
        HStack(spacing: 8) {
            Image(systemName: symbol).foregroundStyle(.secondary).frame(width: 20)
            Text(title).lineLimit(1)
            Spacer()
            Toggle(title, isOn: isOn).toggleStyle(.switch).controlSize(.mini).labelsHidden()
        }
    }

    private func caption(_ text: String) -> some View {
        Text(text).font(.caption).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
    }

    // MARK: More

    private var more: some View {
        VStack(alignment: .leading, spacing: 12) {
            Button {
                showsMore.toggle()
            } label: {
                HStack {
                    Text("Speed, keys and paired PCs")
                    Spacer()
                    Image(systemName: "chevron.right")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.secondary)
                        .rotationEffect(.degrees(showsMore ? 90 : 0))
                }
                .contentShape(.rect)
            }
            .buttonStyle(.plain)

            if showsMore {
                Grid(alignment: .leading, horizontalSpacing: 10, verticalSpacing: 8) {
                    speed("Pointer", "pointerSpeed", state.pointerSpeed)
                    speed("Scrolling", "scrollSpeed", state.scrollSpeed)
                    modifier("⌘ Command", state.command) { seam.setModifiers(command: $0) }
                    modifier("⌥ Option", state.option) { seam.setModifiers(option: $0) }
                    modifier("⌃ Control", state.control) { seam.setModifiers(control: $0) }
                }
                ForEach(state.peers) { peer in
                    HStack(spacing: 8) {
                        Image(systemName: "display").foregroundStyle(.secondary).frame(width: 20)
                        Text(peer.name).lineLimit(1)
                        Spacer()
                        Button("Forget") { seam.set("forget", peer.id) }.controlSize(.small)
                    }
                }
                Button("Connect a PC…", action: openSetup).controlSize(.small)
            }
        }
    }

    private func speed(_ title: String, _ key: String, _ value: Double) -> some View {
        GridRow {
            Text(title)
            SpeedSlider(title: title, value: value) { seam.set(key, $0) }
        }
    }

    private func modifier(_ title: String, _ value: String, set: @escaping (String) -> Void) -> some View {
        GridRow {
            Text(title)
            Picker("\(title) in Windows", selection: Binding(get: { value }, set: { set($0) })) {
                Text("Ctrl").tag("ctrl")
                Text("Alt").tag("alt")
                Text("Windows key").tag("win")
            }
            .labelsHidden()
            .controlSize(.small)
        }
    }

    // MARK: Footer

    private var footer: some View {
        HStack {
            Text("⌃⌥⌘ ← → switches")
                .help("Hold Control, Option and Command, then press the left or right arrow to switch computers.")
            Spacer()
            Button("Quit Seam") { NSApp.terminate(nil) }.buttonStyle(.link).keyboardShortcut("q")
        }
        .font(.caption)
        .foregroundStyle(.secondary)
    }
}

/// Applies the speed when let go, so that dragging it does not save the
/// settings dozens of times.
private struct SpeedSlider: View {
    var title: String
    var value: Double
    var set: (Double) -> Void
    @State private var dragged: Double?

    var body: some View {
        HStack(spacing: 8) {
            Slider(value: Binding(get: { dragged ?? abs(value) }, set: { dragged = $0 }), in: 0.25...3) {
                Text(title)
            } onEditingChanged: { editing in
                if !editing, let new = dragged {
                    set((value < 0 ? -new : new).rounded(toPlaces: 2))
                    dragged = nil
                }
            }
            .labelsHidden()
            .controlSize(.small)
            Text((dragged ?? abs(value)).formatted(.number.precision(.fractionLength(1))) + "×")
                .monospacedDigit()
                .foregroundStyle(.secondary)
                .frame(width: 34, alignment: .trailing)
        }
    }
}

extension Double {
    fileprivate func rounded(toPlaces n: Int) -> Double {
        let p = (0..<n).reduce(1.0) { p, _ in p * 10 }
        return (self * p).rounded() / p
    }
}
