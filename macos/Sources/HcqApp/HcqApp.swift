import HcqKit
import SwiftUI

@main
struct HcqApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    private let env = AppEnvironment.shared

    var body: some Scene {
        Window("hcq", id: "main") {
            MainWindow()
                .environment(env)
        }
        .commands {
            CommandGroup(after: .appSettings) {
                Button("hcq serve を再起動") {
                    Task { await env.serve.restart() }
                }
                .disabled(env.isTerminating)
            }
        }
        Settings {
            SettingsView()
                .environment(env)
        }
    }
}
