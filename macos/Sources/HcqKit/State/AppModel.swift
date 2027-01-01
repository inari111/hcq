import Foundation
import Observation

/// 表示、org、ウィンドウが見えているか、読み直しの間隔をまとめて持つ（設計 8.7）。
/// org・表示・「…も表示」は、ここを通して変える。通さないと、LoadGate の範囲が古いまま残り、古い結果を使ってしまう（設計 8.4）。
@MainActor @Observable
public final class AppModel {
    public static let lastViewKey = "lastView"
    public static let lastOrgKey = "lastOrg"
    public static let queueGroupedKey = "queueGrouped"

    public private(set) var view: AppView
    public private(set) var org: String?
    /// ウィンドウが見えているか。最小化、アプリを隠した、ほかのウィンドウに全部隠れたときは false（設計 8.7）。
    public var visible = true
    /// 403 を受けた。つながり直すまで、hcq serve を起動し直す案内を出す（設計 7.2）。
    public private(set) var forbidden = false
    /// 終了の途中。新しい読み直しと操作を受け付けない（設計 6.5）。
    public private(set) var stopped = false
    public let queue: QueueModel
    public let requests: RequestsModel
    public let plans: PlansModel
    public let board: BoardModel
    public let toasts: ToastCenter

    private var generation = 0
    private let defaults: UserDefaults
    /// 前回の org。最初の一覧で org の一覧が分かるまで、使わずに持っておく。
    private var savedOrg: String?
    /// org を all に戻したあとの、キューのほかの読み直し。テストが待つために持つ。
    private(set) var fallbackTask: Task<Void, Never>?
    /// 操作のあとの、ボードの読み直し。テストが待つために持つ。
    private(set) var boardTask: Task<Void, Never>?

    public init(defaults: UserDefaults = .standard, toasts: ToastCenter) {
        self.defaults = defaults
        self.toasts = toasts
        view = defaults.string(forKey: Self.lastViewKey).flatMap(AppView.init(rawValue:)) ?? .queue
        savedOrg = defaults.string(forKey: Self.lastOrgKey).flatMap { $0.isEmpty ? nil : $0 }
        // 持ち主が無いときは、どの要求とも合わない範囲を返し、結果を捨てさせる
        let nowhere = LoadGate.Scope(generation: -1, org: nil, view: .queue, showAll: false)
        queue = QueueModel(toasts: toasts, currentScope: { nowhere })
        requests = RequestsModel(toasts: toasts, currentScope: { nowhere })
        plans = PlansModel(toasts: toasts, currentScope: { nowhere })
        board = BoardModel(toasts: toasts, currentScope: { nowhere })
        // org 別が既定（app.js:180）
        queue.grouped = defaults.object(forKey: Self.queueGroupedKey) as? Bool ?? true
        queue.currentScope = { [weak self] in self?.scope ?? nowhere }
        requests.currentScope = { [weak self] in self.map { $0.scope(showAll: $0.requests.showAll) } ?? nowhere }
        plans.currentScope = { [weak self] in self.map { $0.scope(showAll: $0.plans.showAll) } ?? nowhere }
        // 呼ばれたその場で org を変える。loadList は、戻った直後の範囲で読み直すかを決めるため
        queue.onOrgFallback = { [weak self] in
            guard let self else { return }
            org = nil
            // ほかの 3 つも読み直す。次の回を待つと、無くなった org の中身が残る
            fallbackTask = Task { await self.load([.requests, .plans, .board]) }
        }
        // 後回しの開け閉めは手元で描くだけなので、範囲に入れない
        board.currentScope = { [weak self] in self?.scope(showAll: false) ?? nowhere }
        board.onShownItemChange = { [weak self] key in
            // ほかの表示では、キューで選んでいる項目と詳細に触らない。ボードに戻ったときに setView が出す
            guard let self, view == .board else { return }
            queue.showOnBoard(key)
        }
        queue.onItemMissing = { [weak self] key in
            guard let self, view == .board, board.shownItem == key else { return }
            board.itemMissing(key)
            reloadBoardInBackground()
        }
        let onPosting: @MainActor () -> Void = { [weak self] in self?.board.invalidateLoads() }
        let onPosted: @MainActor () -> Void = { [weak self] in self?.reloadBoardInBackground() }
        queue.onPosting = onPosting
        queue.onPosted = onPosted
        requests.onPosting = onPosting
        requests.onPosted = onPosted
        let onForbidden: @MainActor () -> Void = { [weak self] in self?.forbidden = true }
        queue.onForbidden = onForbidden
        requests.onForbidden = onForbidden
        plans.onForbidden = onForbidden
        board.onForbidden = onForbidden
    }

    public convenience init(defaults: UserDefaults = .standard) {
        self.init(defaults: defaults, toasts: ToastCenter())
    }

    /// キューの今の範囲。読み直しの結果は、要求を出したときとこれが同じときだけ使う（設計 8.4）。
    public var scope: LoadGate.Scope { scope(showAll: queue.showAll) }

