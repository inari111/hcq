import Foundation
import Observation

/// 表示、org、ウィンドウが見えているか、読み直しの間隔をまとめて持つ（設計 8.7）。
/// org・表示・「…も表示」は、ここを通して変える。通さないと、LoadGate の範囲が古いまま残り、古い結果を使ってしまう（設計 8.4）。
@MainActor @Observable
public final class AppModel {
    public static let lastViewKey = "lastView"
    public static let lastOrgKey = "lastOrg"
    public static let queueGroupedKey = "queueGrouped"

    /// 段階 2 で画面があるのはキューだけ。進行中・プラン・ボードは、段階 3、4 で足す。
    public static let availableViews: [AppView] = [.queue]

    public private(set) var view: AppView
    public private(set) var org: String?
    /// ウィンドウが見えているか。最小化、アプリを隠した、ほかのウィンドウに全部隠れたときは false（設計 8.7）。
    public var visible = true
    /// 403 を受けた。つながり直すまで、hcq serve を起動し直す案内を出す（設計 7.2）。
    public private(set) var forbidden = false
    /// 終了の途中。新しい読み直しと操作を受け付けない（設計 6.5）。
    public private(set) var stopped = false
    public let queue: QueueModel
    public let toasts: ToastCenter

    private var generation = 0
    private let defaults: UserDefaults
    /// 前回の org。最初の一覧で org の一覧が分かるまで、使わずに持っておく。
    private var savedOrg: String?

    public init(defaults: UserDefaults = .standard, toasts: ToastCenter) {
        self.defaults = defaults
        self.toasts = toasts
        let savedView = defaults.string(forKey: Self.lastViewKey).flatMap(AppView.init(rawValue:))
        view = savedView.flatMap { Self.availableViews.contains($0) ? $0 : nil } ?? .queue
        savedOrg = defaults.string(forKey: Self.lastOrgKey).flatMap { $0.isEmpty ? nil : $0 }
        queue = QueueModel(toasts: toasts, currentScope: { LoadGate.Scope(generation: -1, org: nil, view: .queue, showAll: false) })
        // org 別が既定（app.js:180）
        queue.grouped = defaults.object(forKey: Self.queueGroupedKey) as? Bool ?? true
        queue.currentScope = { [weak self] in
            // 持ち主が無いときは、どの要求とも合わない範囲を返し、結果を捨てさせる
            self?.scope ?? LoadGate.Scope(generation: -1, org: nil, view: .queue, showAll: false)
        }
        // 呼ばれたその場で org を変える。loadList は、戻った直後の範囲で読み直すかを決めるため
        queue.onOrgFallback = { [weak self] in self?.org = nil }
        queue.onForbidden = { [weak self] in self?.forbidden = true }
    }

    public convenience init(defaults: UserDefaults = .standard) {
        self.init(defaults: defaults, toasts: ToastCenter())
    }

    /// 今の範囲。読み直しの結果は、要求を出したときとこれが同じときだけ使う（設計 8.4）。
    public var scope: LoadGate.Scope {
        LoadGate.Scope(generation: generation, org: org, view: view, showAll: queue.showAll)
    }

    // MARK: つながり

    /// `hcq serve` につながった（起動し直したときも）。新しい generation で全部を読み直す（設計 6.6、8.7）。
    public func connected(_ api: any HcqAPI, generation: Int) async {
        self.generation = generation
        forbidden = false
        queue.api = api
        // 切れたあとに届いた詳細は、前のプロセスで読んだもの。generation が変わる前に届くので、LoadGate では捨てられない。
        // 新しいプロセスで読み直すまで、項目への操作を受け付けないため、ここでも捨てる（設計 6.6）
        queue.forgetDetail()
        // 隠れているあいだは読まない。見えたときに becameVisible が読む
        guard visible, !stopped else { return }
        await loadAll()
    }

    /// つながりが切れた。止まったプロセスに読みに行き、3 秒ごとに失敗を出すのを防ぐ。
    /// 前のプロセスで読んだ詳細も捨てる。つながり直して読み直すまで、項目への操作を受け付けないため（設計 6.6）。
    public func disconnected() {
        queue.api = nil
        queue.forgetDetail()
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
        let due = PollPlan.due(at: second, view: view)
        if due.contains(.items) { await loadList() }
        // 段階 3、4 で、requests・plans・board を足す
    }

    /// ウィンドウが見えるようになった。次の回を待たずに読む。⌘+Tab で戻ったときに古い中身を出さないため（設計 8.7）。
    public func becameVisible() async {
        visible = true
        guard !stopped, queue.api != nil else { return }
        await loadAll()
    }

    /// 起動したとき、つながり直したとき、org を変えたときは、全部を読む（app.js:95-105、設計 8.7）。
    private func loadAll() async {
        await loadList()
        // 段階 3、4 で、requests・plans・board を足す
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
        while !queue.busy.isEmpty {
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
        guard next != view, Self.availableViews.contains(next) else { return }
        view = next
        queue.comment.leave() // app.js:553
        defaults.set(next.rawValue, forKey: Self.lastViewKey)
        if next == .queue { await loadList() }
    }

    /// 表示を順に切り替える（app.js:565-568）。
    public func switchView(_ delta: Int) async {
        let views = Self.availableViews
        let i = views.firstIndex(of: view) ?? 0
        await setView(views[((i + delta) % views.count + views.count) % views.count])
    }

    /// 「回答済み・後回しも表示」を切り替える（app.js:612-618）。
    public func toggleShowAll() async {
        guard view == .queue else { return }
        queue.showAll.toggle()
        await loadList()
    }

    /// 一覧の並べ方（org 別 / 優先度順。app.js:191-199）。
    public func setGrouped(_ grouped: Bool) {
        queue.grouped = grouped
        defaults.set(grouped, forKey: Self.queueGroupedKey)
    }

    /// 次 / 前の項目を選ぶ（app.js:398-406）。
    public func move(_ delta: Int) {
        let items = queue.items
        guard !items.isEmpty else { return }
        let i = items.firstIndex { $0.key == queue.selection } ?? -1
        let n = min(items.count - 1, max(0, i + delta))
        queue.select(items[n].key)
    }
}
