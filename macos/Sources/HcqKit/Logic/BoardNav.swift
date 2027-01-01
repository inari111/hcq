import Foundation

/// ボードの列。左から並べる順（internal/overview/kanban.go の Column*、app.js:946-951）。
public enum BoardColumnID: String, CaseIterable, Sendable {
    case yourTurn = "your-turn", check, working, done
}

/// ボードで選ぶカードと、開くものの判断（app.js:953-1134、1268-1279）。
public enum BoardNav {
    /// カードを見分ける名前。名前の無い子は id が空なので、並びの番号で見分ける（app.js:967-968）。
    public static func cardKey(_ c: BoardCard, index: Int) -> String {
        "\(c.kind)/\(c.org)/\(c.id.isEmpty ? "#\(index)" : c.id)"
    }

    /// カードに key を付ける。子の id は名前なので、同じ名前の子は key が重なる。重なったままだと、
    /// 画面が 1 枚しか描かず、j で次へ進めないので、2 枚目からに並びの番号を足す。
    static func keyed(_ cards: [BoardCard]) -> [BoardCard] {
        var used: Set<String> = []
        return cards.enumerated().map { i, card in
            var c = card
            c.key = cardKey(c, index: i)
            if !used.insert(c.key).inserted {
                c.key += "#\(i)"
                used.insert(c.key)
            }
            return c
        }
    }

    /// 列のカードのうち、選べるもの。畳んだ後回しは、開いているときだけ（app.js:1001-1005）。
    public static func column(_ cards: [BoardCard], _ col: BoardColumnID, foldOpen: Bool) -> [BoardCard] {
        column(cards, col.rawValue, foldOpen: foldOpen)
    }

    private static func column(_ cards: [BoardCard], _ col: String, foldOpen: Bool) -> [BoardCard] {
        cards.filter { $0.column == col && (foldOpen || !$0.folded) }
    }

    /// 左の列から見て最初のカード（app.js:1007-1014）。
    static func firstCard(_ cards: [BoardCard], foldOpen: Bool) -> BoardCard? {
        for col in BoardColumnID.allCases {
            if let c = column(cards, col, foldOpen: foldOpen).first { return c }
        }
        return nil
    }

    /// 選んでいるカードの、列の中で見えている高さ。
    static func row(of key: String?, cards: [BoardCard], foldOpen: Bool) -> Int {
        guard let c = cards.first(where: { $0.key == key }) else { return 0 }
        return column(cards, c.column, foldOpen: foldOpen).firstIndex { $0.key == key } ?? 0
    }

    /// j / k。同じ列の中で動く。選んでいなければ、最初のカード（app.js:1077-1084）。
    static func move(from key: String?, delta: Int, cards: [BoardCard], foldOpen: Bool) -> String? {
        guard let c = cards.first(where: { $0.key == key }) else { return firstCard(cards, foldOpen: foldOpen)?.key }
        return selectionAfterMove(key, order: column(cards, c.column, foldOpen: foldOpen).map(\.key), delta: delta)
    }

    /// h / l。空の列を飛ばし、隣の列の同じ高さのカードへ。短ければ最後のカード。動けなければ nil（app.js:1086-1095）。
    public static func moveColumn(from key: String?, delta: Int, cards: [BoardCard], foldOpen: Bool) -> String? {
        let columns = BoardColumnID.allCases
        let column = cards.first { $0.key == key }?.column
        let row = row(of: key, cards: cards, foldOpen: foldOpen)
        var i = (columns.firstIndex { $0.rawValue == column } ?? -1) + delta
        while columns.indices.contains(i) {
            let cs = Self.column(cards, columns[i], foldOpen: foldOpen)
            if !cs.isEmpty { return cs[min(row, cs.count - 1)].key }
            i += delta
        }
        return nil
    }

    /// 読み直したあとに選ぶカード（app.js:970-979）。`oldRow` は、読み直す前の高さ。
    /// カードが無くなったら、左から最初のカード。畳まれて見えなくなったら、同じ列の同じ高さ。どちらも詳細を閉じる。
    public static func reselectAfterLoad(
        old: String?, oldRow: Int, cards: [BoardCard], foldOpen: Bool
    ) -> (key: String?, closeDetail: Bool) {
        guard let c = cards.first(where: { $0.key == old }) else { return (firstCard(cards, foldOpen: foldOpen)?.key, true) }
        return reselectIfHidden(c, row: oldRow, cards: cards, foldOpen: foldOpen)
    }

