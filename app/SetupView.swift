import SwiftUI

/// Shown until this Mac has permission and a PC.
struct SetupView: View {
    var seam: Seam
    var close: () -> Void

    private var state: SeamState { seam.state }

    var body: some View {
        VStack(spacing: 0) {
            Image(nsImage: NSApp.applicationIconImage).resizable().frame(width: 72, height: 72)
            Text(state.needsSetup ? "Set Up Seam" : "Seam Is Ready")
                .font(.title.bold())
                .padding(.top, 8)
            Text(state.needsSetup
                ? "Use one keyboard and mouse for your Mac and your PC."
                : "Push the pointer past the right edge of the screen to move it to \(state.pcName). Seam is in the menu bar.")
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.top, 4)
                .padding(.horizontal, 40)

            Form {
                step("Allow Accessibility access", "Seam uses it to follow the keyboard and mouse.",
                    symbol: "accessibility", isDone: state.permission) {
                    Button("Open System Settings") { seam.openAccessibilitySettings() }
                }
                step(state.peers.isEmpty ? "Open Seam on your PC" : "Paired with \(state.pcName)",
                    state.peers.isEmpty
                        ? "It finds this Mac if both are on the same network." : "The two computers remember each other.",
                    symbol: "pc", isDone: !state.peers.isEmpty) {
                    if state.permission {
                        ProgressView().controlSize(.small).accessibilityLabel("Waiting for the PC")
                    }
                }
            }
            .formStyle(.grouped)
            .scrollDisabled(true)

            HStack {
                if state.peers.isEmpty, let url = Seam.downloads {
                    Link("Get Seam for Windows", destination: url)
                }
                Spacer()
                Button("Done", action: close)
                    .buttonStyle(.borderedProminent)
                    .keyboardShortcut(.defaultAction)
                    .disabled(state.needsSetup)
            }
            .controlSize(.large)
            .padding(.horizontal, 20)
            .padding(.bottom, 20)
        }
        .padding(.top, 36)
        .frame(width: 480)
        .fixedSize(horizontal: false, vertical: true)
    }

    private func step(
        _ title: String, _ detail: String, symbol: String, isDone: Bool, @ViewBuilder control: () -> some View
    ) -> some View {
        LabeledContent {
            if isDone {
                Image(systemName: "checkmark.circle.fill")
                    .font(.title3).foregroundStyle(.green).accessibilityLabel("Done")
            } else {
                control()
            }
        } label: {
            Label {
                Text(title)
                Text(detail)
            } icon: {
                RowIcon(symbol)
            }
        }
    }
}
