import SwiftUI

struct SettingsView: View {
    var seam: Seam
    @AppStorage("settingsPane") private var pane = "general"

    var body: some View {
        TabView(selection: $pane) {
            GeneralPane(seam: seam).tabItem { Label("General", systemImage: "gearshape") }.tag("general")
            InputPane(seam: seam).tabItem { Label("Keyboard & Mouse", systemImage: "keyboard") }.tag("input")
            ComputersPane(seam: seam).tabItem { Label("Computers", systemImage: "display.2") }.tag("computers")
        }
        .formStyle(.grouped)
        .frame(width: 480)
        .fixedSize(horizontal: false, vertical: true)
    }
}

struct GeneralPane: View {
    @Bindable var seam: Seam

    var body: some View {
        Form {
            Section {
                Toggle("Open at login", isOn: $seam.opensAtLogin)
                Toggle(isOn: seam.binding(\.clipboard, "clipboard")) {
                    Text("Share clipboard")
                    Text("Copy text or an image on one computer and paste it on the other.")
                }
                if seam.state.clipBlocked, seam.state.clipboard {
                    LabeledContent("Pasting from other apps is not allowed") {
                        Button("Open System Settings") { seam.openClipboardSettings() }
                    }
                }
            }
            Section("Keyboard Shortcuts") {
                LabeledContent("Move the pointer to the PC", value: "⌃⌥⌘→")
                LabeledContent("Move the pointer to the Mac", value: "⌃⌥⌘←")
            }
            if !seam.state.permission {
                Section {
                    LabeledContent {
                        Button("Open System Settings") { seam.openAccessibilitySettings() }
                    } label: {
                        Text("Accessibility access is off")
                        Text("Seam needs it to use the keyboard and mouse.")
                    }
                }
            }
        }
    }
}

struct InputPane: View {
    var seam: Seam

    private var state: SeamState { seam.state }

    var body: some View {
        Form {
            Section {
                Picker("Use the keyboard and mouse of", selection: Binding(
                    get: { state.host }, set: { seam.set("host", $0.rawValue) }
                )) {
                    Text("This Mac").tag(SeamState.Computer.mac)
                    Text(state.pcName).tag(SeamState.Computer.pc)
                }
                .pickerStyle(.radioGroup)
            }

            if state.host == .mac {
                Section {
                    if state.devices.isEmpty {
                        Text("No keyboard or mouse is connected.").foregroundStyle(.secondary)
                    }
                    ForEach(state.devices) { device in
                        Toggle(isOn: seam.sharing(device)) {
                            Label { Text(device.name) } icon: { RowIcon(device.symbol) }
                        }
                    }
                } header: {
                    Text("Shared Devices")
                } footer: {
                    Text("Devices that are turned off only control this Mac.").font(.subheadline).foregroundStyle(.secondary)
                }
            }

            Section(state.host == .mac ? "On the PC" : "On This Mac") {
                SpeedSlider(title: "Pointer speed", value: state.pointerSpeed) { seam.set("pointerSpeed", $0) }
                SpeedSlider(title: "Scrolling speed", value: state.scrollSpeed) { seam.set("scrollSpeed", $0) }
            }

            Section {
                key("Command (⌘) key", state.command) { seam.setModifiers(command: $0) }
                key("Option (⌥) key", state.option) { seam.setModifiers(option: $0) }
                key("Control (⌃) key", state.control) { seam.setModifiers(control: $0) }
            } header: {
                Text("Modifier Keys")
            } footer: {
                Text("What each key does on the PC. On a PC keyboard it works the other way round.")
                    .font(.subheadline).foregroundStyle(.secondary)
            }
        }
    }

    private func key(_ title: String, _ value: String, set: @escaping (String) -> Void) -> some View {
        Picker(title, selection: Binding(get: { value }, set: { set($0) })) {
            Text("Ctrl").tag("ctrl")
            Text("Alt").tag("alt")
            Text("Windows").tag("win")
        }
    }
}

/// Applies the speed when let go, so that dragging does not save it dozens of times.
private struct SpeedSlider: View {
    var title: String
    var value: Double
    var set: (Double) -> Void
    @State private var dragged: Double?

    var body: some View {
        // The scrolling speed is negative for the other direction.
        Slider(value: Binding(get: { dragged ?? abs(value) }, set: { dragged = $0 }), in: 0.25...3, step: 0.25) {
            Text(title)
        } minimumValueLabel: {
            Text("Slow").font(.subheadline).foregroundStyle(.secondary)
        } maximumValueLabel: {
            Text("Fast").font(.subheadline).foregroundStyle(.secondary)
        } onEditingChanged: { editing in
            if !editing, let new = dragged {
                set(value < 0 ? -new : new)
                dragged = nil
            }
        }
    }
}

struct ComputersPane: View {
    var seam: Seam
    @State private var forgetting: SeamState.Peer?

    private var state: SeamState { seam.state }

    var body: some View {
        Form {
            Section {
                if state.peers.isEmpty {
                    Text("No PC is paired with this Mac.").foregroundStyle(.secondary)
                }
                ForEach(state.peers) { peer in
                    LabeledContent {
                        Button("Forget…") { forgetting = peer }
                    } label: {
                        Label {
                            Text(peer.name)
                            Text(peer.connected ? "Connected" : "Not connected")
                        } icon: {
                            RowIcon("pc")
                        }
                    }
                }
            } footer: {
                footer
            }
        }
        .alert("Forget “\(forgetting?.name ?? "")”?", isPresented: Binding(
            get: { forgetting != nil }, set: { if !$0 { forgetting = nil } }
        ), presenting: forgetting) { peer in
            Button("Forget") { seam.set("forget", peer.id) }
            Button("Cancel", role: .cancel) {}
        } message: { _ in
            Text("To use it again, you have to pair the two computers again.")
        }
    }

    private var footer: some View {
        HStack(spacing: 8) {
            if state.open {
                ProgressView().controlSize(.small)
                Text("Open Seam on the PC to connect it.").foregroundStyle(.secondary)
            } else if let url = Seam.downloads {
                Link("Get Seam for Windows", destination: url)
            }
            Spacer()
            if !state.open {
                Button("Connect a PC…") { seam.set("open", true) }.disabled(!state.permission)
            } else if !state.peers.isEmpty {  // without any PC, Seam always waits for one
                Button("Cancel") { seam.set("open", false) }
            }
        }
        .font(.body)
        .padding(.top, 4)
    }
}

/// Symbols have different widths; this lines up the text next to them.
struct RowIcon: View {
    var symbol: String

    init(_ symbol: String) { self.symbol = symbol }

    var body: some View { Image(systemName: symbol).frame(width: 22) }
}
