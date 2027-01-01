import Foundation

/// ボードに出す文（app.js:945-957、1124-1298）。
public enum BoardLabels {
    // MARK: 列

    public static func columnTitle(_ col: BoardColumnID) -> String {
        switch col {
        case .yourTurn: "あなたの番"
        case .check: "要確認"
        case .working: "作業中"
        case .done: "完了"
        }
    }

    public static func columnNote(_ col: BoardColumnID) -> String {
        switch col {
        case .yourTurn: "あなたの回答か作業を待っている"
        case .check: "止まっているか、届いていない"
        case .working: "司令塔か子が進めている"
        case .done: "この 7 日に終わった"
        }
    }

    /// カードの列の印。依頼の詳細では、状態の印の代わりに出す（app.js:1251、1265）。
    public static func columnTag(_ c: BoardCard) -> (text: String, style: TagStyle) {
        guard let col = BoardColumnID(rawValue: c.column) else { return (c.column, .plain) }
        return (columnTitle(col), RequestLabels.viewStyle(BoardNav.columnViewTag(col)))
    }

    /// 後回しの開け閉めのボタン（app.js:1191）。
    public static func fold(count: Int, open: Bool) -> String { "\(open ? "▼" : "▶") 後回しにしたもの \(count) 件" }

    /// 列の下の文。`isEmpty` は、畳んだ後回しも含めてカードが無いとき（app.js:1194-1195）。
    public static func columnFootnote(_ col: BoardColumnID, isEmpty: Bool, hiddenDone: Int) -> String? {
        if col == .done, hiddenDone > 0 { return "7 日より前に終わった \(hiddenDone) 件は、出していない" }
        return isEmpty ? "なし" : nil
    }

    /// 子を読めなかった org（app.js:1124-1129）。読めない org では、止まった子を要確認に出せない。
    public static func childErrorNote(_ errors: [String: String]) -> String {
        errors.isEmpty ? "" : "子の状態を読めない: \(errors.keys.sorted().joined(separator: ", "))（止まった子は要確認に出ない）"
    }

    // MARK: カード

    /// カードの種類。待ち受けが動いていない org のカードは、題で分かるので出さない。
    public static func kind(_ c: BoardCard) -> String? {
        switch c.kind {
        case "request": "依頼"
        case "item": "項目"
        case "child": "子"
        default: nil
        }
    }

    /// org の印の 1 文字（app.js:1208）。
    public static func initial(org: String) -> String { org.unicodeScalars.first.map { String($0).uppercased() } ?? "" }

    public static func todo(_ c: BoardCard) -> String? { c.actionLabel.isEmpty ? nil : "すること: \(c.actionLabel)" }

    public static func liveChildren(_ c: BoardCard) -> [BoardChild] { c.children.filter(\.live) }

    public static func child(_ k: BoardChild) -> String {
        "\(k.name.isEmpty ? "名前の無い子" : k.name) \(k.status.isEmpty ? "状態の報告なし" : k.status)"
    }

    /// プランの進み具合。TODO が無ければ nil（app.js:1221-1222）。
    public static func plan(_ c: BoardCard) -> (text: String, done: Int, total: Int)? {
        guard let p = c.request?.planProgress, p.total > 0 else { return nil }
        return ("プラン \(p.done)/\(p.total)", p.done, p.total)
    }

    /// 項目の種類を、あなたがすることの語にする。知らない種類は、そのまま出す。
    public static func typeName(_ type: String) -> String {
        switch type {
        case "decision": "選ぶ"
        case "review": "読んで承認"
        case "commit": "承認"
        case "user-action": "作業する"
        case "blocked": "止まっている"
        case "idea": "案"
        case "fyi": "お知らせ"
        default: type
        }
    }

    public static func requestLine(_ c: BoardCard) -> String? { c.requestTitle.isEmpty ? nil : "依頼: \(c.requestTitle)" }

    // MARK: 進行状況の欄

    /// 子の状態と、子が自分で報告した文。文が無ければ状態だけにする。どこまで進んだかの記録は無いので、% は出さない。
    public static func crew(_ m: CrewMember) -> (state: String, detail: String) {
        let state = switch m.status {
        case "working": "作業中"
        case "blocked": m.stopReason.isEmpty ? "止まっている" : "止まっている: \(m.stopReason)"
        case "error": "エラーで止まっている"
        case "done", "idle": "次の指示を待っている"
        case "": "状態の報告なし"
        default: m.status
        }
        return (state, m.activity)
    }

    /// 進み具合の棒 1 本。
    public struct Bar: Equatable, Sendable {
        public let label: String
        public let done: Int
        public let total: Int
    }

    /// 計画の済んだ TODO と、回答した項目。無いほうは出さない。
    public static func progressBars(_ p: BoardProgress) -> [Bar] {
        [Bar(label: "計画", done: p.planDone, total: p.planTotal), Bar(label: "回答", done: p.answered, total: p.items)]
            .filter { $0.total > 0 }
    }

    /// 計画の、次の作業。
    public static func nextStep(_ p: BoardProgress) -> String? {
        if p.planTotal == 0 { return p.items == 0 ? "項目も計画もまだ無い" : nil }
        return p.planNext.isEmpty ? "計画の TODO は全部済み" : "次: \(p.planNext)"
    }

    // MARK: 詳細

    /// 依頼の中で開いた項目から、依頼に戻るボタン（app.js:1262）。
    public static func backToRequest(_ c: BoardCard) -> String { "← 依頼「\(c.title)」に戻る（Esc）" }

    /// Enter で開く項目の案内（app.js:1267、1273-1278）。
    public static func enterHint(_ c: BoardCard) -> String? {
        BoardNav.requestTarget(c) == nil ? nil : "Enter あなたを待っている項目を開く"
    }

    /// 子と、待ち受けが動いていない org のカードの詳細の文（app.js:1287-1298）。
    public static func otherDetail(_ c: BoardCard, now: Date) -> [String] {
        switch c.kind {
        case "child":
            guard let k = c.children.first else { return [] }
            let since = k.statusAt.map { "（\(RequestLabels.since($0, now: now))から）" } ?? ""
            return ["状態: \(k.status.isEmpty ? "報告なし" : k.status)\(since)",
                    "どの依頼にも紐づいていない子。依頼の作業なら、司令塔に、依頼に紐づけてもらう"]
        case "org":
            let since = c.at.map { "（いちばん古いものは \(RequestLabels.since($0, now: now))から残っている）" } ?? ""
            return ["\(c.org) の待ち受け（hcq wait）が動いていない。回答と、依頼を閉じた知らせは、待ち受けが司令塔に知らせるまで届かない\(since)"]
        default:
            return []
        }
    }
}
