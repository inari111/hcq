import Foundation
import Testing
@testable import HcqKit

@Suite(.timeLimit(.minutes(1))) struct BoardLabelsTests {
    private let now = GoTime.parse("2026-11-12T10:00:00+09:00")!

    @Test func columnHeads() {
        #expect(BoardColumnID.allCases.map(BoardLabels.columnTitle) == ["あなたの番", "要確認", "作業中", "完了"])
        #expect(BoardColumnID.allCases.map(BoardLabels.columnNote)
            == ["あなたの回答か作業を待っている", "止まっているか、届いていない", "司令塔か子が進めている", "この 7 日に終わった"])
    }

    @Test func notes() {
        #expect(BoardLabels.childErrorNote([:]) == "")
        #expect(BoardLabels.childErrorNote(["beta": "x", "acme": "y"]) == "子の状態を読めない: acme, beta（止まった子は要確認に出ない）")
        #expect(BoardLabels.fold(count: 2, open: false) == "▶ 後回しにしたもの 2 件")
        #expect(BoardLabels.fold(count: 2, open: true) == "▼ 後回しにしたもの 2 件")
        // 完了の列に隠した件数があれば、「なし」の代わりに出す（app.js:1194-1195）
        #expect(BoardLabels.columnFootnote(.done, isEmpty: true, hiddenDone: 3) == "7 日より前に終わった 3 件は、出していない")
        #expect(BoardLabels.columnFootnote(.done, isEmpty: false, hiddenDone: 3) == "7 日より前に終わった 3 件は、出していない")
        #expect(BoardLabels.columnFootnote(.done, isEmpty: true, hiddenDone: 0) == "なし")
        #expect(BoardLabels.columnFootnote(.check, isEmpty: true, hiddenDone: 3) == "なし")
        #expect(BoardLabels.columnFootnote(.check, isEmpty: false, hiddenDone: 0) == nil)
    }

    @Test func cardTexts() {
        #expect(BoardLabels.kind(makeCard("i", kind: "item")) == "項目")
        #expect(BoardLabels.kind(makeCard("c", kind: "child")) == "子")
        #expect(BoardLabels.kind(makeCard("r")) == "依頼")
        #expect(BoardLabels.kind(makeCard("o", kind: "org")) == nil)
        #expect(BoardLabels.todo(makeCard("r", extra: ["action_label": "送り直す"])) == "すること: 送り直す")
        #expect(BoardLabels.todo(makeCard("r")) == nil)
        #expect(BoardLabels.backToRequest(makeCard("r")) == "← 依頼「t-r」に戻る（Esc）")
        #expect(BoardLabels.initial(org: "acme") == "A")

        let kids = makeCard("r", extra: ["children": [
            ["name": "a", "live": true, "status": "working"], ["name": "", "live": true], ["name": "gone", "live": false],
        ] as [[String: Any]]])
        #expect(BoardLabels.liveChildren(kids).map(BoardLabels.child) == ["a working", "名前の無い子 状態の報告なし"])

        let plan = makeCard("r", request: ["plan_progress": makePlanJSON()])
        #expect(BoardLabels.plan(plan)?.text == "プラン 1/3")
        #expect(BoardLabels.plan(makeCard("r", request: ["plan_progress": makePlanJSON("/p", ["total": 0])])) == nil)
    }

    // 子と、待ち受けが動いていない org の短い詳細（app.js:1288-1298）
    @Test func otherDetails() {
        let child = makeCard("c", kind: "child", extra: ["children": [
            ["name": "c", "live": true, "status": "idle", "status_at": "2026-11-12T09:30:00+09:00"] as [String: Any]]])
        #expect(BoardLabels.otherDetail(child, now: now)
            == ["状態: idle（30 分前から）", "どの依頼にも紐づいていない子。依頼の作業なら、司令塔に、依頼に紐づけてもらう"])
        let silent = makeCard("c", kind: "child", extra: ["children": [["name": "c", "live": true] as [String: Any]]])
        #expect(BoardLabels.otherDetail(silent, now: now).first == "状態: 報告なし")
        let org = makeCard("acme", kind: "org", org: "acme", extra: ["at": "2026-11-12T08:00:00+09:00"])
        #expect(BoardLabels.otherDetail(org, now: now)
            == ["acme の待ち受け（hcq wait）が動いていない。回答と、依頼を閉じた知らせは、待ち受けが司令塔に知らせるまで届かない（いちばん古いものは 2 時間前から残っている）"])
    }

    // 記録に文が無いときは、分かっている状態だけを出す。推測の文や % は出さない
    @Test func crewFallsBackWhenNoActivity() {
        func texts(_ extra: [String: Any]) -> [String] {
            let m = makeBoardResponse([], crew: [["org": "alpha", "name": "c"].merging(extra) { $1 }]).crew[0]
            let t = BoardLabels.crew(m)
            return [t.state, t.detail]
        }
        #expect(texts(["status": "working", "activity": "テストを実行している"]) == ["作業中", "テストを実行している"])
        #expect(texts(["status": "working"]) == ["作業中", ""])
        #expect(texts(["status": "blocked", "activity": "どちらにしますか", "stop_reason": "質問への答えを待っている"])
            == ["止まっている: 質問への答えを待っている", "どちらにしますか"])
        #expect(texts(["status": "blocked"]) == ["止まっている", ""])
        #expect(texts(["status": "error"]) == ["エラーで止まっている", ""])
        #expect(texts(["status": "idle"]) == ["次の指示を待っている", ""])
        #expect(texts(["status": "done"]) == ["次の指示を待っている", ""])
        #expect(texts([:]) == ["状態の報告なし", ""])
    }

    @Test func progressShowsAnsweredPlanAndNext() {
        func bars(_ extra: [String: Any]) -> ([BoardLabels.Bar], String?) {
            let p = makeBoardResponse([], progress: [["org": "alpha", "id": "r", "title": "t", "answered": 0, "items": 0].merging(extra) { $1 }]).progress[0]
            return (BoardLabels.progressBars(p), BoardLabels.nextStep(p))
        }
        let both = bars(["answered": 5, "items": 15, "plan_done": 2, "plan_total": 7, "plan_next": "段階 3"])
        #expect(both.0 == [.init(label: "計画", done: 2, total: 7), .init(label: "回答", done: 5, total: 15)])
        #expect(both.1 == "次: 段階 3")
        let items = bars(["answered": 1, "items": 2])
        #expect(items.0 == [.init(label: "回答", done: 1, total: 2)])
        #expect(items.1 == nil)
        #expect(bars(["plan_done": 7, "plan_total": 7]).1 == "計画の TODO は全部済み")
        let none = bars([:])
        #expect(none.0.isEmpty)
        #expect(none.1 == "項目も計画もまだ無い")
    }

    @Test func itemCardTexts() {
        #expect(["decision", "review", "commit", "user-action", "blocked", "idea", "fyi", "new"].map(BoardLabels.typeName)
            == ["選ぶ", "読んで承認", "承認", "作業する", "止まっている", "案", "お知らせ", "new"])
        #expect(BoardLabels.requestLine(makeCard("i", kind: "item", extra: ["request_id": "r", "request_title": "移行"])) == "依頼: 移行")
        #expect(BoardLabels.requestLine(makeCard("i", kind: "item")) == nil)
    }
}
