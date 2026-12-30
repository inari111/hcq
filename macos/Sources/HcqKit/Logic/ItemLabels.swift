import Foundation

public enum ItemLabels {
    /// 一覧の行に付ける届けの印（app.js:155-170）。届けが無い項目は、notice があっても出さない。
    public static func deliveryTag(_ it: Item) -> String? {
        guard let d = it.delivery else { return nil }
        if d.state == "undelivered" { return "未配達" }
        if d.state == "delivered" { return "配達済み" }
        if it.notice == "unread" { return "司令塔が未読" }
        if it.notice == "queued" { return "知らせる前" }
        return nil
    }

    /// 詳細に出す届けの行（app.js:172-177）。時刻は ja-JP の `toLocaleTimeString` に合わせて H:mm:ss。
    public static func deliveryNote(_ it: Item, timeZone: TimeZone = .current) -> String? {
        guard let d = it.delivery else { return nil }
        if d.state == "undelivered" { return "届いていない: \(d.error)（d で送り直す）" }
        if it.notice == "unread" {
            let f = DateFormatter()
            f.locale = Locale(identifier: "ja_JP")
            f.timeZone = timeZone
            f.dateFormat = "H:mm:ss"
            return "司令塔に知らせたが、まだ読まれていない（知らせ \(d.attempts) 回 · 最後は \(f.string(from: d.at))）"
        }
        if it.notice == "queued" { return "司令塔には、待ち受け（hcq wait）がこれから知らせる" }
        return nil
    }

    private static let changedTable: [String: String] = [
        "summary": "要約", "options": "選択肢", "recommend": "推奨",
        "body": "本文", "evidence": "証跡", "links": "リンク",
    ]

    /// やり取りの 1 件で AI が直した欄（app.js:283-285）。何も直していなければ空。
    public static func changedNames(_ changed: [String]) -> String {
        if changed.isEmpty { return "" }
        return "（\(changed.map { changedTable[$0] ?? $0 }.joined(separator: "・"))を直した）"
    }

    /// 詳細の下に出す、使えるキーの案内（app.js:325-330）。「キー 説明」の形で、最初の空白で分ける。
    /// 回答済みの項目では出さない。
    public static func keyHints(_ d: ItemDetail) -> [String] {
        guard d.status == "open" else { return [] }
        var keys: [String] = []
        if d.type == "decision" { keys.append("1〜9 選ぶ") }
        if !d.primaryAction.isEmpty { keys.append("a \(d.primaryAction)") }
        if !d.negativeAction.isEmpty { keys.append("r \(d.negativeAction)") }
        keys.append(contentsOf: ["m AI に返す", "c コメント", "s 後回し"])
        return keys
    }

    /// キューの「あなたの番 / AI 対応中」の件数（app.js:75-77）。
    public static func queueCount(_ items: [Item]) -> (yours: Int, agent: Int) {
        (items.filter { $0.turn == "user" }.count, items.filter { $0.turn == "agent" }.count)
    }

    /// 件数の表示文（app.js:77）。
    public static func queueCountText(_ items: [Item]) -> String {
        let n = queueCount(items)
        return "あなたの番 \(n.yours) · AI 対応中 \(n.agent)"
    }
}
