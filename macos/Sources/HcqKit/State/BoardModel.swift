import Foundation
import Observation

/// ボードのカード、選んだカード、開いている詳細（app.js:12-13、958-1170）。
/// 項目の詳細そのものは QueueModel が持つ。ここは、どの項目を出すかだけを決めて知らせる。
@MainActor @Observable
public final class BoardModel {
    public var api: (any HcqAPI)?
    public var currentScope: @MainActor () -> LoadGate.Scope
    /// 403 は token か Origin の誤り。hcq serve を起動し直す案内は app 側が出す（設計 7.2）。
    public var onForbidden: (@MainActor () -> Void)?
    /// 詳細に出す項目が替わった。同じ項目のままなら呼ばない。呼ぶと、書きかけのコメント欄が作り直されるため。
    var onShownItemChange: (@MainActor (ItemKey?) -> Void)?

    public private(set) var cards: [BoardCard] = []
    /// 動いている子
    public private(set) var crew: [CrewMember] = []
    /// 終わっていない依頼の進み具合
    public private(set) var progress: [BoardProgress] = []
    public private(set) var hiddenDone = 0
    public private(set) var childErrors: [String: String] = [:]
    /// ボードの代わりに出す文。ボードを出すもとが無い構成のとき（設計 7.2）
    public private(set) var loadError: String?
    public private(set) var loaded = false
    /// 選んだカードの key
    public private(set) var selection: String?
    /// 詳細を開いているか
    public private(set) var open = false
    /// 依頼のカードの詳細の中で開いた項目
    public private(set) var openedItem: ItemKey?
    /// 畳んだ後回しを開いているか
    public private(set) var foldOpen = false
    /// ボードを読み始めてから来て、まだカードを開いていない項目。画面が「新しい」の印を付ける
    public private(set) var newItems: Set<ItemKey> = []
    /// 前に読んだときに、あなたを待っていた項目と、そのときに絞っていた org。つながりが切れても残す。切れているあいだに来た項目にも印を付けるため。
    private var known: (org: String?, items: Set<ItemKey>)?
    /// ドラッグしているカードの key
    public private(set) var dragging: String?

    /// ドラッグ中に読み終えた中身。描き直すとドラッグ元のカードが消えてドラッグが途切れるので、終わるまで持っておく。
    private var held: (scope: LoadGate.Scope, data: BoardResponse)?
    private var gate = LoadGate()
    private let toasts: ToastCenter

    public init(api: (any HcqAPI)? = nil, toasts: ToastCenter, currentScope: @escaping @MainActor () -> LoadGate.Scope) {
        self.api = api
        self.toasts = toasts
        self.currentScope = currentScope
    }

    public var selected: BoardCard? { cards.first { $0.key == selection } }

    /// 詳細に出している項目。項目のカードか、依頼の詳細の中で開いた項目（app.js:1022-1028）。
    public var shownItem: ItemKey? {
        guard open, let c = selected else { return nil }
        if c.kind == "item" { return ItemKey(org: c.org, id: c.id) }
        return openedItem.flatMap { Self.links(c, $0) ? $0 : nil }
    }

    /// 詳細に出している依頼。x・d・y は、これに効く。
    public var shownRequest: RequestView? { open && shownItem == nil ? selected?.request : nil }

    private static func links(_ c: BoardCard, _ item: ItemKey) -> Bool {
        c.kind == "request" && c.request?.linkedItems.contains { $0.key == item } ?? false
    }

    // MARK: 読み込み

    /// `toastFailures` が false のときは、読めなかったことを出さない。POST の後の読み直しが、POST の結果の文を消さないため（設計 7.1）。
    public func load(scope: LoadGate.Scope, toastFailures: Bool = true) async {
        guard let api, let ticket = gate.begin(.board, scope: Self.contentScope(scope)) else { return }
        let result: Result<BoardResponse, APIError>
        do throws(APIError) { result = .success(try await api.board(org: scope.org)) }
        catch { result = .failure(error) }
        // 範囲を変えると、同じ経路の要求が 2 つ走る。古い方の結果は、ここで捨てる（設計 8.4）
        guard gate.finish(ticket, current: Self.contentScope(currentScope())) else { return }
        switch result {
        case .success(let data):
            if dragging == nil { apply(data, org: scope.org) } else { held = (Self.contentScope(scope), data) }
        case .failure(let e):
            if case .forbidden = e { onForbidden?() }
            if case .notFound = e {
                update {
                    clear()
                    selection = nil
                    open = false
                    openedItem = nil
                    loadError = e.localizedDescription
                    loaded = true
                }
            } else if toastFailures, currentScope().view == .board {
                toasts.show("ボードを読み込めない: \(e.localizedDescription)") // app.js:987
            }
        }
    }

    /// ボードの中身は、org と hcq serve のプロセスだけで決まる。表示を切り替えても、送り中の結果を捨てないようにする。
    private static func contentScope(_ s: LoadGate.Scope) -> LoadGate.Scope {
        LoadGate.Scope(generation: s.generation, org: s.org, view: .board, showAll: false)
    }

    /// 前に読んだときに無かった項目に、印を付ける。絞る org を変えたときは、増えた項目も前からあるものなので付けない。
    private func markNew(_ cards: [BoardCard], org: String?) {
        let now = Set(cards.compactMap(BoardNav.waitingItem))
        if let known, known.org == org {
            newItems = newItems.union(now.subtracting(known.items)).intersection(now)
        } else {
            newItems = []
        }
        known = (org, now)
    }