    /// 「…も表示」は表示ごとに持つので、範囲も表示ごとに作る。
    private func scope(showAll: Bool) -> LoadGate.Scope {
        LoadGate.Scope(generation: generation, org: org, view: view, showAll: showAll)
    }

    // MARK: つながり

    /// `hcq serve` につながった（起動し直したときも）。新しい generation で全部を読み直す（設計 6.6、8.7）。
    public func connected(_ api: any HcqAPI, generation: Int) async {
        self.generation = generation
        forbidden = false
        queue.api = api
        requests.api = api
        plans.api = api
        board.api = api
        // 切れたあとに届いた詳細は、前のプロセスで読んだもの。generation が変わる前に届くので、LoadGate では捨てられない。
        // 新しいプロセスで読み直すまで、項目への操作を受け付けないため、ここでも捨てる（設計 6.6）
        forgetLoaded()
        // 隠れているあいだは読まない。見えたときに becameVisible が読む
        guard visible, !stopped else { return }
        await loadAll()
    }

    /// つながりが切れた。止まったプロセスに読みに行き、3 秒ごとに失敗を出すのを防ぐ。
    /// 前のプロセスで読んだ詳細も捨てる。つながり直して読み直すまで、項目への操作を受け付けないため（設計 6.6）。
    public func disconnected() {
        queue.api = nil
        requests.api = nil
        plans.api = nil
        board.api = nil
        forgetLoaded()
    }

    private func forgetLoaded() {
        queue.forgetDetail()
        requests.forget()
        plans.forget()
        board.forget()
    }

    /// 前回の org を、サーバーが返した org の一覧に当てる。無ければ all。綴りだけ違うなら、一覧の綴りにする。
    /// 保存した値は書き換えない。org がまたできたら、次に開いたときに戻るため。
    public func restoreSaved(orgs: [String]) {
        guard let saved = savedOrg else { return }
        savedOrg = nil
        org = orgs.first { $0 == saved } ?? orgs.first { $0.caseInsensitiveCompare(saved) == .orderedSame }
    }

    // MARK: 読み直し

    /// 1 秒ごとに呼ぶ。見えていないとき、つながっていないときは読まない（設計 8.7）。
    public func tick(second: Int) async {
        guard visible, queue.api != nil else { return }
        await load(PollPlan.due(at: second, view: view))
    }

    /// ウィンドウが見えるようになった。次の回を待たずに読む。⌘+Tab で戻ったときに古い中身を出さないため（設計 8.7）。
    public func becameVisible() async {
        visible = true
        guard !stopped, queue.api != nil else { return }
        await loadAll()
    }

    /// 起動したとき、つながり直したとき、org を変えたときは、全部を読む（app.js:95-105、設計 8.7）。
    private func loadAll() async {
        if savedOrg != nil {
            // 前回の org に戻すかは、キューの一覧を読むと決まる。進行中とボードは hc か rex を呼ぶので、決まる前には読まない。
            // 戻したときは、loadList が全部を読んでいる
            await loadList()
            if org == nil { await load([.requests, .plans, .board]) }
        } else {
            await load([.items, .requests, .plans, .board])
        }
    }

    /// 同時に読む。進行中とボードは hc か rex を呼ぶので遅く、順に読むと、キューの表示が待たされるため。
    /// 終了の途中は読まない（設計 6.5）。
    private func load(_ kinds: Set<LoadGate.ResourceKind>) async {
        guard !stopped else { return }
        async let items: Void = kinds.contains(.items) ? loadList() : ()
        async let requests: Void = kinds.contains(.requests) ? self.requests.load(scope: self.requests.currentScope()) : ()
        async let plans: Void = kinds.contains(.plans) ? self.plans.load(scope: self.plans.currentScope()) : ()
        async let board: Void = kinds.contains(.board) ? loadBoard() : ()
        _ = await (items, requests, plans, board)
    }

    /// ボードと、ボードで開いている項目の詳細を読む（app.js:983-985）。終了の途中は読まない（設計 6.5）。
    private func loadBoard(toastFailures: Bool = true) async {
        guard !stopped else { return }
        await board.load(scope: board.currentScope(), toastFailures: toastFailures)
        await loadBoardDetail(toastFailures: toastFailures)
    }

    private func loadBoardDetail(toastFailures: Bool) async {
        guard !stopped, view == .board, board.shownItem != nil else { return }
        await queue.loadDetail(scope: scope, toastFailures: toastFailures)
    }

    /// 操作のあとに、ボードを出していれば読み直す（app.js:510-514、1118-1122）。
    /// 終わりを待たせない。ボードは hc か rex を呼ぶので遅く、待つと、回答のあとにコメント欄を出るのが遅れるため。
    /// 開いている項目の詳細は、ボードを待たずに先にも読む。
    private func reloadBoardInBackground() {
        guard view == .board else { return }
        boardTask = Task {
            async let detail: Void = loadBoardDetail(toastFailures: false)
            async let board: Void = loadBoard(toastFailures: false)
            _ = await (detail, board)
        }
    }

