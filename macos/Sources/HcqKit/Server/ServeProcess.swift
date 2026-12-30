import Foundation
import Observation
import os

public struct ServeSettings: Sendable {
    public var hcqPath: String?
    public var environmentOverrides: [String: String]

    public init(hcqPath: String? = nil, environmentOverrides: [String: String] = [:]) {
        self.hcqPath = hcqPath
        self.environmentOverrides = environmentOverrides
    }
}

/// `hcq serve --app` の子プロセスを起動し、ready を待ち、止める。
/// 状態の変更はすべてメインアクターで行う。pipe と終了の通知は別スレッドから来るので、
/// `AsyncStream` に入れて、メインアクターの 1 つのループで処理する。
@MainActor @Observable
public final class ServeProcess {
    public enum State: Equatable {
        case idle, starting, connected(Connection), failed(String), stopping, stopped
    }

    public struct ExitInfo: Equatable, Sendable {
        public let reason: Process.TerminationReason
        public let status: Int32
    }

    public private(set) var state: State = .idle
    public private(set) var stderrTail: [String] = []
    public private(set) var isWaitingForDeliveries = false
    public private(set) var generation = 0
    public private(set) var lastProcessIdentifier: Int32?
    public private(set) var lastExit: ExitInfo?

    // 設定の変更は、次の start / restart から効く
    @ObservationIgnored public var settings: ServeSettings
    @ObservationIgnored private let healthCheck: @Sendable (Connection) async throws -> Void
    @ObservationIgnored private let startTimeout: Duration
    @ObservationIgnored private let stopDeadline: Duration
    @ObservationIgnored private var current: Run?
    @ObservationIgnored private var autoRestartsLeft = 0
    // stop() が来たら増やす。環境変数を読んでいる途中の起動を取り消すため
    @ObservationIgnored private var epoch = 0
    // 環境変数を読んでいる最中の Task。stop() が止めて、シェルを残さないため
    @ObservationIgnored private var envTask: Task<[String: String], Error>?
    // start() が進むたび / stop() が呼ばれるたびに増やす。割り込んだ操作に気づくため
    @ObservationIgnored private var startCount = 0
    @ObservationIgnored private var stopCount = 0
    // テストが本物の zsh を呼ばずに済むよう、差し替えられる
    @ObservationIgnored var shellExecutable = URL(fileURLWithPath: "/bin/zsh")
    @ObservationIgnored var shellArguments = ShellEnvironment.zshArguments

    private static let stderrLimit = 50
    private static let failureTailLines = 5
    private static let failKillGrace: Duration = .milliseconds(500)
    private static let waitHint: Duration = .seconds(1)
    private static let exitGrace: Duration = .milliseconds(500)

    public init(settings: ServeSettings,
                healthCheck: @escaping @Sendable (Connection) async throws -> Void,
                startTimeout: Duration = .seconds(10),
                stopDeadline: Duration = .seconds(40)) {
        self.settings = settings
        self.healthCheck = healthCheck
        self.startTimeout = startTimeout
        self.stopDeadline = stopDeadline
    }

    // MARK: 公開の操作

    /// つながるか、失敗するまで待つ。つながっているときと止まっている最中は何もしない。
    public func start() async {
        switch state {
        case .idle, .failed, .stopped: break
        default: return
        }
        autoRestartsLeft = 1
        startCount += 1
        state = .starting
        await launch(epoch: epoch)
    }

    /// 標準入力を閉じ、プロセスが終わったのを確かめてから戻る。SIGTERM は送らない
    /// （止まり始めた `hcq serve` は、2 回目の SIGTERM に何もしないため）。
    public func stop() async {
        stopCount += 1
        guard let run = current else {
            epoch += 1
            let startsBefore = startCount
            if let task = envTask {
                task.cancel()
                _ = await task.result
            }
            // 待っている間に新しい start が始まっていたら、その状態を上書きしない
            if startCount == startsBefore && state != .stopped { state = .stopped }
            return
        }
        if !run.stopRequested {
            run.stopRequested = true
            run.phase = .ending
            state = .stopping
            run.closeStdin()
            run.timers.append(Self.timer(Self.waitHint, .waitHint, run.continuation))
            run.timers.append(Self.timer(stopDeadline, .killNow, run.continuation))
        }
        await run.finished.wait()
        isWaitingForDeliveries = false
    }

