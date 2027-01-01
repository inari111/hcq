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

    // Enter で開くのは、あなたを待っている項目。届いていない回答は、自分のカードから送り直す
    @Test func requestTargetIsWaitingItem() {
        let waiting = [["id": "w1", "priority": "P1", "type": "decision", "title": "t"], ["id": "w2", "priority": "P1", "type": "decision", "title": "t"]]
        let card = makeCard("r", extra: ["waiting": waiting])
        #expect(BoardNav.requestTarget(card) == ItemKey(org: "alpha", id: "w1"))
        #expect(BoardLabels.enterHint(card) == "Enter あなたを待っている項目を開く")
        #expect(BoardNav.requestTarget(makeCard("r")) == nil)
        #expect(BoardLabels.enterHint(makeCard("r")) == nil)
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

    // 見出しと表示のボタンの件数は、見えているカードの枚数。依頼のカードの中の項目は、自分のカードにも出るので数えない
    @Test func boardCountEqualsCards() {
        let waiting: [[String: Any]] = ["l1", "l2"].map { ["id": $0, "priority": "P2", "type": "decision", "title": "t"] }
        let cards = makeBoardResponse([
            makeCardJSON("l1", kind: "item", column: "your-turn"), makeCardJSON("l2", kind: "item", column: "your-turn"),
            makeCardJSON("i1", kind: "item", column: "your-turn"), makeCardJSON("s", kind: "item", column: "your-turn", folded: true),
            makeCardJSON("r1", column: "check", extra: ["waiting": waiting]),
        ]).cards
        #expect(BoardNav.yourTurnCount(cards) == 3)
        #expect(BoardNav.yourTurnCount(cards) == BoardNav.column(cards, .yourTurn, foldOpen: false).count)
    }

    // 全部のカードに要約を出すと、列が長くなって一覧できない
    @Test func onlyTopCardShowsSummary() {
        let summary = ["summary": "決めること"]
        let cards = makeBoardResponse([
            makeCardJSON("s", kind: "item", column: "your-turn", folded: true, extra: summary),
            makeCardJSON("a", kind: "item", column: "your-turn", extra: summary),
            makeCardJSON("b", kind: "item", column: "your-turn", extra: summary),
            makeCardJSON("w", kind: "item", column: "working", extra: summary),
        ]).cards
        #expect(cards.map { BoardNav.summary($0, in: cards) } == [nil, "決めること", nil, nil])
        // 先頭に要約が無ければ、次のカードに繰り下げない。どれが先頭かが分からなくなるため
        let blank = makeBoardResponse([
            makeCardJSON("a", kind: "item", column: "your-turn"), makeCardJSON("b", kind: "item", column: "your-turn", extra: summary),
        ]).cards
        #expect(blank.map { BoardNav.summary($0, in: blank) } == [nil, nil])
    }

    // 列がつぶれるほど狭いときは、進行状況の欄より、列と詳細を優先する
    @Test func sidePanelYieldsToColumns() {
        #expect(BoardNav.showsSide(width: 1400, detail: 0))
        #expect(!BoardNav.showsSide(width: 860, detail: 0))
        #expect(!BoardNav.showsSide(width: 1200, detail: 432))
        #expect(BoardNav.showsSide(width: 1800, detail: 648))
    }

    // 列が変わったカードだけを動かす。来たもの、消えたもの、同じ列で並びが変わったものは含めない
    @Test func movedCardsAreThoseChangingColumn() {
        let old = makeBoardResponse([
            makeCardJSON("a", kind: "item", column: "your-turn"), makeCardJSON("b", kind: "item", column: "your-turn"), makeCardJSON("gone", kind: "item"),
        ]).cards
        let new = makeBoardResponse([
            makeCardJSON("b", kind: "item", column: "your-turn"), makeCardJSON("a", kind: "item", column: "working"), makeCardJSON("c", kind: "item"),
        ]).cards
        #expect(BoardNav.moved(from: old, to: new) == ["item/alpha/a"])
        #expect(BoardNav.moved(from: [], to: new).isEmpty)
    }
}
