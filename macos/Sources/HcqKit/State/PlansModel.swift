import Foundation
import Observation

/// プランの一覧と、選んだプラン（app.js:879-945）。読むだけで、画面からは変えない。
@MainActor @Observable
public final class PlansModel {
    public var api: (any HcqAPI)?
    public var currentScope: @MainActor () -> LoadGate.Scope
    /// 403 は token か Origin の誤り。hcq serve を起動し直す案内は app 側が出す（設計 7.2）。
    public var onForbidden: (@MainActor () -> Void)?

    public private(set) var plans: [PlanView] = []
    /// 一覧の代わりに出す文。プランを出すもとが無い構成のとき（設計 7.2）
    public private(set) var loadError: String?
    public private(set) var loaded = false
    public var showAll = false
    /// 選んだプランの md のパス
    public private(set) var selection: String?

    private var gate = LoadGate()
    private let toasts: ToastCenter

    public init(api: (any HcqAPI)? = nil, toasts: ToastCenter, currentScope: @escaping @MainActor () -> LoadGate.Scope) {
        self.api = api
        self.toasts = toasts
        self.currentScope = currentScope
    }

    public var selected: PlanView? { plans.first { $0.path == selection } }

    public func select(_ path: String) { selection = path }

    /// 次 / 前のプランを選ぶ（app.js:401）。
    public func move(_ delta: Int) { selection = selectionAfterMove(selection, order: plans.map(\.path), delta: delta) }

    public func load(scope: LoadGate.Scope) async {
        guard let api, let ticket = gate.begin(.plans, scope: Self.contentScope(scope)) else { return }
        let result: Result<PlansResponse, APIError>
        do throws(APIError) { result = .success(try await api.plans(org: scope.org, all: scope.showAll)) }
        catch { result = .failure(error) }
        // 範囲を変えると、同じ経路の要求が 2 つ走る。古い方の結果は、ここで捨てる（設計 8.4）
        guard gate.finish(ticket, current: Self.contentScope(currentScope())) else { return }
        switch result {
        case .success(let data):
            plans = data.plans
            loadError = nil
            loaded = true
            if selected == nil { selection = plans.first?.path }
        case .failure(let e):
            if case .forbidden = e { onForbidden?() }
            if case .notFound = e {
                plans = []
                selection = nil
                loadError = e.localizedDescription
                loaded = true
            } else if currentScope().view == .plans {
                toasts.show("プランを読み込めない: \(e.localizedDescription)") // app.js:891
            }
        }
    }

    /// プランの中身は、どの表示を出しているかで変わらない。表示を切り替えても、送り中の結果を捨てないようにする。
    private static func contentScope(_ s: LoadGate.Scope) -> LoadGate.Scope {
        LoadGate.Scope(generation: s.generation, org: s.org, view: .plans, showAll: s.showAll)
    }

    /// つながりが切れたときに呼ぶ（設計 6.6）。選んだものは覚えておく。
    public func forget() {
        plans = []
        loadError = nil
        loaded = false
    }

    /// 画面がクリップボードへ書いた結果を、トーストにする（app.js:858）。
    public func copyFinished(error: String?) {
        toasts.show(error.map { "コピーできない: \($0)" } ?? "パスをコピーした")
    }
}