    /// 自動の再起動を挟まずに、止めてから起動し直す。
    public func restart() async {
        let stopsBefore = stopCount
        await stop()
        // 止めている間に別の stop が来ていたら、そちらを優先して起動し直さない
        guard stopCount == stopsBefore + 1 else { return }
        await start()
    }

    // MARK: 起動

    func launch(epoch launchEpoch: Int) async {
        // stop() より前に積まれた自動の再起動が、シェルも hcq も起動しないようにする
        guard epoch == launchEpoch else { return }
        // 前回の標準エラーが、今回の失敗の下に残らないようにする
        stderrTail = []
        let baseEnv: [String: String]
        let executable: String
        if let path = settings.hcqPath, !path.isEmpty {
            baseEnv = ProcessInfo.processInfo.environment
            executable = path
        } else {
            let shell = shellExecutable, args = shellArguments
            let task = Task {
                try await ShellEnvironment.capture(
                    executable: shell, arguments: args,
                    base: ProcessInfo.processInfo.environment, timeout: .seconds(10))
            }
            envTask = task
            let result = await task.result
            if envTask == task { envTask = nil }
            guard epoch == launchEpoch else { return }
            switch result {
            case .success(let env): baseEnv = env
            case .failure(let error):
                state = .failed("hcq serve を起動できない: 環境変数を読めなかった: \(error.localizedDescription)（設定で hcq のパスを入れると、シェルを使わずに起動できる）")
                return
            }
            let dirs = (baseEnv["PATH"] ?? "").split(separator: ":").map(String.init)
            guard let found = dirs.map({ "\($0)/hcq" }).first(where: { FileManager.default.isExecutableFile(atPath: $0) }) else {
                guard epoch == launchEpoch else { return }
                state = .failed("hcq が見つからない。設定で hcq のパスを指定してください")
                return
            }
            executable = found
        }
        guard epoch == launchEpoch else { return }
        guard FileManager.default.isExecutableFile(atPath: executable) else {
            state = .failed("hcq が見つからない: \(executable)。設定で hcq のパスを指定してください")
            return
        }

        generation += 1
        lastExit = nil
        let env = ShellEnvironment.prepare(baseEnv, overrides: settings.environmentOverrides)

        let process = Process()
        process.executableURL = URL(fileURLWithPath: executable)
        process.arguments = ["serve", "--app"]
        process.environment = env
        let stdin = Pipe(), stdout = Pipe(), stderr = Pipe()
        process.standardInput = stdin
        process.standardOutput = stdout
        process.standardError = stderr

        let (events, continuation) = AsyncStream<Event>.makeStream()
        Self.readLines(from: stdout.fileHandleForReading, eof: .stdoutEOF, line: Event.stdout, into: continuation)
        Self.readLines(from: stderr.fileHandleForReading, eof: .stderrEOF, line: Event.stderr, into: continuation)
        process.terminationHandler = { p in
            continuation.yield(.exited(ExitInfo(reason: p.terminationReason, status: p.terminationStatus)))
        }
        do { try process.run() } catch {
            stdout.fileHandleForReading.readabilityHandler = nil
            stderr.fileHandleForReading.readabilityHandler = nil
            state = .failed("hcq serve を起動できない: \(error.localizedDescription)")
            return
        }
        // 親が持ち続けると、子が終わっても EOF が来ない / 子の stdin が閉じない
        try? stdout.fileHandleForWriting.close()
        try? stderr.fileHandleForWriting.close()
        try? stdin.fileHandleForReading.close()

        let run = Run(process: process, stdin: stdin.fileHandleForWriting, continuation: continuation, generation: generation)
        current = run
        lastProcessIdentifier = run.pid
        run.timers.append(Self.timer(startTimeout, .startTimeout, continuation))
        Task { [weak self] in
            for await event in events {
                self?.handle(event, run)
            }
        }
        await run.settled.wait()
    }

