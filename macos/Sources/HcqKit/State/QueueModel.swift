import Foundation
import Observation

/// キューの一覧、選んだ項目、その詳細、項目への操作（設計 8.4）。画面は、この状態を読んで描く。
@MainActor @Observable
public final class QueueModel {
    public var api: (any HcqAPI)?
    public var currentScope: @MainActor () -> LoadGate.Scope
    /// 一覧が 404（その org にキューが無い）のとき、org を all に戻すのは app 側（設計 7.2）。
    public var onOrgFallback: (@MainActor () -> Void)?
    /// どの経路でも 403 は token か Origin の誤り。つながりの不具合として、hcq serve を起動し直す案内は app 側が出す（設計 7.2）。
    public var onForbidden: (@MainActor () -> Void)?
    /// POST の前と後に呼ぶ。ボードが、POST の前の中身を返しうる読み込みを捨てるため（設計 8.4）。
    var onPosting: (@MainActor () -> Void)?
    /// POST の後の読み直しのときに呼ぶ。ボードと、ボードで開いた項目を読み直すため（app.js:510-514）。
    var onPosted: (@MainActor () -> Void)?
    /// 項目が無い（404）と分かったときに呼ぶ。ボードが、その項目の詳細を閉じるため（設計 7.2）。
    var onItemMissing: (@MainActor (ItemKey) -> Void)?

    public var grouped = true
    public var showAll = false
    public var selection: ItemKey?
    public var drafts: [ItemKey: String] = [:]
    public var comment = CommentController()
    public private(set) var orgs: [String] = []
    public private(set) var queueOrgs: [String] = []
    public private(set) var waitStopped: [String] = []
    public private(set) var busy: Set<ItemKey> = []
    public private(set) var detail: ItemDetail?
    /// 一覧を一度でも読めたか。読めていないあいだの空の orgs を、「org が無い」と取り違えないため。
    public private(set) var listLoaded = false

    private var queueSource: [Item] = []
    private var gate = LoadGate()
    private let toasts: ToastCenter

    /// テストが、選び直しの後に詳細の読み込みを待つため。
    private(set) var detailTask: Task<Void, Never>?
    /// テストが、同じ中身の詳細で `detail` を置き換えていないことを確かめるため。
    private(set) var detailAssignments = 0

    public init(api: (any HcqAPI)? = nil, toasts: ToastCenter, currentScope: @escaping @MainActor () -> LoadGate.Scope) {
        self.api = api
        self.toasts = toasts
        self.currentScope = currentScope
    }

    /// 表示の順。org 別のときは、org が初めて出た順にまとめる（app.js:182-189）。
    public var items: [Item] { grouped ? groupByOrg(queueSource).flatMap(\.items) : queueSource }
    public var groups: [OrgGroup] { groupByOrg(queueSource) }

    /// 詳細が、選んでいる項目のものか。違うあいだは、項目への操作を受け付けない（設計 8.4）。
    public var detailMatchesSelection: Bool { detail != nil && detail?.key == selection }

    // MARK: 読み込み

    /// `toastFailures` が false のときは、読めなかったことを出さない。POST の後の読み直しが、POST の結果の文を消さないため（設計 7.1）。
    public func loadList(scope: LoadGate.Scope, toastFailures: Bool = true) async {
        guard let api, let ticket = gate.begin(.items, scope: scope) else { return }
        let result: Result<ItemsResponse, APIError>
        do throws(APIError) { result = .success(try await api.items(org: scope.org, all: scope.showAll)) }
        catch { result = .failure(error) }
        // 失敗でも finish を呼ぶ。呼ばないと、この経路は二度と読み直せない
        guard gate.finish(ticket, current: currentScope()) else { return }

        let data: ItemsResponse
        switch result {
        case .failure(let e):
            reportForbidden(e)
            // 経路とステータスで分ける。org を指した一覧の 404 は、キューが無い（設計 7.2）
            if case .notFound = e, let org = scope.org, !org.isEmpty {
                toasts.show("org \(org) のキューが無いので all に戻した")
                onOrgFallback?()
                let next = currentScope()
                if next != scope { await loadList(scope: next, toastFailures: toastFailures) }
                return
            }
            if toastFailures { toasts.show("読み込めない: \(message(e))") }
            return
        case .success(let d): data = d
        }

        queueSource = data.items
        listLoaded = true
        orgs = data.orgs
        queueOrgs = data.queueOrgs
        waitStopped = data.waitStopped
        showAll = scope.showAll
        guard scope.view == .queue else { return }
        let order = items
        if selection == nil || !order.contains(where: { $0.key == selection }) {
            selection = order.first?.key
        }
        // 選んだままの項目も読み直す。AI が選択肢を差し替えたのに古い詳細が残ると、1〜9 が見ていない選択肢を送る（app.js:73）
        if selection != nil {
            await loadDetail(scope: scope, reloadListOnNotFound: false, toastFailures: toastFailures)
        } else {
            setDetail(nil)
        }
    }