    /// 終了の途中は読まない（設計 6.5）。
    private func loadList() async {
        guard !stopped else { return }
        await queue.loadList(scope: scope)
        // 一覧を初めて読めたら、前回の org に戻す。最初の読み込みが失敗しても、次に読めた回で戻す
        guard savedOrg != nil, queue.listLoaded else { return }
        restoreSaved(orgs: queue.orgs)
        if org != nil { await loadAll() }
    }

    /// 終了の途中で呼ぶ。読み直しと新しい操作を止める（設計 6.5）。
    public func stop() {
        stopped = true
    }

    /// 送っている途中の POST の応答を待つ。切ると、hc の配達も止まるため（設計 6.5）。
    public func waitForPosts() async {
        while !queue.busy.isEmpty || !requests.busy.isEmpty {
            try? await Task.sleep(for: .milliseconds(50))
        }
    }

    // MARK: 人の操作

    public func setOrg(_ next: String?) async {
        let next = next.flatMap { $0.isEmpty ? nil : $0 }
        // 人が選んだ org を、あとから前回の org で上書きしない
        savedOrg = nil
        org = next
        if let next { defaults.set(next, forKey: Self.lastOrgKey) } else { defaults.removeObject(forKey: Self.lastOrgKey) }
        await loadAll()
    }

    /// all → org1 → org2 … の並びで delta だけ動かす（app.js:107-113）。
    public func switchOrg(_ delta: Int) async {
        let scopes: [String?] = [nil] + queue.orgs.map { Optional($0) }
        let i = scopes.firstIndex(of: org) ?? 0
        await setOrg(scopes[((i + delta) % scopes.count + scopes.count) % scopes.count])
    }

    public func setView(_ next: AppView) async {
        guard next != view else { return }
        view = next
        queue.comment.leave() // app.js:553
        defaults.set(next.rawValue, forKey: Self.lastViewKey)
        if next == .queue {
            // 前に出していた詳細は古い。読み直すまで、項目への操作を受け付けない（app.js:560）
            queue.forgetDetail()
            await loadList()
        } else if next == .board {
            // 開いたままの項目は、遅いボードを待たずに読み直す。無ければ、キューで出していた詳細を捨てる（app.js:561）
            queue.showOnBoard(board.shownItem)
            await loadBoard()
        }
    }

    /// 表示を順に切り替える（app.js:565-568）。
    public func switchView(_ delta: Int) async {
        let views = AppView.allCases
        let i = views.firstIndex(of: view) ?? 0
        await setView(views[((i + delta) % views.count + views.count) % views.count])
    }

    /// 出している表示の「…も表示」を切り替える（app.js:612-618）。
    public func toggleShowAll() async {
        switch view {
        case .queue:
            queue.showAll.toggle()
            await loadList()
        case .requests:
            requests.showAll.toggle()
            await load([.requests])
        case .plans:
            plans.showAll.toggle()
            await load([.plans])
        case .board: board.toggleFold()
        }
    }

    /// 進行中の依頼に紐づいた項目を、キューの表示で開く（app.js:834-841）。ボードでは BoardModel.openItem で、ボードの中で開く。
    public func openItem(_ it: Item) async {
        queue.prepareToOpen(it)
        await setView(.queue)
    }

    /// 一覧の並べ方（org 別 / 優先度順。app.js:191-199）。
    public func openRequest(_ p: BoardProgress) async {
        requests.select(p.key)
        await setView(.requests)
    }

    public func setGrouped(_ grouped: Bool) {
        queue.grouped = grouped
        defaults.set(grouped, forKey: Self.queueGroupedKey)
    }

    /// 出している表示の一覧で、次 / 前を選ぶ（app.js:398-406）。
    public func move(_ delta: Int) {
        switch view {
        case .queue: queue.select(selectionAfterMove(queue.selection, order: queue.items.map(\.key), delta: delta))
        case .requests: requests.move(delta)
        case .plans: plans.move(delta)
        case .board: board.move(delta)
        }
    }

    // MARK: 操作の対象

    /// 画面に出ている項目の詳細。項目への操作は、これにだけ効かせる（設計 8.4）。選び直して、まだ読めていないあいだは nil。
    public var shownDetail: ItemDetail? {
        guard queue.detailMatchesSelection, let d = queue.detail else { return nil }
        switch view {
        case .queue: return d
        case .board: return board.shownItem == d.key ? d : nil
        case .requests, .plans: return nil
        }
    }

    /// 画面に詳細が出ている依頼。依頼への操作は、これにだけ効かせる。
    public var shownRequest: RequestView? {
        switch view {
        case .requests: requests.selected
        case .board: board.shownRequest
        case .queue, .plans: nil
        }
    }
}