    // MARK: 通知の処理

    private func handle(_ event: Event, _ run: Run) {
        // 終わった run の遅れて届いた通知で、状態を書き換えない
        if run.finished.isOpen { return }
        switch event {
        case .stdout(let line):
            guard run.phase == .waitingReady else { return }
            guard let ready = ReadyLine.parse(line) else {
                if let version = ReadyLine.unsupportedProtocol(in: line) {
                    beginFailure(run, "hcq とアプリの版が合わない（ready の protocol が \(version)）")
                }
                return
            }
            let conn = Connection(port: ready.port, token: ready.token, generation: run.generation)
            run.token = ready.token
            run.phase = .checkingHealth(conn)
            let check = healthCheck
            let continuation = run.continuation
            run.timers.append(Task.detached {
                do {
                    try await check(conn)
                    continuation.yield(.healthOK)
                } catch {
                    continuation.yield(.healthFailed(error.localizedDescription))
                }
            })
        case .stderr(let line):
            stderrTail.append(run.redact(line))
            if stderrTail.count > Self.stderrLimit { stderrTail.removeFirst(stderrTail.count - Self.stderrLimit) }
        case .healthOK:
            guard case .checkingHealth(let conn) = run.phase, !run.exited else { return }
            run.phase = .connected
            state = .connected(conn)
            run.settled.open()
        case .healthFailed(let message):
            beginFailure(run, "ヘルスチェックに失敗した: \(message)")
        case .startTimeout:
            beginFailure(run, "\(startTimeout.components.seconds) 秒以内に起動が終わらなかった")
        case .waitHint:
            if run.stopRequested && !run.exited { isWaitingForDeliveries = true }
        case .killNow:
            run.sigkill()
        case .exited(let info):
            run.exited = true
            lastExit = info
            run.timers.append(Self.timer(Self.exitGrace, .exitGrace, run.continuation))
            finishIfDrained(run)
        case .stdoutEOF:
            run.stdoutEOF = true
            finishIfDrained(run)
        case .stderrEOF:
            run.stderrEOF = true
            finishIfDrained(run)
        case .exitGrace:
            // 孫プロセスが pipe を握っていると EOF が来ない。終了は確かなので、待つのをやめる
            if run.exited { finish(run) }
        }
    }

    /// 起動が終わらなかったとき。標準入力を閉じ、終わらなければ SIGKILL する。
    private func beginFailure(_ run: Run, _ reason: String) {
        guard run.phase == .waitingReady || run.isCheckingHealth else { return }
        run.failureReason = run.redact(reason)
        run.phase = .ending
        run.closeStdin()
        run.timers.append(Self.timer(Self.failKillGrace, .killNow, run.continuation))
    }

    private func finishIfDrained(_ run: Run) {
        if run.exited && run.stdoutEOF && run.stderrEOF { finish(run) }
    }

    private func finish(_ run: Run) {
        guard !run.finished.isOpen else { return }
        run.timers.forEach { $0.cancel() }
        run.continuation.finish()
        if current === run { current = nil }
        let exitText = lastExit.map { "終了コード \($0.status)" } ?? "終了"

        if run.stopRequested {
            state = .stopped
        } else if let reason = run.failureReason {
            state = .failed(failureMessage(reason))
        } else if run.phase == .connected {
            if autoRestartsLeft > 0 {
                autoRestartsLeft -= 1
                state = .starting
                let e = epoch
                Task { await self.launch(epoch: e) }
            } else {
                state = .failed(failureMessage("hcq serve が止まった (\(exitText))", prefix: false))
            }
        } else {
            state = .failed(failureMessage("プロセスが ready の前に終了した (\(exitText))（hcq が古いと --app を受け付けない。新しい hcq を入れてから「再起動」を押す）"))
        }
        run.settled.open()
        run.finished.open()
    }

