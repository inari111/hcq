import Testing
@testable import HcqKit

@Suite(.timeLimit(.minutes(1))) struct SelectionTests {
    let a = ItemKey(org: "o", id: "a"), b = ItemKey(org: "o", id: "b"), c = ItemKey(org: "o", id: "c")

    @Test func nextThenPrevious() {
        #expect(selectionAfterAnswer(answered: b, order: [a, b, c], showAll: false) == c)
        #expect(selectionAfterAnswer(answered: c, order: [a, b, c], showAll: false) == b)
    }

    @Test func showAllKeepsSelection() {
        #expect(selectionAfterAnswer(answered: b, order: [a, b, c], showAll: true) == b)
    }

    @Test func onlyItemStays() {
        #expect(selectionAfterAnswer(answered: a, order: [a], showAll: false) == a)
    }

    // app.js:621-628。端では止まり、選んでいるものが無ければ先頭から
    @Test func moveClamps() {
        let order = ["a", "b", "c"]
        #expect(selectionAfterMove("a", order: order, delta: 1) == "b")
        #expect(selectionAfterMove("c", order: order, delta: 1) == "c")
        #expect(selectionAfterMove("a", order: order, delta: -1) == "a")
        #expect(selectionAfterMove(nil, order: order, delta: 1) == "a")
        #expect(selectionAfterMove("gone", order: order, delta: -1) == "a")
        #expect(selectionAfterMove("a", order: [], delta: 1) == "a")
    }
}
