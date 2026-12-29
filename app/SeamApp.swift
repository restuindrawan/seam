import SwiftUI

@main
struct SeamApp: App {
    @NSApplicationDelegateAdaptor private var delegate: AppDelegate

    var body: some Scene {
        MenuBarExtra {
            PanelView(seam: .shared, finishSetup: delegate.showSetup)
        } label: {
            MenuBarIcon(seam: .shared)
        }
        .menuBarExtraStyle(.window)

        Settings {
            SettingsView(seam: .shared)
        }
    }
}

private struct MenuBarIcon: View {
    var seam: Seam
    @Environment(\.openSettings) private var openSettings

    var body: some View {
        Image(systemName: symbol)
            .accessibilityLabel("Seam, \(seam.state.summary)")
            .onAppear { AppDelegate.openSettings = openSettings }
    }

    private var symbol: String {
        let state = seam.state
        return if state.warning != nil {
            "exclamationmark.triangle"
        } else if !state.connected {
            "rectangle.split.2x1"
        } else if state.pointer == .pc {
            "rectangle.righthalf.filled"
        } else {
            "rectangle.lefthalf.filled"
        }
    }
}