    /// 詳細に出した項目の印を消す。
    private func markSeen() {
        if let item = shownItem { newItems.remove(item) }
    }

    private func apply(_ data: BoardResponse, org: String?) {
        let row = BoardNav.row(of: selection, cards: cards, foldOpen: foldOpen)
        update {
            cards = data.cards
            markNew(cards, org: org)
            crew = data.crew
            progress = data.progress
            hiddenDone = data.hiddenDone
            childErrors = data.childErrors
            loadError = nil
            loaded = true
            reselect(BoardNav.reselectAfterLoad(old: selection, oldRow: row, cards: cards, foldOpen: foldOpen))
            // 開いていた項目の紐づけが外れたら、依頼に戻る（app.js:978）
            if let item = openedItem, let c = selected, !Self.links(c, item) { openedItem = nil }
        }
    }

    private func reselect(_ next: (key: String?, closeDetail: Bool)) {
        selection = next.key
        guard next.closeDetail else { return }
        open = false
        openedItem = nil
    }

    /// POST の前と後に呼ぶ。POST の前の中身を返しうる読み込みを捨てる（設計 8.4）。
    func invalidateLoads() {
        gate.invalidate(.board)
        held = nil
    }

    /// つながりが切れたときに呼ぶ。前のプロセスで読んだカードには、操作を受け付けない（設計 6.6）。
    /// 選んだカードと開いていた詳細は覚えておき、読み直したら戻す。
    public func forget() {
        update {
            clear()
            loadError = nil
            loaded = false
        }
    }

    private func clear() {
        cards = []
        crew = []
        progress = []
        hiddenDone = 0
        childErrors = [:]
        dragging = nil
        held = nil
    }

    // MARK: 選ぶ・開く

    /// 状態を変え、詳細に出す項目が替わったときだけ知らせる。
    private func update(_ change: () -> Void) {
        let before = shownItem
        change()
        let after = shownItem
        if after != before { onShownItemChange?(after) }
    }

    /// 詳細を開いているときは、詳細も選んだカードに替わる（app.js:1055-1062）。
    private func select(_ key: String?) {
        guard let key, key != selection else { return }
        update {
            selection = key
            openedItem = nil
            markSeen()
        }
    }

    /// j / k
    func move(_ delta: Int) { select(BoardNav.move(from: selection, delta: delta, cards: cards, foldOpen: foldOpen)) }

    /// h / l
    public func moveColumn(_ delta: Int) {
        select(BoardNav.moveColumn(from: selection, delta: delta, cards: cards, foldOpen: foldOpen))
    }

    /// 押したカードを選んで、詳細を開く。依頼の中で項目を開いていたら、依頼に戻る（app.js:1064-1069）。
    public func openCard(_ key: String) {
        guard cards.contains(where: { $0.key == key }) else { return }
        update {
            selection = key
            openedItem = nil
            open = true
            markSeen()
        }
    }

    /// 依頼の詳細の中で、紐づいた項目を開く。ボードを離れずに回答するため（app.js:1071-1075）。
    public func openItem(_ item: ItemKey) {
        guard let c = selected, Self.links(c, item) else { return }
        update {
            openedItem = item
            open = true
            markSeen()
        }
    }

    /// Enter。詳細を開く。依頼の詳細を開いていれば、待っている項目を開く（app.js:1307-1311）。
    public func enter() {
        guard let c = selected else { return }
        if open {
            if openedItem == nil, let target = BoardNav.requestTarget(c) { openItem(target) }
        } else {
            update {
                open = true
                markSeen()
            }
        }
    }

    /// Esc。依頼の中で開いた項目からは依頼に戻り、そうでなければ詳細を閉じる（app.js:1043-1053）。
    public func escape() {
        if openedItem != nil { update { openedItem = nil } } else { closeDetail() }
    }

    /// 「閉じる」ボタン。依頼に戻らずに、詳細を閉じる。
    public func closeDetail() {
        update {
            open = false
            openedItem = nil
        }
    }

    /// 出していた項目が無くなった（404）。詳細を閉じる（設計 7.2）。
    func itemMissing(_ item: ItemKey) {
        guard shownItem == item else { return }
        escape()
    }

    /// Tab と、後回しの見出しのボタン（app.js:1097-1103）。
    public func toggleFold() {
        update {
            foldOpen.toggle()
            if !foldOpen { reselect(BoardNav.reselectAfterFold(sel: selection, cards: cards)) }
        }
    }

    // MARK: 完了の列へのドラッグ

    /// 閉じられる依頼のカードだけを動かせる（app.js:1223-1236）。
    public func beginDrag(_ key: String) {
        guard let c = cards.first(where: { $0.key == key }), BoardNav.closable(c) else { return }
        dragging = key
    }

    /// 落としたか、やめた。ドラッグ中に読み終えた中身があれば、ここで出す（app.js:1142-1150）。
    public func endDrag() {
        guard dragging != nil else { return }
        dragging = nil
        guard let h = held else { return }
        held = nil
        if h.scope == Self.contentScope(currentScope()) { apply(h.data, org: h.scope.org) }
    }

    /// 完了の列に落とした。まだ閉じられるカードなら返す。画面は、`x` と同じ確認を出す（app.js:1162-1169）。
    /// ドラッグ中に読み終えた中身で確かめ直す。司令塔が先に閉じていることがあるため。
    public func dropOnDone(_ key: String) -> BoardCard? {
        endDrag()
        return cards.first { $0.key == key && BoardNav.closable($0) }
    }
}