    /// Tab で畳んだあとに選ぶカード。畳んだ中のカードなら、同じ列の見えている最後のカード（app.js:1097-1103）。
    public static func reselectAfterFold(sel: String?, cards: [BoardCard]) -> (key: String?, closeDetail: Bool) {
        guard let c = cards.first(where: { $0.key == sel }) else { return (sel, false) }
        return reselectIfHidden(c, row: .max, cards: cards, foldOpen: false)
    }

    /// 詳細を開いたままにすると、そのあとのキー（a など）が、見えないカードの項目に効くため閉じる（app.js:1105-1116）。
    private static func reselectIfHidden(
        _ c: BoardCard, row: Int, cards: [BoardCard], foldOpen: Bool
    ) -> (key: String?, closeDetail: Bool) {
        guard c.folded, !foldOpen else { return (c.key, false) }
        let cs = column(cards, c.column, foldOpen: false)
        return ((cs.isEmpty ? firstCard(cards, foldOpen: false) : cs[min(row, cs.count - 1)])?.key, true)
    }

    /// 依頼の詳細で Enter を押したときに開く、あなたを待っている項目（app.js の requestTarget）。
    public static func requestTarget(_ c: BoardCard) -> ItemKey? {
        guard c.kind == "request", let w = c.waiting.first else { return nil }
        return ItemKey(org: c.org, id: w.id)
    }

    /// 完了にできるのは、終わっていない依頼のカードだけ（app.js:1131-1133）。
    public static func closable(_ c: BoardCard) -> Bool {
        c.kind == "request" && c.request.map { !$0.isClosed } ?? false
    }

    /// 列に当たる、進行中の表示上の状態。印の色を進行中とそろえる（app.js:957）。
    public static func columnViewTag(_ col: BoardColumnID) -> String {
        switch col {
        case .yourTurn: "your-turn"
        case .check: "stale"
        case .working: "working"
        case .done: "done"
        }
    }

    /// org の印の色の番号（0〜4）。Web 版と同じ org が同じ色になるよう、同じハッシュを使う（app.js:1205）。
    public static func orgColorIndex(_ org: String) -> Int {
        Int(org.unicodeScalars.reduce(UInt32(0)) { $0 &* 31 &+ $1.value } % 5)
    }

    /// 表示のボタンに出す件数。「あなたの番」に見えているカードの枚数（app.js:595）。
    public static func yourTurnCount(_ cards: [BoardCard]) -> Int { column(cards, .yourTurn, foldOpen: false).count }

    /// カードが、あなたを待っている項目のものなら、その項目。
    static func waitingItem(_ c: BoardCard) -> ItemKey? {
        c.kind == "item" && c.column == BoardColumnID.yourTurn.rawValue ? ItemKey(org: c.org, id: c.id) : nil
    }

    /// カードに出す要約。次に答えるカード（あなたの番の先頭）にだけ出す。
    public static func summary(_ c: BoardCard, in cards: [BoardCard]) -> String? {
        guard !c.summary.isEmpty, c.key == column(cards, .yourTurn, foldOpen: false).first?.key else { return nil }
        return c.summary
    }

    /// 列が変わったカードの key。画面が、前の場所から今の場所へ動かす。
    public static func moved(from old: [BoardCard], to new: [BoardCard]) -> [String] {
        let columns = Dictionary(old.map { ($0.key, $0.column) }) { first, _ in first }
        return new.filter { c in columns[c.key].map { $0 != c.column } ?? false }.map(\.key)
    }

    /// 進行状況の欄の幅。
    public static let sideWidth: Double = 290

    /// 進行状況の欄を出すか。`detail` は、開いている詳細の幅。残りに列が 3 つ入らないほど狭ければ出さない。
    public static func showsSide(width: Double, detail: Double) -> Bool { width - detail - sideWidth >= 680 }
}
