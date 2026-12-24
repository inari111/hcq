import Foundation

/// 印の見た目（app.css:61-63、89、93、110-111）。色は画面の側で決める。
public enum TagStyle: Equatable, Sendable { case plain, accent, warn, ok, queued }

extension RequestView {
    /// 一覧で依頼を見分ける名前。id は org の中でしか一意でない（app.js:638）。
    public var key: String { "\(request.org)/\(request.id)" }

    /// 閉じた依頼か（app.js:593、864）。
    public var isClosed: Bool { request.state == "done" || request.state == "dropped" }
}

/// 進行中の依頼に出す文（app.js:655-877）。
public enum RequestLabels {
    // MARK: 印

    /// 表示上の状態の印（app.js:655-658）。
    public static func viewTag(_ r: RequestView) -> (text: String, style: TagStyle) {
        (r.viewLabel, viewStyle(r.view))
    }

    static func viewStyle(_ view: String) -> TagStyle {
        switch view {
        case "your-turn": .accent
        case "stale": .warn
        case "done": .ok
        default: .plain
        }
    }

    /// 閉じた知らせの届けの印（app.js:155-159、703）。
    public static func noticeTag(_ r: RequestView) -> (text: String, style: TagStyle)? {
        if r.delivery?.state == "undelivered" { return ("未配達", .warn) }
        if r.notice == "unread" { return ("司令塔が未読", .warn) }
        if r.notice == "queued" { return ("知らせる前", .queued) }
        return nil
    }

    /// 紐づいた項目の印（app.js:761-762）。
    public static func linkedItemTag(_ it: Item) -> (text: String, style: TagStyle) {
        let text = it.status != "open" ? it.status : it.turn == "agent" ? "AI 対応中" : "あなたの番"
        return (text, it.turn == "user" ? .accent : .plain)
    }

    // MARK: 子

    /// 子の状態の名前（app.js:660-663）。
    public static func childState(_ c: Terminal) -> String {
        if c.state != "live" { return c.state }
        return c.status.isEmpty ? "live" : c.status
    }

    public static func childName(_ c: Terminal) -> String { c.name.isEmpty ? c.address : c.name }

    /// 一覧の行に出す子の 1 行（app.js:695-697）。
    public static func childSummary(_ r: RequestView) -> String {
        if !r.childrenError.isEmpty { return "子: \(r.childrenFrom == "rex" ? "Rex" : "hc") から読めない" }
        if r.children.isEmpty { return "子なし" }
        let names = r.children.map { "\(childName($0)) \(childState($0))" }.joined(separator: " · ")
        return names + (r.children.contains { $0.state == "live" } ? "" : "（生きている子なし）")
    }

    /// 詳細に出す子の 1 行（app.js:752）。
    public static func childLine(_ c: Terminal) -> String {
        [childName(c), childState(c), c.title, c.cwd].enumerated()
            .filter { $0.offset < 2 || !$0.element.isEmpty }
            .map(\.element).joined(separator: "  ")
    }

    /// 詳細の「子」の下に出す案内（app.js:745-750）。読めない理由、紐づけ方、Rex で開く場所。
    public static func childrenNote(_ r: RequestView) -> String? {
        let rex = r.childrenFrom == "rex"
        if !r.childrenError.isEmpty { return "（\(r.childrenError)）" }
        if r.children.isEmpty {
            return rex
                ? "なし（Rex で動く org の子は、hcq req child \(r.id) --name <タブの名前> で紐づける）"
                : "なし（子を起こすときに hc run --label hcq.req=\(r.id) を付ける）"
        }
        return rex ? "Rex のセッション \(r.org) のタブ（開くのは Rex.app で）" : nil
    }

    /// 子を読めなかった先（app.js:666-671、607）。hc と Rex は別々に読むので、片方だけのこともある。
    public static func childErrorNote(hcError: String?, rexError: String?) -> String {
        let sources = [hcError == nil ? nil : "hc", rexError == nil ? nil : "Rex"].compactMap { $0 }
        return sources.isEmpty ? "" : "子の状態: \(sources.joined(separator: "・")) から読めない"
    }

    /// 最初の生きている子に入るコマンド（app.js:871-874）。無ければ nil。
    /// Rex で動く org の子は hcq から開かないので、画面を読む rex capture を写す。
    public static func attachCommand(_ r: RequestView) -> String? {
        guard let c = r.children.first(where: { $0.state == "live" }) else { return nil }
        return c.rex?.capture ?? "hc attach \(childName(c))"
    }

    // MARK: 時刻と進み具合

    /// 「N 分前」（app.js:676-682）。
    public static func since(_ d: Date, now: Date) -> String {
        let m = Int((now.timeIntervalSince(d) / 60).rounded(.down))
        if m < 1 { return "今" }
        if m < 60 { return "\(m) 分前" }
        if m < 60 * 24 { return "\(m / 60) 時間前" }
        return "\(m / 60 / 24) 日前"
    }

