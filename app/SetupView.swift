import SwiftUI

/// Shown until this Mac has permission and a PC, and whenever a PC wants to pair.
struct SetupView: View {
    var seam: Seam
    var close: () -> Void

    private var state: SeamState { seam.state }

    var body: some View {
        VStack(spacing: 20) {
            if let failure = seam.failure {
                message("exclamationmark.triangle.fill", "Seam cannot start", failure)
                Button("Quit Seam") { NSApp.terminate(nil) }.controlSize(.large)
            } else if let prompt = state.prompt {
                pairing(prompt)
            } else {
                steps
            }
        }
        .padding(28)
        .frame(width: 440)
        .fixedSize(horizontal: false, vertical: true)
    }

    // MARK: Pairing

    @ViewBuilder private func pairing(_ prompt: SeamState.Prompt) -> some View {
        message("display.2", "Does \(prompt.name) show this number?",
            "If they match, choose Allow here and Connect on the PC.")
        Text(prompt.number)
            .font(.system(size: 52, weight: .semibold, design: .rounded))
            .monospacedDigit()
            .padding(.vertical, 14)
            .frame(maxWidth: .infinity)
            .background(.quaternary.opacity(0.5), in: .rect(cornerRadius: 14))
            .accessibilityLabel(prompt.number.map(String.init).joined(separator: " "))
        if prompt.answered {
            HStack(spacing: 8) {
                ProgressView().controlSize(.small)
                Text("Now choose Connect on the PC").foregroundStyle(.secondary)
            }
            .frame(height: 30)
        } else {
            HStack(spacing: 12) {
                Button("Don’t Allow") { seam.set("decline", prompt.number) }
                Button("Allow") { seam.set("accept", prompt.number) }.buttonStyle(.borderedProminent)
            }
            .controlSize(.large)
            .frame(height: 30)
        }
    }

    // MARK: Steps

    @ViewBuilder private var steps: some View {
        let done = !state.needsSetup && !state.open
        if done {
            message("checkmark.circle.fill", "Seam is ready",
                "Push the pointer past the right edge of the Mac and it continues on \(state.peer.isEmpty ? "the PC" : state.peer). You find Seam in the menu bar.")
            Button("Done", action: close).buttonStyle(.borderedProminent).controlSize(.large)
        } else {
            message("rectangle.split.2x1.fill", "Set up Seam", "One keyboard and mouse for your Mac and your PC.")
            VStack(alignment: .leading, spacing: 16) {
                step(1, done: state.permission, "Allow Seam to use the keyboard and mouse",
                    "In System Settings, turn on Seam under Accessibility.") {
                    if !state.permission {
                        Button("Open System Settings") { seam.openAccessibilitySettings() }
                    }
                }
                step(2, done: !state.peers.isEmpty && !state.open, "Open Seam on your PC",
                    "Both computers have to be on the same network. They find each other, and a number to compare appears here.") {
                    HStack(spacing: 12) {
                        if state.open {
                            ProgressView().controlSize(.small)
                            Text("Waiting for a PC…").foregroundStyle(.secondary)
                        } else if !state.peers.isEmpty || state.prompt == nil {
                            Button("Wait for a PC") { seam.set("open", true) }
                        }
                        Spacer(minLength: 0)
                        if let url = URL(string: "https://github.com/restuindrawan/seam/releases") {
                            Link("Get Seam for Windows", destination: url)
                        }
                    }
                    .font(.callout)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    private func message(_ symbol: String, _ title: String, _ text: String) -> some View {
        VStack(spacing: 8) {
            Image(systemName: symbol).font(.system(size: 34)).foregroundStyle(.tint).frame(height: 42)
            Text(title).font(.title2.weight(.semibold)).multilineTextAlignment(.center)
            Text(text).foregroundStyle(.secondary).multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private func step(
        _ number: Int, done: Bool, _ title: String, _ text: String, @ViewBuilder action: () -> some View
    ) -> some View {
        HStack(alignment: .top, spacing: 12) {
            Image(systemName: done ? "checkmark.circle.fill" : "\(number).circle")
                .font(.title2)
                .foregroundStyle(done ? AnyShapeStyle(.green) : AnyShapeStyle(.tint))
                .accessibilityLabel(done ? "Done" : "Step \(number)")
            VStack(alignment: .leading, spacing: 6) {
                Text(title).fontWeight(.medium)
                if !done {
                    Text(text).font(.callout).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                    action()
                }
            }
        }
    }
}
