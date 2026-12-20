import Testing
@testable import HcqKit

@Suite struct KeyMapTests {
    func ctx(
        view: AppView = .queue, textFocused: Bool = false, controlFocused: Bool = false,
        markedText: Bool = false, modifiers: Set<Modifier> = [], isRepeat: Bool = false,
        modalOpen: Bool = false, detail: ItemDetail? = makeDetail(
            options: ["x", "y"], evidence: ["e"], copy: "cmd",
            primaryAction: "approve", negativeAction: "reject"),
        matches: Bool = true
    ) -> KeyContext {
        KeyContext(view: view, textFocused: textFocused, controlFocused: controlFocused,
                   markedText: markedText, modifiers: modifiers, isRepeat: isRepeat,
                   modalOpen: modalOpen, detail: detail, detailMatchesSelection: matches)
    }

    @Test func plainKeys() {
        #expect(keyAction("j", ctx()) == .move(1))
        #expect(keyAction("k", ctx()) == .move(-1))
        #expect(keyAction("]", ctx()) == .switchOrg(1))
        #expect(keyAction("[", ctx()) == .switchOrg(-1))
        #expect(keyAction("v", ctx()) == .switchView(1))
        #expect(keyAction("V", ctx(modifiers: [.shift])) == .switchView(-1))
        #expect(keyAction("?", ctx(modifiers: [.shift])) == .help)
        #expect(keyAction("Tab", ctx()) == .toggleAll)
        #expect(keyAction("Tab", ctx(modifiers: [.shift])) == .toggleAll)
    }

    @Test func itemKeys() {
        let c = ctx()
        #expect(keyAction("a", c) == .primary)
        #expect(keyAction("r", c) == .reject)
        #expect(keyAction("c", c) == .comment)
        #expect(keyAction("m", c) == .reply)
        #expect(keyAction("s", c) == .snooze)
        #expect(keyAction("b", c) == .brain)
        #expect(keyAction("y", c) == .copy)
        #expect(keyAction("o", c) == .openEvidence)
        #expect(keyAction("2", c) == .choose(2))
        #expect(keyAction("3", c) == nil) // 選択肢が 2 つしかない（app.js:518）
        #expect(keyAction("0", c) == nil)
        #expect(keyAction("z", c) == nil)
    }

    @Test func redeliverOnlyWhenUndelivered() {
        #expect(keyAction("d", ctx()) == nil)
        let d = makeDetail(delivery: ("undelivered", "e", 1))
        #expect(keyAction("d", ctx(detail: d)) == .redeliver)
    }

    @Test func passThroughWhenTyping() {
        #expect(keyAction("j", ctx(textFocused: true)) == nil)
        #expect(keyAction("j", ctx(markedText: true)) == nil)
        #expect(keyAction("j", ctx(modifiers: [.command])) == nil)
        #expect(keyAction("j", ctx(modifiers: [.control])) == nil)
        #expect(keyAction("j", ctx(modifiers: [.option])) == nil)
        #expect(keyAction("j", ctx(modalOpen: true)) == nil)
        #expect(keyAction("Tab", ctx(textFocused: true)) == nil)
    }

    @Test func controlFocusedLeavesTabAndReturn() {
        #expect(keyAction("Tab", ctx(controlFocused: true)) == nil)
        #expect(keyAction("Tab", ctx(controlFocused: true, modifiers: [.shift])) == nil)
        #expect(keyAction("Return", ctx(controlFocused: true)) == nil)
        #expect(keyAction("j", ctx(controlFocused: true)) == .move(1))
    }

    @Test func staleDetailBlocksItemKeysOnly() {
        let c = ctx(matches: false)
        #expect(keyAction("a", c) == nil)
        #expect(keyAction("1", c) == nil)
        #expect(keyAction("j", c) == .move(1))
        #expect(keyAction("Tab", c) == .toggleAll)
    }

    @Test func noDetailBlocksItemKeys() {
        #expect(keyAction("a", ctx(detail: nil)) == nil)
    }

    @Test func numberKeysNeedDecision() {
        let d = makeDetail(type: "report", options: ["x"])
        #expect(keyAction("1", ctx(detail: d)) == nil)
        #expect(keyAction("1", ctx()) == .choose(1))
    }

    @Test func missingActionsAndClosedItems() {
        let none = makeDetail()
        #expect(keyAction("a", ctx(detail: none)) == nil)
        #expect(keyAction("r", ctx(detail: none)) == nil)
        let closed = makeDetail(status: "answered", primaryAction: "approve", negativeAction: "reject")
        #expect(keyAction("r", ctx(detail: closed)) == nil)
        #expect(keyAction("c", ctx(detail: closed)) == nil)
        #expect(keyAction("m", ctx(detail: closed)) == nil)
        #expect(keyAction("s", ctx(detail: closed)) == nil)
        // 回答済みへの回答は、app.js:410 の answer() が止める（呼ぶのは :519-522）
        #expect(keyAction("a", ctx(detail: closed)) == nil)
    }

    @Test func numberKeyOnClosedDecisionIsNil() {
        let closed = makeDetail(status: "answered", options: ["x", "y"])
        #expect(keyAction("1", ctx(detail: closed)) == nil)
    }

    @Test func itemKeysOnlyInQueueView() {
        #expect(keyAction("a", ctx(view: .requests)) == nil)
        #expect(keyAction("j", ctx(view: .requests)) == .move(1))
    }

    @Test func repeatOnlyMoves() {
        for k in ["a", "r", "s", "b", "d", "c", "m", "y", "o", "1"] {
            #expect(keyAction(k, ctx(isRepeat: true)) == nil)
        }
        #expect(keyAction("j", ctx(isRepeat: true)) == .move(1))
        #expect(keyAction("k", ctx(isRepeat: true)) == .move(-1))
    }
}