    /// 今日なら時刻だけ、それ以外は日付も出す（app.js:825-831）。
    public static func timelineTime(_ d: Date, now: Date, timeZone: TimeZone = .current) -> String {
        let c = JaDate.components(d, timeZone), today = JaDate.components(now, timeZone)
        let hm = "\(JaDate.pad(c.hour!)):\(JaDate.pad(c.minute!))"
        if (c.year, c.month, c.day) == (today.year, today.month, today.day) { return hm }
        return "\(c.month!)/\(c.day!) \(hm)"
    }

    /// TODO の進み具合（app.js:723-727）。
    public static func bar(done: Int, total: Int) -> String {
        let n = 8
        let k = total > 0 ? min(n, max(0, Int((Double(done) / Double(total) * Double(n)).rounded()))) : 0
        return "[\(String(repeating: "#", count: k))\(String(repeating: "-", count: n - k))] \(done)/\(total)"
    }

    // MARK: タイムライン

    /// 最初に出す件数（app.js:793）。
    public static let timelineLimit = 10

    private static let timelineKinds = [
        "created": "作成", "note": "メモ", "notified": "知らせ", "item": "項目",
        "comment": "打ち返し", "reply": "返事", "answer": "回答", "child": "子",
    ]

    /// 出来事の種類の名前（app.js:792）。
    public static func timelineKind(_ k: String) -> String { timelineKinds[k] ?? k }

    public static func timeline(_ r: RequestView, expanded: Bool) -> [TimelineEvent] {
        expanded ? r.timeline : Array(r.timeline.prefix(timelineLimit))
    }

    /// 残りを出す・隠すボタンの文。全部出ていれば nil（app.js:815-816）。
    public static func timelineMore(_ r: RequestView, expanded: Bool) -> String? {
        guard r.timeline.count > timelineLimit else { return nil }
        return expanded ? "古いものを隠す" : "ほか \(r.timeline.count - timelineLimit) 件を表示"
    }

    // MARK: 閉じる

    /// 閉じる前の確認の文（app.js:846）。
    public static func closeConfirmation(_ r: RequestView) -> String {
        "依頼「\(r.title)」を閉じて、司令塔（\(r.org)）に知らせますか"
    }

    /// 閉じたことを司令塔に知らせた結果（app.js:739-742）。
    public static func closeNote(_ r: RequestView, timeZone: TimeZone = .current) -> String? {
        if let d = r.delivery {
            if d.state == "undelivered" { return "閉じたことを司令塔に知らせられていない: \(d.error)（d で送り直す）" }
            if d.state == "delivered" { return "閉じたことを司令塔（\(d.to)）に知らせた" }
            if r.notice == "unread" {
                return "閉じたことを司令塔に知らせたが、司令塔がまだ片付けていない（知らせ \(d.attempts) 回 · 最後は \(JaDate.time(d.at, timeZone: timeZone))）"
            }
        }
        return r.notice == "queued" ? "閉じたことは、待ち受け（hcq wait）がこれから司令塔に知らせる" : nil
    }

    /// 上の文を赤い地で出すか。届いていないか、読まれていないとき。
    public static func closeNoteWarns(_ r: RequestView) -> Bool {
        switch r.delivery?.state {
        case "undelivered": true
        case "delivered": false
        default: r.notice == "unread"
        }
    }

    // MARK: 案内と件数

    /// 使えるキーの案内（app.js:783-787）。「キー 説明」の形で、最初の空白で分ける。
    public static func keyHints(_ r: RequestView) -> [String] {
        var keys: [String] = []
        if !r.isClosed { keys.append("x 閉じる（司令塔に知らせる）") }
        if r.delivery?.state == "undelivered" { keys.append("d 送り直す") }
        if r.children.contains(where: { $0.state == "live" }) {
            keys.append(r.childrenFrom == "rex" ? "y 子の画面を読むコマンド（rex capture）をコピー" : "y 子に入るコマンドをコピー")
        }
        return keys
    }

    /// 表示のボタンに出す件数（app.js:593）。
    public static func activeCount(_ list: [RequestView]) -> Int { list.filter { !$0.isClosed }.count }

    /// 依頼が無いときの文（app.js:689-693）。記録が無いのか、記録はあって 0 件なのかを分ける。
    public static func emptyText(enabled: Bool, isEmpty: Bool, org: String?) -> String? {
        if !enabled {
            return org.map { "\($0) は進行中の依頼を記録していない（requests ディレクトリが無い）" } ?? "進行中の依頼を記録している org が無い"
        }
        return isEmpty ? "進行中の依頼は無い" : nil
    }
}
