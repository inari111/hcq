import Foundation
import Observation

/// 進行中の依頼の一覧、選んだ依頼、依頼への操作（app.js:636-877）。
/// 詳細は一覧の中身から出すので、キューと違い、選んだものと出している詳細は食い違わない。
@MainActor @Observable
public final class RequestsModel {
    public var api: (any HcqAPI)?
    public var currentScope: @MainActor () -> LoadGate.Scope
    /// 403 は token か Origin の誤り。hcq serve を起動し直す案内は app 側が出す（設計 7.2）。
    public var onForbidden: (@MainActor () -> Void)?
    /// POST の前と後に呼ぶ。ほかの一覧が、POST の前の中身を返しうる読み込みを捨てるため（設計 8.4）。
    var onPosting: (@MainActor () -> Void)?
    /// POST の後の読み直しのときに呼ぶ。ほかの一覧も読み直すため（app.js:1118-1122）。
    var onPosted: (@MainActor () -> Void)?

    public private(set) var list: [RequestView] = []
    public private(set) var unlinked: [Terminal] = []
    /// 選んだ範囲に、依頼の記録があるか
    public private(set) var enabled = true
    public private(set) var hcError: String?
    public private(set) var rexError: String?
    /// 一覧の代わりに出す文。進行中を出すもとが無い構成のとき（設計 7.2）
    public private(set) var loadError: String?
    public private(set) var loaded = false
    /// POST の応答を待っている依頼
    public private(set) var busy: Set<String> = []
    public var showAll = false
    public private(set) var selection: String?
    /// タイムラインを全部出している依頼
    public private(set) var timelineExpanded: Set<String> = []

    /// 閉じた依頼と、閉じた時刻。読み直しは数秒かかることがあり、それまで画面には閉じる前の依頼が残る。
    private var closedAt: [String: Date] = [:]
    private var gate = LoadGate()
    private let toasts: ToastCenter

    public init(api: (any HcqAPI)? = nil, toasts: ToastCenter, currentScope: @escaping @MainActor () -> LoadGate.Scope) {
        self.api = api
        self.toasts = toasts
        self.currentScope = currentScope
    }

    public var selected: RequestView? { list.first { $0.key == selection } }

    public func select(_ key: String) { selection = key }

    /// 次 / 前の依頼を選ぶ（app.js:400）。
    public func move(_ delta: Int) { selection = selectionAfterMove(selection, order: list.map(\.key), delta: delta) }

    public func toggleTimeline(_ key: String) {
        if timelineExpanded.remove(key) == nil { timelineExpanded.insert(key) }
    }

    // MARK: 読み込み

    /// `toastFailures` が false のときは、読めなかったことを出さない。POST の後の読み直しが、POST の結果の文を消さないため（設計 7.1）。
    public func load(scope: LoadGate.Scope, toastFailures: Bool = true) async {
        guard let api, let ticket = gate.begin(.requests, scope: Self.contentScope(scope)) else { return }
        let result: Result<RequestsResponse, APIError>
        do throws(APIError) { result = .success(try await api.requests(org: scope.org, all: scope.showAll)) }
        catch { result = .failure(error) }
        // 範囲を変えると、同じ経路の要求が 2 つ走る。古い方の結果は、ここで捨てる（設計 8.4）
        guard gate.finish(ticket, current: Self.contentScope(currentScope())) else { return }
        switch result {
        case .success(let data):
            list = data.requests
            unlinked = data.unlinked
            enabled = data.enabled
            hcError = data.hcError.isEmpty ? nil : data.hcError
            rexError = data.rexError.isEmpty ? nil : data.rexError
            loadError = nil
            loaded = true
            if selected == nil { selection = list.first?.key }
        case .failure(let e):
            if case .forbidden = e { onForbidden?() }
            if case .notFound = e {
                clear()
                selection = nil
                loadError = e.localizedDescription
                loaded = true
            } else if toastFailures, currentScope().view == .requests {
                toasts.show("進行中を読み込めない: \(e.localizedDescription)") // app.js:651
            }
        }
    }

