import Foundation
import Observation

/// 画面の下に出す短い知らせ。Web 版は 2.5 秒で消す（app.js:40-46）。
@MainActor @Observable
public final class ToastCenter {
    public private(set) var message: String?
    private let duration: Duration
    private var timer: Task<Void, Never>?

    public init(duration: Duration = .milliseconds(2500)) { self.duration = duration }

    /// 続けて出したら、前の消す予定は取り消す。取り消さないと、新しい文が前の予定で早く消える。
    public func show(_ s: String) {
        message = s
        timer?.cancel()
        timer = Task { [weak self, duration] in
            try? await Task.sleep(for: duration)
            guard !Task.isCancelled else { return }
            self?.message = nil
        }
    }
}
