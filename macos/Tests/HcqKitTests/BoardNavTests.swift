import Foundation
import Testing
@testable import HcqKit

@Suite(.timeLimit(.minutes(1))) struct BoardNavTests {
    /// your-turn に 3 枚、check は空、working に 1 枚
    private let three = makeBoardResponse([
        makeCardJSON("a1", column: "your-turn"), makeCardJSON("a2", column: "your-turn"), makeCardJSON("a3", column: "your-turn"),
        makeCardJSON("w1", column: "working"),
    ]).cards

    @Test func columnIDsMatchServer() {
        #expect(BoardColumnID.allCases.map(\.rawValue) == ["your-turn", "check", "working", "done"])
    }

    // 空の列は飛ばす。移り先が短ければ最後のカード（app.js:1086-1095）
    @Test func moveSkipsEmptyAndClampsRow() {
        #expect(BoardNav.moveColumn(from: "request/alpha/a3", delta: 1, cards: three, foldOpen: false) == "request/alpha/w1")
        #expect(BoardNav.moveColumn(from: "request/alpha/w1", delta: -1, cards: three, foldOpen: false) == "request/alpha/a1")
        // 端では動かない
        #expect(BoardNav.moveColumn(from: "request/alpha/a2", delta: -1, cards: three, foldOpen: false) == nil)
        #expect(BoardNav.moveColumn(from: "request/alpha/w1", delta: 1, cards: three, foldOpen: false) == nil)
        // 選んでいなければ、l で左の列から数える
        #expect(BoardNav.moveColumn(from: nil, delta: 1, cards: three, foldOpen: false) == "request/alpha/a1")
    }

    @Test func moveKeepsRow() {
        let cards = makeBoardResponse([
            makeCardJSON("a1", column: "your-turn"), makeCardJSON("a2", column: "your-turn"),
            makeCardJSON("w1"), makeCardJSON("w2"), makeCardJSON("w3"),
        ]).cards
        #expect(BoardNav.moveColumn(from: "request/alpha/a2", delta: 1, cards: cards, foldOpen: false) == "request/alpha/w2")
    }

    // 畳んだカードだけの列は、空と同じ。開いていれば動ける
    @Test func moveSkipsFoldedColumn() {
        let cards = makeBoardResponse([
            makeCardJSON("a1", column: "your-turn"), makeCardJSON("c1", column: "check", folded: true), makeCardJSON("w1"),
        ]).cards
        #expect(BoardNav.moveColumn(from: "request/alpha/a1", delta: 1, cards: cards, foldOpen: false) == "request/alpha/w1")
        #expect(BoardNav.moveColumn(from: "request/alpha/a1", delta: 1, cards: cards, foldOpen: true) == "request/alpha/c1")
    }

    @Test func missingCardSelectsFirst() {
        // 並びが先でも、左の列のカードを選ぶ
        let cards = makeBoardResponse([makeCardJSON("w1"), makeCardJSON("a1", column: "your-turn")]).cards
        let r = BoardNav.reselectAfterLoad(old: "request/alpha/gone", oldRow: 1, cards: cards, foldOpen: false)
        #expect(r.key == "request/alpha/a1")
        #expect(r.closeDetail)
        let empty = BoardNav.reselectAfterLoad(old: "request/alpha/gone", oldRow: 1, cards: [], foldOpen: false)
        #expect(empty.key == nil)
        #expect(empty.closeDetail)
    }

    @Test func presentCardIsKept() {
        let r = BoardNav.reselectAfterLoad(old: "request/alpha/a2", oldRow: 0, cards: three, foldOpen: false)
        #expect(r.key == "request/alpha/a2")
        #expect(!r.closeDetail)
    }

    // 後回しにして畳まれたら、同じ列の同じ高さ。短ければ最後（app.js:1108-1116）
    @Test func snoozedCardKeepsRow() {
        func cards(_ rest: [String]) -> [BoardCard] {
            makeBoardResponse([makeCardJSON("w1")] + rest.map { makeCardJSON($0, column: "your-turn") }
                + [makeCardJSON("s", column: "your-turn", folded: true)]).cards
        }
        let same = BoardNav.reselectAfterLoad(old: "request/alpha/s", oldRow: 1, cards: cards(["a1", "a2", "a3"]), foldOpen: false)
        #expect(same.key == "request/alpha/a2")
        #expect(same.closeDetail)
        let short = BoardNav.reselectAfterLoad(old: "request/alpha/s", oldRow: 2, cards: cards(["a1"]), foldOpen: false)
        #expect(short.key == "request/alpha/a1")
        // 列に見えているカードが無ければ、左から最初のカード
        let none = BoardNav.reselectAfterLoad(old: "request/alpha/s", oldRow: 0, cards: cards([]), foldOpen: false)
        #expect(none.key == "request/alpha/w1")
        // 後回しを開いて見せているあいだは、選んだまま
        let open = BoardNav.reselectAfterLoad(old: "request/alpha/s", oldRow: 1, cards: cards(["a1"]), foldOpen: true)
        #expect(open.key == "request/alpha/s")
        #expect(!open.closeDetail)
    }

    @Test func foldSelectsLastVisible() {
        let cards = makeBoardResponse([
            makeCardJSON("a1", column: "your-turn"), makeCardJSON("a2", column: "your-turn"),
            makeCardJSON("s", column: "your-turn", folded: true), makeCardJSON("c", column: "check", folded: true),
        ]).cards
        let last = BoardNav.reselectAfterFold(sel: "request/alpha/s", cards: cards)
        #expect(last.key == "request/alpha/a2")
        #expect(last.closeDetail)
        #expect(BoardNav.reselectAfterFold(sel: "request/alpha/c", cards: cards).key == "request/alpha/a1")
        let visible = BoardNav.reselectAfterFold(sel: "request/alpha/a1", cards: cards)
        #expect(visible.key == "request/alpha/a1")
        #expect(!visible.closeDetail)
    }

    // Enter で開く項目（app.js:1268-1279）
    @Test func requestTargetPrefersWaiting() {
        let items = [makeItemJSON(id: "q", notice: "queued"), makeItemJSON(id: "u", notice: "undelivered")]
        let waiting = [["id": "w1", "priority": "P1", "type": "decision", "title": "t"], ["id": "w2", "priority": "P1", "type": "decision", "title": "t"]]
        let both = makeCard("r", request: ["linked_items": items], extra: ["waiting": waiting, "action": "redeliver"])
        #expect(BoardNav.requestTarget(both) == ItemKey(org: "alpha", id: "w1"))
        #expect(BoardLabels.enterHint(both) == "Enter あなたを待っている項目を開く")

        let redeliver = makeCard("r", request: ["linked_items": items], extra: ["action": "redeliver"])
        #expect(BoardNav.requestTarget(redeliver) == ItemKey(org: "alpha", id: "u"))
        #expect(BoardLabels.enterHint(redeliver) == "Enter 届けが止まっている項目を開く")
        let resume = makeCard("r", request: ["linked_items": items], extra: ["action": "resume-commander"])
        #expect(BoardNav.requestTarget(resume) == ItemKey(org: "alpha", id: "q"))

        #expect(BoardNav.requestTarget(makeCard("r", request: ["linked_items": items], extra: ["action": "reissue"])) == nil)
        #expect(BoardNav.requestTarget(makeCard("r", request: ["linked_items": items])) == nil)
        // 閉じた依頼の「すること」は、閉じた知らせに効く（d）
        for state in ["done", "dropped"] {
            let closed = makeCard("r", state: state, request: ["linked_items": items], extra: ["action": "redeliver"])
            #expect(BoardNav.requestTarget(closed) == nil)
            #expect(BoardLabels.enterHint(closed) == nil)
        }
        #expect(BoardNav.requestTarget(makeCard("i", kind: "item")) == nil)
    }

    @Test func closableOnlyOpenRequests() {
        #expect(BoardNav.closable(makeCard("r")))
        #expect(!BoardNav.closable(makeCard("r", state: "done")))
        #expect(!BoardNav.closable(makeCard("r", state: "dropped")))
        for kind in ["item", "child", "org"] { #expect(!BoardNav.closable(makeCard("x", kind: kind))) }
    }

    @Test func cardKeyUsesIndexForEmptyID() {
        #expect(BoardNav.cardKey(makeCard("", kind: "child", org: "acme"), index: 3) == "child/acme/#3")
        #expect(BoardNav.cardKey(makeCard("c1", kind: "child", org: "acme"), index: 3) == "child/acme/c1")
    }

    // 同じ名前の子が 2 つあっても、画面で別のカードとして描き、j で両方に止まれるようにする
    @Test func sameNamedChildrenGetDistinctKeys() {
        let child = { makeCardJSON($0, kind: "child", org: "acme") }
        let cards = makeBoardResponse([child("same"), child(""), child("same"), child("")]).cards
        #expect(cards.map(\.key) == ["child/acme/same", "child/acme/#1", "child/acme/same#2", "child/acme/#3"])
    }

    @Test func columnViewTags() {
        #expect(BoardColumnID.allCases.map(BoardNav.columnViewTag) == ["your-turn", "stale", "working", "done"])
        let tag = BoardLabels.columnTag(makeCard("r", column: "check"))
        #expect(tag.text == "要確認")
        #expect(tag.style == .warn)
        #expect(BoardLabels.columnTag(makeCard("r", column: "your-turn")).style == .accent)
        #expect(BoardLabels.columnTag(makeCard("r", column: "done")).style == .ok)
        #expect(BoardLabels.columnTag(makeCard("r", column: "new")).text == "new")
    }

    // 期待の値は、app.js:1205 の式を node で計算したもの
    @Test func orgColorMatchesWeb() {
        #expect(["acme", "beta", "inari111", "remitaid-composer", "日本語の組織", "𠮷野"].map(BoardNav.orgColorIndex) == [1, 2, 2, 0, 0, 2])
    }

    @Test func yourTurnCountSkipsFolded() {
        let cards = makeBoardResponse([
            makeCardJSON("a1", column: "your-turn"), makeCardJSON("s", column: "your-turn", folded: true), makeCardJSON("w1"),
        ]).cards
        #expect(BoardNav.yourTurnCount(cards) == 1)
    }

    // 依頼に紐づいた項目が増えても、カードは増えない。件数が変わらないと、新しく来たことに気づけない
    @Test func boardCountsLinkedItems() {
        func waiting(_ id: String, snoozed: Bool = false) -> [String: Any] {
            ["id": id, "priority": "P2", "type": "decision", "title": "t-\(id)", "snoozed": snoozed]
        }
        func count(_ linked: [[String: Any]]) -> Int {
            BoardNav.yourTurnCount(makeBoardResponse([
                makeCardJSON("i1", kind: "item", column: "your-turn"),
                makeCardJSON("r1", column: "your-turn", extra: ["waiting": linked]),
                makeCardJSON("w1"),
            ]).cards)
        }
        #expect(count([waiting("l1"), waiting("l2")]) == 3)
        #expect(count([waiting("l1"), waiting("l2"), waiting("l3")]) == 4)
        // 後回しにした項目は、依頼の中にあっても数えない
        #expect(count([waiting("l1"), waiting("l2", snoozed: true)]) == 2)
    }
}
