import SwiftUI

/// What clicking the menu bar icon shows. It is laid out like the panels of
/// macOS itself, such as Sound and Wi-Fi; everything that is not needed every
/// day is in Settings.
struct PanelView: View {
    var seam: Seam
    var finishSetup: () -> Void
    @Environment(\.dismiss) private var dismiss

    private var state: SeamState { seam.state }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: 1) {
                Text("Seam").font(.headline)
                Text(state.summary).font(.subheadline).foregroundStyle(.secondary)
            }
            .padding(.horizontal, 14)

            if let warning = state.warning {
                Label {
                    Text(warning).fixedSize(horizontal: false, vertical: true)
                } icon: {
                    Image(systemName: "exclamationmark.triangle.fill").symbolRenderingMode(.multicolor)
                }
                .font(.subheadline)
                .padding(.horizontal, 14)
                .padding(.top, 8)
            }
            if state.needsSetup {
                PanelButton(title: "Finish Setting Up…") {
                    dismiss()
                    finishSetup()
                }
                .padding(.top, 4)
            }

            if !state.needsSetup { controls }

            separator
            PanelButton(title: "Seam Settings…") {
                dismiss()
                AppDelegate.showSettings()
            }
            .keyboardShortcut(",")
            PanelButton(title: "Quit Seam") { NSApp.terminate(nil) }
                .keyboardShortcut("q")
        }
        .padding(.top, 12)
        .padding(.bottom, 6)
        .frame(width: 290)
    }

    @ViewBuilder private var controls: some View {
        separator
        header("Keyboard and Mouse")
        HostRow(name: "This Mac", symbol: "desktopcomputer", isSelected: state.host == .mac) {
            seam.set("host", "mac")
        }
        HostRow(name: state.pcName, symbol: "pc", isSelected: state.host == .pc) {
            seam.set("host", "pc")
        }

        if state.host == .mac, !state.devices.isEmpty {
            separator
            header("Shared Devices")
            ForEach(state.devices) { device in
                SwitchRow(title: device.name, symbol: device.symbol, isOn: seam.sharing(device))
            }
        }

        separator
        SwitchRow(title: "Share Clipboard", symbol: "doc.on.clipboard", isOn: seam.binding(\.clipboard, "clipboard"))
    }

    private var separator: some View {
        Divider().padding(.horizontal, 14).padding(.vertical, 6)
    }

    private func header(_ title: String) -> some View {
        Text(title)
            .font(.subheadline.weight(.semibold))
            .foregroundStyle(.secondary)
            .padding(.horizontal, 14)
            .padding(.bottom, 2)
            .accessibilityAddTraits(.isHeader)
    }
}

/// One of a few choices, like an output in the Sound panel.
private struct HostRow: View {
    var name: String
    var symbol: String
    var isSelected: Bool
    var select: () -> Void

    var body: some View {
        Button(action: select) {
            HStack(spacing: 8) {
                Image(systemName: symbol)
                    .font(.system(size: 12, weight: .medium))
                    .foregroundStyle(isSelected ? AnyShapeStyle(.white) : AnyShapeStyle(.primary))
                    .frame(width: 26, height: 26)
                    .background(isSelected ? AnyShapeStyle(.tint) : AnyShapeStyle(.quaternary), in: .circle)
                Text(name).lineLimit(1).truncationMode(.middle)
                Spacer(minLength: 0)
                if isSelected { Image(systemName: "checkmark").fontWeight(.semibold).foregroundStyle(.secondary) }
            }
        }
        .buttonStyle(PanelRowStyle(verticalPadding: 3))
        .accessibilityAddTraits(isSelected ? .isSelected : [])
    }
}

private struct SwitchRow: View {
    var title: String
    var symbol: String
    @Binding var isOn: Bool

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: symbol).foregroundStyle(.secondary).frame(width: 26)
            Text(title).lineLimit(1)
            Spacer(minLength: 8)
            Toggle(title, isOn: $isOn).labelsHidden().toggleStyle(.switch).controlSize(.mini)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 4)
    }
}

private struct PanelButton: View {
    var title: String
    var action: () -> Void

    var body: some View {
        Button(action: action) { Text(title).frame(maxWidth: .infinity, alignment: .leading) }
            .buttonStyle(PanelRowStyle(verticalPadding: 4))
    }
}

/// Highlights the row under the pointer, as menus do.
private struct PanelRowStyle: ButtonStyle {
    var verticalPadding: CGFloat
    @State private var isHovered = false

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .padding(.horizontal, 8)
            .padding(.vertical, verticalPadding)
            .background(.quaternary.opacity(configuration.isPressed ? 1 : isHovered ? 0.7 : 0), in: .rect(cornerRadius: 6))
            .contentShape(.rect)
            .padding(.horizontal, 6)
            .onHover { isHovered = $0 }
    }
}