    public func select(_ key: ItemKey?) {
        guard selection != key else { return }
        selection = key
        comment.leave() // app.js:393
        guard key != nil else { detailTask = nil; return }
        let scope = currentScope()
        detailTask = Task { await self.loadDetail(scope: scope) }
    }

    public func loadDetail(scope: LoadGate.Scope, toastFailures: Bool = true) async {
        await loadDetail(scope: scope, reloadListOnNotFound: true, toastFailures: toastFailures)
    }

    /// 一覧の読み込みの中から呼ぶときは、404 で一覧を読み直さない。直すと、一覧が項目を返し続けるあいだ、互いに呼び合う。
    private func loadDetail(scope: LoadGate.Scope, reloadListOnNotFound: Bool, toastFailures: Bool) async {
        guard let api, let key = selection, let ticket = gate.begin(.detail(key), scope: scope) else { return }
        let result: Result<ItemDetail, APIError>
        do throws(APIError) { result = .success(try await api.item(key)) }
        catch { result = .failure(error) }
        let usable = gate.finish(ticket, current: currentScope())
        // 読んでいる間に選び直したら捨てる（app.js:131、設計 8.4）
        guard usable, selection == key else { return }
        switch result {
        case .success(let next):
            // 中身が同じなら置き換えない。置き換えると、書きかけのコメント欄と再生中の動画が初めに戻る（app.js:133）
            if next != detail { setDetail(next) }
        case .failure(let e):
            reportForbidden(e)
            setDetail(nil)
            if toastFailures { toasts.show(message(e)) }
            if case .notFound = e { onItemMissing?(key) }
            if case .notFound = e, reloadListOnNotFound { await loadList(scope: currentScope(), toastFailures: toastFailures) }
        }
    }

    /// つながりが切れたときに呼ぶ。前のプロセスで読んだ詳細には、操作を受け付けない。
    /// 新しいプロセスで読み直した詳細が出るまで、項目へのキーは効かない（設計 6.6）。
    public func forgetDetail() {
        setDetail(nil)
    }

    /// ほかの表示から項目を開く前に呼ぶ（app.js:834-841）。詳細は、キューの表示に移ったときの読み直しで読む。
    /// open でない項目は、「回答済み・後回しも表示」を入れないと一覧に出ない。
    func prepareToOpen(_ it: Item) {
        if it.status != "open" { showAll = true }
        selection = it.key
        comment.leave()
        setDetail(nil)
    }

    /// ボードで詳細に出す項目が替わった。nil は、出す項目が無い。
    /// 前の項目の詳細と、送り中の読み込みは捨てる。新しい詳細が出るまで、項目への操作を受け付けない（設計 8.4）。
    func showOnBoard(_ key: ItemKey?) {
        comment.leave() // app.js:1034、1050
        if let old = selection { gate.invalidate(.detail(old)) }
        setDetail(nil)
        guard let key else { return }
        selection = key
        let scope = currentScope()
        detailTask = Task { await self.loadDetail(scope: scope) }
    }

    private func setDetail(_ d: ItemDetail?) {
        detail = d
        detailAssignments += 1
    }

    // MARK: 項目への操作

