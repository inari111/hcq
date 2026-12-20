import Foundation
import os

public enum ShellEnvironmentError: Error, LocalizedError, Sendable {
    case timedOut
    case markerMissing
    case launchFailed(String)

    public var errorDescription: String? {
        switch self {
        case .timedOut: "シェルの環境変数を期限内に読めなかった"
        case .markerMissing: "シェルの出力に環境変数の印が無かった"
        case .launchFailed(let m): "シェルを起動できなかった: \(m)"
        }
    }
}

/// ログインシェルの環境変数を読む。`hcq serve` はこの環境で直接起動する。
public enum ShellEnvironment {
    private static let marker = Data([0]) + Data("HCQ-ENV".utf8) + Data([0])

    /// シェルの設定が出す文字を捨てるため、印の後ろだけを環境変数として読む。
    public static let zshArguments: [String] = ["-l", "-i", "-c", #"printf "\0HCQ-ENV\0"; env -0"#]

    private enum Event: Sendable, Equatable { case exited, eof, grace, timeout, cancelled }
    private static let exitGrace: Duration = .milliseconds(500)

    public static func capture(executable: URL, arguments: [String], base: [String: String], timeout: Duration) async throws -> [String: String] {
        let process = Process()
        process.executableURL = executable
        process.arguments = arguments
        process.environment = base
        process.standardInput = FileHandle.nullDevice
        process.standardError = FileHandle.nullDevice
        let out = Pipe()
        process.standardOutput = out

        let buffer = OSAllocatedUnfairLock(initialState: Data())
        let (events, continuation) = AsyncStream<Event>.makeStream()
        out.fileHandleForReading.readabilityHandler = { handle in
            let chunk = handle.availableData
            if chunk.isEmpty {
                handle.readabilityHandler = nil
                continuation.yield(.eof)
            } else {
                buffer.withLock { $0.append(chunk) }
            }
        }
        process.terminationHandler = { _ in continuation.yield(.exited) }

        do { try process.run() } catch {
            out.fileHandleForReading.readabilityHandler = nil
            throw ShellEnvironmentError.launchFailed(error.localizedDescription)
        }
        // 親が書き込み側を持ったままだと、子が終わっても EOF が来ない
        try? out.fileHandleForWriting.close()
        let pid = process.processIdentifier

        let timer = Task {
            try? await Task.sleep(for: timeout)
            continuation.yield(.timeout)
        }
        defer { timer.cancel(); out.fileHandleForReading.readabilityHandler = nil }

        // 呼び出し元が cancel されてもこのループが止まらないよう、別の Task で動かす。
        // 止まると SIGKILL も回収も行われず、子が残る
        let grace = exitGrace
        let loop = Task { () -> (timedOut: Bool, cancelled: Bool) in
            var exited = false, eof = false, timedOut = false, cancelled = false
            for await event in events {
                switch event {
                case .exited:
                    exited = true
                    // 孫プロセスが pipe を握っていると EOF が来ない。シェルが終わっていれば、読めた分を使う
                    Task { try? await Task.sleep(for: grace); continuation.yield(.grace) }
                case .eof: eof = true
                case .grace: break
                case .timeout, .cancelled:
                    if !exited {
                        kill(pid, SIGKILL)
                        if event == .timeout { timedOut = true } else { cancelled = true }
                    } else if event == .cancelled {
                        cancelled = true
                    }
                }
                if exited && (eof || timedOut || cancelled || event == .grace || event == .timeout) { break }
            }
            return (timedOut, cancelled)
        }
        let outcome = await withTaskCancellationHandler {
            await loop.value
        } onCancel: {
            continuation.yield(.cancelled)
        }
        if outcome.cancelled { throw CancellationError() }
        if outcome.timedOut { throw ShellEnvironmentError.timedOut }
        guard let env = parse(buffer.withLock { $0 }) else { throw ShellEnvironmentError.markerMissing }
        return env
    }

    /// 印が無ければ nil。
    public static func parse(_ data: Data) -> [String: String]? {
        guard let range = data.range(of: marker) else { return nil }
        var result: [String: String] = [:]
        for entry in data[range.upperBound...].split(separator: 0, omittingEmptySubsequences: true) {
            let text = String(decoding: entry, as: UTF8.self)
            guard let eq = text.firstIndex(of: "=") else { continue }
            result[String(text[..<eq])] = String(text[text.index(after: eq)...])
        }
        return result
    }

    /// `HCQ_ORG` は、シェルに無い org が入っていると `hcq serve` が起動できないため消す。
    public static func prepare(_ env: [String: String], overrides: [String: String]) -> [String: String] {
        var result = env
        result.removeValue(forKey: "HCQ_ORG")
        for (k, v) in overrides { result[k] = v }
        return result
    }
}
