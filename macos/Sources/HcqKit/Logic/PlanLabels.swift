import Foundation

/// プランに出す文（app.js:893-945）。
public enum PlanLabels {
    /// org・リポジトリ・フォルダ（app.js:895-897）。org を選んでいるときは org を省く。
    public static func place(_ p: PlanView, showOrg: Bool) -> String {
        ((showOrg ? [p.org] : []) + [p.repo.isEmpty ? "-" : p.repo, p.folder]).joined(separator: " · ")
    }

    /// 一覧の 2 行目（app.js:906）。
    public static func subLine(_ p: PlanView) -> String {
        if p.missing { return "見つからない" }
        if !p.error.isEmpty { return "読めない: \(p.error)" }
        if !p.hasTodo { return "TODO 節なし" }
        return p.next.isEmpty ? "TODO は全部済み" : "次: \(p.next)"
    }

    /// 表示のボタンに出す件数（app.js:592）。
    public static func unfinishedCount(_ plans: [PlanView]) -> Int { plans.filter { !$0.finished }.count }

    /// TODO が多いときに、進み具合の後ろに付ける文。
    public static func tooManyNote(_ p: PlanView) -> String {
        p.tooMany ? "（TODO が多い: \(p.total) 行。段階か PR 1 本の粒度で 3〜7 行にする）" : ""
    }
}
