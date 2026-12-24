import Foundation
import Testing
import os
@testable import HcqKit

@MainActor
@Suite(.timeLimit(.minutes(1))) struct ServeProcessTests {
    private let readyToken = "0123456789abcdef0123456789abcdef"

    private func fixture(_ name: String) throws -> String {
        let url = try #require(Bundle.module.url(forResource: name, withExtension: "sh", subdirectory: "Fixtures"))
        return url.path
    }

    private func make(_ name: String, startTimeout: Duration = .seconds(10), stopDeadline: Duration = .seconds(40)) throws -> ServeProcess {
        ServeProcess(settings: ServeSettings(hcqPath: try fixture(name), environmentOverrides: [:]),
                     healthCheck: { _ in },
                     startTimeout: startTimeout, stopDeadline: stopDeadline)
    }

    private func waitUntil(_ timeout: Duration, _ cond: @MainActor () -> Bool) async -> Bool {
        let deadline = ContinuousClock.now + timeout
        while ContinuousClock.now < deadline {
            if cond() { return true }
            try? await Task.sleep(for: .milliseconds(20))
        }
        return cond()
    }

    private func isGone(_ pid: Int32) -> Bool { kill(pid, 0) == -1 && errno == ESRCH }

    @Test func connectsOnReadyLine() async throws {
        let p = try make("fake-hcq-ready")
        await p.start()
        guard case .connected(let c) = p.state else { Issue.record("state = \(p.state)"); return }
        #expect(c.port == 52341)
        #expect(c.token == readyToken)
        #expect(c.generation == 1)
        #expect(await waitUntil(.seconds(2)) { p.stderrTail.contains("noise") })
        await p.stop()
    }

    @Test func silentTimesOut() async throws {
        let p = try make("fake-hcq-silent")
        let started = ContinuousClock.now
        await p.start()
        #expect(ContinuousClock.now - started < .seconds(12))
        guard case .failed(let msg) = p.state else { Issue.record("state = \(p.state)"); return }
        #expect(msg.contains("hcq serve を起動できない"))
        let pid = try #require(p.lastProcessIdentifier)
        #expect(isGone(pid))
    }

    @Test func crashRestartsOnce() async throws {
        let p = try make("fake-hcq-crash")
        await p.start()
        #expect(p.state == .connected(Connection(port: 52341, token: readyToken, generation: 1)))
        let failed = await waitUntil(.seconds(8)) {
            if case .failed = p.state { return true } else { return false }
        }
        #expect(failed)
        #expect(p.generation == 2)
        #expect(p.stderrTail.contains("boom"))
        // 失敗の後は自動で起動し直さない
        try await Task.sleep(for: .milliseconds(1500))
        #expect(p.generation == 2)
    }

    @Test func oldHcqFailureHintsAtReplacing() async throws {
        let p = try make("fake-hcq-old")
        await p.start()
        guard case .failed(let msg) = p.state else { Issue.record("state = \(p.state)"); return }
        #expect(msg.hasPrefix("hcq serve を起動できない: "))
        #expect(msg.contains("新しい hcq を入れてから"))
        #expect(p.stderrTail.contains("hcq: flag provided but not defined: -app"))
        #expect(p.stderrTail.contains("  -port int"))
    }

    @Test func retryDropsPreviousStderr() async throws {
        let p = try make("fake-hcq-old")
        await p.start()
        #expect(p.stderrTail.contains("  -port int"))
        p.settings = ServeSettings(hcqPath: try fixture("fake-hcq-ready"), environmentOverrides: [:])
        await p.restart()
        guard case .connected = p.state else { Issue.record("state = \(p.state)"); return }
        #expect(!p.stderrTail.contains("  -port int"))
        #expect(!p.stderrTail.contains("hcq: flag provided but not defined: -app"))
        await p.stop()
    }

    @Test func retryThatFailsBeforeSpawnDropsPreviousStderr() async throws {
        let p = try make("fake-hcq-old")
        await p.start()
        #expect(!p.stderrTail.isEmpty)
        p.settings = ServeSettings(hcqPath: "/nonexistent/hcq", environmentOverrides: [:])
        await p.restart()
        guard case .failed(let msg) = p.state else { Issue.record("state = \(p.state)"); return }
        #expect(msg.contains("hcq が見つからない"))
        #expect(p.stderrTail.isEmpty)
    }

    @Test func protocolMismatchFailsImmediately() async throws {
        let p = try make("fake-hcq-protocol2")
        let started = ContinuousClock.now
        await p.start()
        #expect(ContinuousClock.now - started < .seconds(3))
        guard case .failed(let msg) = p.state else { Issue.record("state = \(p.state)"); return }
        #expect(msg.contains("hcq serve を起動できない: hcq とアプリの版が合わない（ready の protocol が 2）"))
        let pid = try #require(p.lastProcessIdentifier)
        #expect(isGone(pid))
    }

    @Test func stopClosesStdin() async throws {
        let p = try make("fake-hcq-ready")
        await p.start()
        let started = ContinuousClock.now
        await p.stop()
        #expect(ContinuousClock.now - started < .seconds(2))
        #expect(p.state == .stopped)
        #expect(!p.isWaitingForDeliveries)
        #expect(p.lastExit?.reason == .exit)
        #expect(p.lastExit?.status == 0)
    }

    @Test func stopKillsAfterDeadline() async throws {
        let p = try make("fake-hcq-slow-stop", stopDeadline: .seconds(2))
        await p.start()
        let started = ContinuousClock.now
        await p.stop()
        #expect(ContinuousClock.now - started < .seconds(3))
        #expect(p.state == .stopped)
        #expect(p.lastExit?.reason == .uncaughtSignal)
        #expect(p.lastExit?.status == SIGKILL)
        #expect(!p.isWaitingForDeliveries)
    }

    @Test func slowStopShowsWaitingFlag() async throws {
        let p = try make("fake-hcq-slow-stop", stopDeadline: .seconds(3))
        await p.start()
        let stopping = Task { await p.stop() }
        #expect(await waitUntil(.seconds(2)) { p.isWaitingForDeliveries })
        await stopping.value
        #expect(!p.isWaitingForDeliveries)
    }

    @Test func missingHcqFails() async throws {
        let p = ServeProcess(settings: ServeSettings(hcqPath: "/nonexistent/hcq", environmentOverrides: [:]),
                             healthCheck: { _ in })
        await p.start()
        guard case .failed(let msg) = p.state else { Issue.record("state = \(p.state)"); return }
        #expect(msg.contains("hcq が見つからない"))
    }

    @Test func healthCheckFailureIsStartFailure() async throws {
        struct Boom: Error {}
        let p = ServeProcess(settings: ServeSettings(hcqPath: try fixture("fake-hcq-ready"), environmentOverrides: [:]),
                             healthCheck: { _ in throw Boom() })
        await p.start()
        guard case .failed(let msg) = p.state else { Issue.record("state = \(p.state)"); return }
        #expect(msg.contains("hcq serve を起動できない"))
        #expect(!msg.contains(readyToken))
        let pid = try #require(p.lastProcessIdentifier)
        #expect(isGone(pid))
        #expect(p.generation == 1)
    }

    @Test func restartBumpsGeneration() async throws {
        let p = try make("fake-hcq-ready")
        await p.start()
        await p.restart()
        guard case .connected(let c) = p.state else { Issue.record("state = \(p.state)"); return }
        #expect(c.generation == 2)
        await p.stop()
    }

    @Test func exitDuringHealthCheckIsNotConnected() async throws {
        let checking = OSAllocatedUnfairLock(initialState: false)
        let p = ServeProcess(settings: ServeSettings(hcqPath: try fixture("fake-hcq-ready-exit"), environmentOverrides: [:]),
                             healthCheck: { _ in
                                 checking.withLock { $0 = true }
                                 try await Task.sleep(for: .milliseconds(500))
                             })
        let starting = Task { await p.start() }
        #expect(await waitUntil(.seconds(5)) { checking.withLock { $0 } })
        // メインアクターを塞ぎ、終了の通知を healthCheck の成功より先に処理させる
        usleep(1_200_000)
        await starting.value
        guard case .failed = p.state else { Issue.record("state = \(p.state)"); return }
        try await Task.sleep(for: .milliseconds(500))
        guard case .failed = p.state else { Issue.record("state = \(p.state)"); return }
        #expect(p.generation == 1)
    }

    @Test func stopDuringEnvironmentReadLeavesNoChild() async throws {
        let pidFile = FileManager.default.temporaryDirectory
            .appendingPathComponent("hcq-env-\(UUID().uuidString).pid")
        defer { try? FileManager.default.removeItem(at: pidFile) }
        let p = ServeProcess(settings: ServeSettings(hcqPath: nil, environmentOverrides: [:]), healthCheck: { _ in })
        p.shellExecutable = URL(fileURLWithPath: "/bin/sh")
        p.shellArguments = ["-c", "echo $$ > '\(pidFile.path)'; exec sleep 6"]
        let starting = Task { await p.start() }
        #expect(await waitUntil(.seconds(5)) { FileManager.default.fileExists(atPath: pidFile.path) })
        try await Task.sleep(for: .milliseconds(100))
        await p.stop()
        await starting.value
        #expect(p.state == .stopped)
        let pid = try #require(Int32(String(contentsOf: pidFile, encoding: .utf8).trimmingCharacters(in: .whitespacesAndNewlines)))
        #expect(isGone(pid))
    }

    @Test func staleLaunchEpochStartsNothing() async throws {
        let pidFile = FileManager.default.temporaryDirectory
            .appendingPathComponent("hcq-stale-\(UUID().uuidString).pid")
        defer { try? FileManager.default.removeItem(at: pidFile) }
        let p = ServeProcess(settings: ServeSettings(hcqPath: nil, environmentOverrides: [:]), healthCheck: { _ in })
        p.shellExecutable = URL(fileURLWithPath: "/bin/sh")
        p.shellArguments = ["-c", "echo $$ > '\(pidFile.path)'; echo no-marker"]
        // 現在の epoch（0）と違う epoch の launch は、シェルも hcq も起動しない
        await p.launch(epoch: 99)
        #expect(!FileManager.default.fileExists(atPath: pidFile.path))
        #expect(p.generation == 0)
    }

    @Test func staleStopDoesNotOverwriteNewerStart() async throws {
        let pidFile = FileManager.default.temporaryDirectory
            .appendingPathComponent("hcq-newer-\(UUID().uuidString).pid")
        defer { try? FileManager.default.removeItem(at: pidFile) }
        let p = ServeProcess(settings: ServeSettings(hcqPath: nil, environmentOverrides: [:]), healthCheck: { _ in })
        p.shellExecutable = URL(fileURLWithPath: "/bin/sh")
        p.shellArguments = ["-c", "echo $$ > '\(pidFile.path)'; exec sleep 6"]
        let starting = Task { await p.start() }
        #expect(await waitUntil(.seconds(5)) { FileManager.default.fileExists(atPath: pidFile.path) })
        try await Task.sleep(for: .milliseconds(100))
        // 環境変数の読み取り待ちの stop が 2 つ。片方は restart の中で、先に起き、新しい start を始める
        let firstStop = Task { await p.stop() }
        let restarting = Task { await p.restart() }
        #expect(await waitUntil(.seconds(5)) { p.state == .starting })
        try await Task.sleep(for: .milliseconds(300))
        #expect(p.state == .starting)
        await firstStop.value
        #expect(p.state == .starting)
        await p.stop()
        await restarting.value
        await starting.value
        #expect(p.state == .stopped)
    }

    @Test func stopDuringRestartWins() async throws {
        let p = try make("fake-hcq-ready")
        await p.start()
        let restarting = Task { await p.restart() }
        let stopping = Task { await p.stop() }
        await restarting.value
        await stopping.value
        #expect(p.state == .stopped)
        #expect(p.generation == 1)
        let pid = try #require(p.lastProcessIdentifier)
        #expect(isGone(pid))
    }

    @Test func environmentReadFailureMessage() async throws {
        let p = ServeProcess(settings: ServeSettings(hcqPath: nil, environmentOverrides: [:]), healthCheck: { _ in })
        p.shellExecutable = URL(fileURLWithPath: "/bin/sh")
        p.shellArguments = ["-c", "echo no-marker"]
        await p.start()
        guard case .failed(let msg) = p.state else { Issue.record("state = \(p.state)"); return }
        #expect(msg.hasPrefix("hcq serve を起動できない: 環境変数を読めなかった"))
        #expect(msg.contains("hcq のパス"))
    }

    @Test func connectionDescriptionsOmitToken() {
        let c = Connection(port: 52341, token: readyToken, generation: 2)
        #expect(!String(describing: c).contains(readyToken))
        #expect(!String(reflecting: c).contains(readyToken))
        #expect(!"\(ServeProcess.State.connected(c))".contains(readyToken))
        #expect(String(describing: c).contains("52341"))
    }
}
