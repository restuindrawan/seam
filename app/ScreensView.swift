import SwiftUI

/// The ultrawide as two halves, showing which computer has the pointer.
struct ScreensView: View {
    var state: SeamState
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        HStack(spacing: 3) {
            screen(.mac, name: "This Mac", symbol: "apple.logo", present: true)
            screen(.pc, name: state.peer.isEmpty ? "PC" : state.peer, symbol: "display", present: state.connected)
        }
        .overlay { pointer }
        .padding(4)
        .background(.quaternary.opacity(0.6), in: .rect(cornerRadius: 12))
        .overlay { RoundedRectangle(cornerRadius: 12).strokeBorder(.separator) }
        .frame(height: 104)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(summary)
    }

    private func screen(_ which: SeamState.Computer, name: String, symbol: String, present: Bool) -> some View {
        let active = state.pointer == which && present
        return VStack(spacing: 5) {
            Image(systemName: symbol)
                .font(.title3)
                .frame(height: 20)
            Text(name)
                .font(.callout.weight(.medium))
                .lineLimit(1)
                .truncationMode(.middle)
            Label("Keyboard and mouse", systemImage: "keyboard")
                .labelStyle(.iconOnly)
                .font(.caption)
                .opacity(state.host == which ? 0.75 : 0)
        }
        .foregroundStyle(active ? AnyShapeStyle(.primary) : AnyShapeStyle(.secondary))
        .opacity(present ? 1 : 0.55)
        .padding(.horizontal, 10)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background {
            let shape = UnevenRoundedRectangle(cornerRadii: which == .mac
                ? .init(topLeading: 9, bottomLeading: 9, bottomTrailing: 2, topTrailing: 2)
                : .init(topLeading: 2, bottomLeading: 2, bottomTrailing: 9, topTrailing: 9))
            if present {
                shape.fill(active ? AnyShapeStyle(.tint.opacity(0.22)) : AnyShapeStyle(.background.opacity(0.5)))
            } else {
                shape.strokeBorder(.tertiary, style: .init(lineWidth: 1, dash: [4, 3]))
            }
        }
    }

    /// Sits near the seam, on the side that has the pointer.
    private var pointer: some View {
        Image(systemName: "cursorarrow")
            .font(.system(size: 15, weight: .semibold))
            .foregroundStyle(.tint)
            .offset(x: state.pointer == .pc && state.connected ? 20 : -20, y: 26)
            .animation(reduceMotion ? nil : .spring(duration: 0.3, bounce: 0), value: state.pointer)
            .opacity(state.connected ? 1 : 0)
    }

    private var summary: String {
        guard state.connected else { return "PC not connected" }
        let on = state.pointer == .pc ? state.peer : "this Mac"
        return "Connected to \(state.peer). The pointer is on \(on)."
    }
}