    /// 回答できたら true。画面は、true のときだけ、回答した項目のコメント欄を出る（app.js:419）。
    @discardableResult
    public func answer(action: String, choice: String?) async -> Bool {
        // 対象は、画面に出ている詳細の (org, id)。選んでいるものではない（設計 8.4）
        guard let api, let d = openDetail(), !busy.contains(d.key) else { return false }
        let key = d.key
        let text = (drafts[key] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        // 回答の前の並び。回答で org の順番が変わっても、直前に見えていた次の項目へ進む（app.js:423-427）
        let order = items.map(\.key)
        let showAll = currentScope().showAll
        // seen は見ていた詳細のやり取りの件数。その後に AI が直していたら、サーバーが 409 で断る（app.js:414）
        guard let res = await post(key, { () async throws(APIError) in
            try await api.answer(key, action: action, choice: choice, comment: text, seen: d.item.thread.count)
        }) else { return false }
        drafts[key] = nil
        let shown = isShown(key)
        if shown { comment.leave() } // app.js:419
        if res.delivery?.state == "undelivered" {
            toasts.show("回答した（未配達: \(res.delivery?.error ?? "")）")
        } else {
            toasts.show("回答した: \(action)\(choice.flatMap { $0.isEmpty ? nil : " " + $0 } ?? "")")
        }
        // ボードでは、回答したカードを選んだまま読み直す（app.js:421-422）
        if currentScope().view != .board, selection == key, let next = selectionAfterAnswer(answered: key, order: order, showAll: showAll) {
            selection = next
        }
        if shown { setDetail(nil) }
        await reloadAfterPost()
        return true
    }

    /// 返せたら true。画面は、true のときだけ、返した項目のコメント欄を出る。出ないと、続けて押した j などが欄に入る（app.js:452-453）。
    @discardableResult
    public func reply() async -> Bool {
        guard let api, let d = openDetail(), !busy.contains(d.key) else { return false }
        let key = d.key
        let text = (drafts[key] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if text.isEmpty { toasts.show("AI に返すコメントが空"); return false }
        guard let res = await post(key, { () async throws(APIError) in try await api.reply(key, comment: text) }) else { return false }
        drafts[key] = nil
        let shown = isShown(key)
        if shown { comment.leave() }
        switch res.delivery?.state {
        case "undelivered": toasts.show("AI に返した（未配達: \(res.delivery?.error ?? "")）")
        case "no-target": toasts.show("コメントを残した（from が空なので送っていない）")
        default: toasts.show("AI に返した（項目は開いたまま）")
        }
        if shown { setDetail(nil) }
        await reloadAfterPost()
        return true
    }

    public func snooze() async {
        guard let api, let d = openDetail(), !busy.contains(d.key) else { return }
        let key = d.key
        guard await post(key, { () async throws(APIError) in try await api.snooze(key, minutes: 60) }) != nil else { return }
        toasts.show("1 時間後回しにした")
        await reloadAfterPost()
    }

    /// brain は、回答済みの項目でも切り替えられる（app.js:535）。
    public func toggleBrain() async {
        guard let api, let d = matchingDetail(), !busy.contains(d.key) else { return }
        let key = d.key
        guard let res = await post(key, { () async throws(APIError) in try await api.toggleBrain(key) }) else { return }
        toasts.show(res.brain ? "brain の印を付けた" : "brain の印を外した")
        await reloadAfterPost()
    }

    public func redeliver() async {
        guard let api, let d = matchingDetail(), d.delivery?.state == "undelivered", !busy.contains(d.key) else { return }
        let key = d.key
        guard let res = await post(key, { () async throws(APIError) in try await api.redeliverItem(key) }) else { return }
        // delivery が無いのは、送っている間に AI が返事をしたとき。返事が来たので届いている（app.js:542）
        if res.delivery == nil || res.delivery?.state == "delivered" {
            toasts.show("送り直した")
        } else if res.delivery?.state == "pending" {
            toasts.show("待ち受けがもう一度知らせるように戻した")
        } else {
            toasts.show("まだ届かない: \(res.delivery?.error ?? "")")
        }
        await reloadAfterPost()
    }

    public func copyText() -> String? {
        guard let d = matchingDetail(), !d.item.copy.isEmpty else { return nil }
        return d.item.copy
    }

    /// 画面がクリップボードへ書いた結果を、トーストにする（app.js:538）。
    public func copyFinished(error: String?) {
        toasts.show(error.map { "コピーできない: \($0)" } ?? "コピーした")
    }

    // MARK: 共通

    private func matchingDetail() -> ItemDetail? { detailMatchesSelection ? detail : nil }

    /// POST を送った項目の詳細を、今も出しているか。POST の応答を待つ間に別の項目へ移っていたら false。
    /// false のときは、出ている詳細とコメント欄の送り先に触らない。詳細を一度空にすると、書きかけのコメント欄が作り直されて
    /// フォーカスが外れる。続けて打った文字は 1 文字のキーとして効き、今の項目に回答が送られる（app.js:262-263）。
    private func isShown(_ key: ItemKey) -> Bool { detail?.key == key }

    /// 回答と返信と後回しは、open の項目だけに効く（app.js:410、446）。
    private func openDetail() -> ItemDetail? {
        guard let d = matchingDetail(), d.status == "open" else { return nil }
        return d
    }

    /// POST を 1 回だけ送る。自動で送り直さない（設計 7.1）。成功なら項目を返す。
    /// 失敗でも、関わる一覧と詳細を読み直す。保存できたのにエラーが返る経路があるため（設計 7.1）。
    private func post(_ key: ItemKey, _ send: () async throws(APIError) -> Item) async -> Item? {
        busy.insert(key)
        // 送り中の詳細の読み込みは、POST の前の中身なので捨てる（設計 8.4）
        gate.invalidate(.detail(key))
        onPosting?()
        let result: Result<Item, APIError>
        do throws(APIError) { result = .success(try await send()) } catch { result = .failure(error) }
        // POST の間に始まった読み込みも捨てる。一覧も、POST の前の中身を返しうる
        gate.invalidate(.detail(key))
        gate.invalidate(.items)
        onPosting?()
        busy.remove(key)
        switch result {
        case .success(let item):
            return item
        case .failure(let e):
            reportForbidden(e)
            toasts.show(message(e))
            // 項目が無い（404）ときは、詳細を閉じる（設計 7.2）
            if case .notFound = e {
                if detail?.key == key { setDetail(nil) }
                onItemMissing?(key)
            }
            await reloadAfterPost()
            return nil
        }
    }

    private func reloadAfterPost() async {
        onPosted?()
        await loadList(scope: currentScope(), toastFailures: false)
    }

    private func message(_ e: APIError) -> String { e.errorDescription ?? "\(e)" }

    /// 経路とステータスで分ける。エラーの文の中身では分けない（設計 7.2）。
    private func reportForbidden(_ e: APIError) {
        if case .forbidden = e { onForbidden?() }
    }
}
