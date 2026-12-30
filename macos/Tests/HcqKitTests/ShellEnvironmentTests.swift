import Foundation
import Testing
@testable import HcqKit

@Suite(.timeLimit(.minutes(1))) struct ShellEnvironmentTests {
    @Test func skipsNoiseBeforeMarker() async throws {
        let env = try await ShellEnvironment.capture(
            executable: URL(fileURLWithPath: "/bin/sh"),
            arguments: ["-c", #"echo noise; printf "\0HCQ-ENV\0"; printf "A=1\0B=x=y\0""#],
            base: [:], timeout: .seconds(5))
        #expect(env == ["A": "1", "B": "x=y"])
    }

    @Test func parseWithoutMarkerIsNil() {
        #expect(ShellEnvironment.parse(Data("A=1\0".utf8)) == nil)
    }

    @Test func captureTimesOut() async throws {
        // 孫プロセスが pipe を握り続けても timeout で戻れることを確かめるため、sleep を子にする
        let pidFile = FileManager.default.temporaryDirectory
            .appendingPathComponent("hcq-capture-\(UUID().uuidString).pid")
        defer { try? FileManager.default.removeItem(at: pidFile) }
        let started = ContinuousClock.now
        await #expect(throws: (any Error).self) {
            _ = try await ShellEnvironment.capture(
                executable: URL(fileURLWithPath: "/bin/sh"),
                arguments: ["-c", "echo $$ > '\(pidFile.path)'; exec sleep 30"],
                base: [:], timeout: .seconds(1))
        }
        #expect(ContinuousClock.now - started < .seconds(2))
        let pid = try #require(Int32(String(contentsOf: pidFile, encoding: .utf8).trimmingCharacters(in: .whitespacesAndNewlines)))
        #expect(kill(pid, 0) == -1 && errno == ESRCH)
    }

    @Test func usesEnvironmentWhenBackgroundProcessHoldsPipe() async throws {
        // シェルが終わった後も、背景のプロセスが stdout を握り続ける場合
        let started = ContinuousClock.now
        let env = try await ShellEnvironment.capture(
            executable: URL(fileURLWithPath: "/bin/sh"),
            arguments: ["-c", #"printf "\0HCQ-ENV\0A=1\0"; sleep 4 &"#],
            base: [:], timeout: .seconds(2))
        #expect(env == ["A": "1"])
        #expect(ContinuousClock.now - started < .seconds(1.5))
    }

    @Test func cancelThrowsCancellationAndKillsChild() async throws {
        let pidFile = FileManager.default.temporaryDirectory
            .appendingPathComponent("hcq-cancel-\(UUID().uuidString).pid")
        defer { try? FileManager.default.removeItem(at: pidFile) }
        let task = Task {
            try await ShellEnvironment.capture(
                executable: URL(fileURLWithPath: "/bin/sh"),
                arguments: ["-c", "echo $$ > '\(pidFile.path)'; exec sleep 6"],
                base: [:], timeout: .seconds(10))
        }
        try await Task.sleep(for: .milliseconds(500))
        task.cancel()
        await #expect(throws: CancellationError.self) { _ = try await task.value }
        let pid = try #require(Int32(String(contentsOf: pidFile, encoding: .utf8).trimmingCharacters(in: .whitespacesAndNewlines)))
        #expect(kill(pid, 0) == -1 && errno == ESRCH)
    }

    @Test func prepareRemovesHcqOrg() {
        let out = ShellEnvironment.prepare(["HCQ_ORG": "acme", "PATH": "/a"], overrides: ["PATH": "/b"])
        #expect(out == ["PATH": "/b"])
    }

    @Test func zshArgumentsAreLoginInteractive() {
        #expect(ShellEnvironment.zshArguments == ["-l", "-i", "-c", #"printf "\0HCQ-ENV\0"; env -0"#])
    }
}
