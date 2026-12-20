import AppKit

final class AppDelegate: NSObject, NSApplicationDelegate {
    func applicationDidFinishLaunching(_ notification: Notification) {
        Task { @MainActor in await AppEnvironment.shared.serve.start() }
    }

    // `hcq serve` が終わったのを確かめてから終了する。終わる前に抜けると、子が残るため
    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        let env = AppEnvironment.shared
        if env.isTerminating { return .terminateLater }
        Task { @MainActor in
            await env.terminate()
            sender.reply(toApplicationShouldTerminate: true)
        }
        return .terminateLater
    }
}