    private func failureMessage(_ reason: String, prefix: Bool = true) -> String {
        var text = prefix ? "hcq serve を起動できない: \(reason)" : reason
        let tail = stderrTail.suffix(Self.failureTailLines)
        if !tail.isEmpty { text += "\n" + tail.joined(separator: "\n") }
        return text
    }

    // MARK: 別スレッドから使う部品

    private enum Event: Sendable {
        case stdout(String), stderr(String)
        case stdoutEOF, stderrEOF
        case exited(ExitInfo)
        case healthOK, healthFailed(String)
        case startTimeout, waitHint, killNow, exitGrace
    }

    private enum Phase: Equatable {
        case waitingReady
        case checkingHealth(Connection)
        case connected
        case ending
    }

    private struct LineBuffer: Sendable {
        private var pending = Data()

        mutating func append(_ data: Data) -> [String] {
            pending.append(data)
            var lines: [String] = []
            while let nl = pending.firstIndex(of: 0x0A) {
                lines.append(Self.decode(pending[pending.startIndex..<nl]))
                pending = Data(pending[pending.index(after: nl)...])
            }
            return lines
        }

        mutating func flush() -> String? {
            defer { pending = Data() }
            return pending.isEmpty ? nil : Self.decode(pending)
        }

        private static func decode(_ bytes: Data) -> String {
            var text = String(decoding: bytes, as: UTF8.self)
            if text.hasSuffix("\r") { text.removeLast() }
            return text
        }
    }

    /// 1 回の起動に属する状態。メインアクターからだけ触る。
    @MainActor private final class Run {
        let process: Process
        let pid: Int32
        let stdin: FileHandle
        let continuation: AsyncStream<Event>.Continuation
        let generation: Int
        var phase: Phase = .waitingReady
        var stopRequested = false
        var failureReason: String?
        var token: String?
        var exited = false, stdoutEOF = false, stderrEOF = false
        var timers: [Task<Void, Never>] = []
        let settled = Gate()
        let finished = Gate()

        init(process: Process, stdin: FileHandle, continuation: AsyncStream<Event>.Continuation, generation: Int) {
            self.process = process
            self.pid = process.processIdentifier
            self.stdin = stdin
            self.continuation = continuation
            self.generation = generation
        }

        var isCheckingHealth: Bool {
            if case .checkingHealth = phase { true } else { false }
        }

        func closeStdin() { try? stdin.close() }

        func sigkill() {
            // 終了した後の pid は、別のプロセスに再利用されうる
            if !exited { kill(pid, SIGKILL) }
        }

        /// token は標準エラーに出ない作りだが、出てしまっても表示には残さない
        func redact(_ text: String) -> String {
            guard let token else { return text }
            return text.replacingOccurrences(of: token, with: "***")
        }
    }

    @MainActor private final class Gate {
        private(set) var isOpen = false
        private var waiters: [CheckedContinuation<Void, Never>] = []

        func wait() async {
            if isOpen { return }
            await withCheckedContinuation { waiters.append($0) }
        }

        func open() {
            guard !isOpen else { return }
            isOpen = true
            waiters.forEach { $0.resume() }
            waiters = []
        }
    }

    private nonisolated static func timer(_ delay: Duration, _ event: Event, _ continuation: AsyncStream<Event>.Continuation) -> Task<Void, Never> {
        Task.detached {
            try? await Task.sleep(for: delay)
            if !Task.isCancelled { continuation.yield(event) }
        }
    }

    private nonisolated static func readLines(from handle: FileHandle, eof: Event, line: @escaping @Sendable (String) -> Event,
                                              into continuation: AsyncStream<Event>.Continuation) {
        let buffer = OSAllocatedUnfairLock(initialState: LineBuffer())
        handle.readabilityHandler = { h in
            let chunk = h.availableData
            if chunk.isEmpty {
                h.readabilityHandler = nil
                if let last = buffer.withLock({ $0.flush() }) { continuation.yield(line(last)) }
                continuation.yield(eof)
            } else {
                for l in buffer.withLock({ $0.append(chunk) }) { continuation.yield(line(l)) }
            }
        }
    }
}
