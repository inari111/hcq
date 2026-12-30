import Foundation
import HcqKit
import Observation

/// 画面が共有する状態。`hcq serve` の子プロセスと、つながったときの API を持つ。
@MainActor @Observable
final class AppEnvironment {
    static let shared = AppEnvironment()

    static let hcqPathKey = "hcqPath"
    static let environmentOverridesKey = "environmentOverrides"

    let serve: ServeProcess
    /// 画面の状態。ウィンドウを閉じても、下書きと選んだ項目を保つため、アプリと同じだけ生かす
    let app: AppModel
    private(set) var api: (any HcqAPI)?
    /// `api` と同時に変わる（つながっていれば両方あり、そうでなければ両方 nil）
    private(set) var connection: Connection?
    private(set) var isTerminating = false
    /// 変更は次の起動・再起動から効く
    var settings: ServeSettings {
        didSet {
            serve.settings = settings
            Self.save(settings)
        }
    }

    init() {
        // 起動引数（`-hcqPath /path`）も読めるよう、UserDefaults.standard から読む
        let loaded = Self.loadSettings()
        settings = loaded
        app = AppModel()
        serve = ServeProcess(settings: loaded, healthCheck: { connection in
            do {
                _ = try await APIClient(connection: connection).items(org: nil, all: false)
            } catch let error as APIError where !error.failsHealthCheck {
                // サーバーに届き、token も通った。画面のエラーは、画面が出す
            }
        })
        observeState()
    }

    /// ⌘Q の入り口。新しい操作と読み直しを止め、送っている途中の POST の応答を待ってから、`hcq serve` が終わるのを待つ（設計 6.5）。
    func terminate() async {
        isTerminating = true
        app.stop()
        await app.waitForPosts()
        await serve.stop()
    }

    // MARK: 設定

    static func loadSettings() -> ServeSettings {
        let defaults = UserDefaults.standard
        let path = defaults.string(forKey: hcqPathKey)
        let overrides = defaults.dictionary(forKey: environmentOverridesKey) as? [String: String] ?? [:]
        return ServeSettings(hcqPath: path, environmentOverrides: overrides)
    }

    private static func save(_ settings: ServeSettings) {
        let defaults = UserDefaults.standard
        defaults.set(settings.hcqPath ?? "", forKey: hcqPathKey)
        defaults.set(settings.environmentOverrides, forKey: environmentOverridesKey)
    }

    // MARK: API

    // つながるたびに、その Connection で API を作り直し、画面に全部を読み直させる。つながっていなければ nil にする
    private func observeState() {
        withObservationTracking {
            _ = serve.state
        } onChange: { [weak self] in
            Task { @MainActor in
                self?.syncAPI()
                self?.observeState()
            }
        }
    }

    private func syncAPI() {
        guard case .connected(let connection) = serve.state else {
            api = nil
            self.connection = nil
            app.disconnected()
            return
        }
        if connection != self.connection {
            let api = APIClient(connection: connection)
            self.api = api
            self.connection = connection
            // generation は Connection のものを使う。serve.generation は起動の始めに進み、api より先に変わるため
            Task { await app.connected(api, generation: connection.generation) }
        }
    }
}