    /// 進行中の中身は、どの表示を出しているかで変わらない。表示を切り替えても、送り中の結果を捨てないようにする。
    /// 捨てると、開いた直後の画面が、次の回まで「読み込み中…」のままになる。
    private static func contentScope(_ s: LoadGate.Scope) -> LoadGate.Scope {
        LoadGate.Scope(generation: s.generation, org: s.org, view: .requests, showAll: s.showAll)
    }

    /// つながりが切れたときに呼ぶ。前のプロセスで読んだ依頼には、操作を受け付けない（設計 6.6）。選んだものは覚えておく。
    public func forget() {
        clear()
        loadError = nil
        loaded = false
    }

    private func clear() {
        list = []
        unlinked = []
        enabled = true
        hcError = nil
        rexError = nil
    }

    // MARK: 依頼への操作

    /// 閉じる確認を出してよいか。送り中か、閉じる前の中身のまま残っている依頼では出さない。同じ依頼に 2 回送らないため（設計 7.1）。
    public func canClose(_ r: RequestView) -> Bool {
        guard api != nil, !r.isClosed, !busy.contains(r.key) else { return false }
        return closedAt[r.key].map { r.updatedAt > $0 } ?? true
    }

    /// 依頼を閉じて、司令塔に知らせる。画面からは開き直せないので、確かめてから呼ぶ（app.js:843-850）。
    /// `r` は、確認を開いたときの依頼。そのあと選び直していても、`r` を閉じる（設計 8.4）。
    public func close(_ r: RequestView) async {
        guard let api, canClose(r),
              let res = await post(r, { () async throws(APIError) in try await api.closeRequest(org: r.org, id: r.id) })
        else { return }
        closedAt[r.key] = res.updatedAt
        switch res.delivery?.state {
        case "undelivered": toasts.show("閉じた（未配達: \(res.delivery?.error ?? "")。d で送り直す）")
        case "pending": toasts.show("閉じた（司令塔には、待ち受けが知らせる）")
        default: toasts.show("閉じて、司令塔に知らせた")
        }
        await reloadAfterPost()
    }

    /// 閉じたことを知らせられなかった依頼を、送り直す（app.js:866-869）。
    public func redeliver(_ r: RequestView) async {
        guard let api, r.delivery?.state == "undelivered",
              let res = await post(r, { () async throws(APIError) in try await api.redeliverRequest(org: r.org, id: r.id) })
        else { return }
        switch res.delivery?.state {
        case "delivered": toasts.show("送り直した")
        case "pending": toasts.show("待ち受けがもう一度知らせるように戻した")
        default: toasts.show("まだ届かない: \(res.delivery?.error ?? "")")
        }
        await reloadAfterPost()
    }

    /// 画面がクリップボードへ書いた結果を、トーストにする（app.js:872、875）。`text` が nil なら、生きている子が無い。
    public func copyFinished(text: String?, error: String?) {
        guard let text else { toasts.show("生きている子が無い"); return }
        toasts.show(error.map { "コピーできない: \($0)" } ?? "コピーした: \(text)")
    }

    /// POST を 1 回だけ送る。同じ依頼に送っている途中なら、受け付けない（設計 7.1）。
    /// 失敗でも読み直す。閉じたのにエラーが返る経路があり、404 と 409 は一覧が古いしるしのため（設計 7.1、7.2）。
    private func post(_ r: RequestView, _ send: () async throws(APIError) -> Request) async -> Request? {
        guard !busy.contains(r.key) else { return nil }
        busy.insert(r.key)
        // POST の前と途中に始まった読み込みは、POST の前の中身を返しうるので捨てる（設計 8.4）
        invalidateLoads()
        let result: Result<Request, APIError>
        do throws(APIError) { result = .success(try await send()) } catch { result = .failure(error) }
        invalidateLoads()
        busy.remove(r.key)
        switch result {
        case .success(let res):
            return res
        case .failure(let e):
            if case .forbidden = e { onForbidden?() }
            toasts.show(e.localizedDescription)
            await reloadAfterPost()
            return nil
        }
    }

    private func invalidateLoads() {
        gate.invalidate(.requests)
        onPosting?()
    }

    private func reloadAfterPost() async {
        onPosted?()
        await load(scope: currentScope(), toastFailures: false)
    }
}
