import Testing
@testable import HcqKit

@Suite(.timeLimit(.minutes(1))) struct KeyMapTests {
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

    @Test func requestKeys() {
        func c(_ r: RequestView?, isRepeat: Bool = false, modal: Bool = false) -> KeyContext {
            KeyContext(view: .requests, isRepeat: isRepeat, modalOpen: modal, detail: makeDetail(primaryAction: "approve"),
                       detailMatchesSelection: true, request: r)
        }
        let working = makeRequestView()
        #expect(keyAction("x", c(working)) == .closeRequest)
        #expect(keyAction("d", c(working)) == nil)
        // 生きている子が無くても受ける。無いことをトーストで知らせるため（app.js:872）
        #expect(keyAction("y", c(working)) == .copyAttach)
        #expect(keyAction("a", c(working)) == nil)
        for state in ["done", "dropped"] {
            #expect(keyAction("x", c(makeRequestView(state: state))) == nil)
        }
        let undelivered = makeRequestView(state: "done", extra: ["delivery": requestDelivery("undelivered")])
        #expect(keyAction("d", c(undelivered)) == .redeliverRequest)
        for k in ["x", "d", "y"] { #expect(keyAction(k, c(nil)) == nil) }
        // 押しっぱなしの 2 回目は、送らずに消費する。確認のダイアログの裏では効かせない
        #expect(keyAction("x", c(working, isRepeat: true)) == nil)
        #expect(swallowsRepeat("x", c(working, isRepeat: true)))
        #expect(keyAction("d", c(undelivered, isRepeat: true)) == nil)
        #expect(swallowsRepeat("d", c(undelivered, isRepeat: true)))
        #expect(keyAction("x", c(working, modal: true)) == nil)
    }

    @Test func planKeys() {
        let c = KeyContext(view: .plans, request: makeRequestView(), plan: makePlan())
        #expect(keyAction("y", c) == .copyPlanPath)
        #expect(keyAction("x", c) == nil)
        #expect(keyAction("y", KeyContext(view: .plans)) == nil)
        // 依頼とプランのキーは、ほかの表示では効かない
        #expect(keyAction("x", KeyContext(view: .queue, request: makeRequestView())) == nil)
        #expect(keyAction("y", KeyContext(view: .board, plan: makePlan())) == nil)
    }

    @Test func repeatOnlyMoves() {
        for k in ["a", "r", "s", "b", "d", "c", "m", "y", "o", "1"] {
            #expect(keyAction(k, ctx(isRepeat: true)) == nil)
        }
        #expect(keyAction("j", ctx(isRepeat: true)) == .move(1))
        #expect(keyAction("k", ctx(isRepeat: true)) == .move(-1))
    }

    // 押しっぱなしの 2 回目からは、1 回目に処理するキーを、何もせずに消費する。
    // 流すと、受け手が無くてビープが鳴り、Tab はフォーカスを動かす（設計 8.5 節）
    @Test func heldShortcutsAreSwallowed() {
        let undelivered = makeDetail(delivery: ("undelivered", "e", 1))
        let held: [(String, KeyContext)] = [
            ("a", ctx(isRepeat: true)), ("r", ctx(isRepeat: true)), ("c", ctx(isRepeat: true)),
            ("m", ctx(isRepeat: true)), ("s", ctx(isRepeat: true)), ("b", ctx(isRepeat: true)),
            ("y", ctx(isRepeat: true)), ("o", ctx(isRepeat: true)), ("1", ctx(isRepeat: true)),
            ("]", ctx(isRepeat: true)), ("[", ctx(isRepeat: true)), ("v", ctx(isRepeat: true)),
            ("V", ctx(modifiers: [.shift], isRepeat: true)), ("?", ctx(modifiers: [.shift], isRepeat: true)),
            ("Tab", ctx(isRepeat: true)), ("Tab", ctx(modifiers: [.shift], isRepeat: true)),
            ("d", ctx(isRepeat: true, detail: undelivered)),
        ]
        for (key, c) in held {
            #expect(keyAction(key, c) == nil, "\(key) を押しっぱなしにしても、2 回目は動かさない")
            #expect(swallowsRepeat(key, c), "\(key) の 2 回目は消費する")
        }
        // j と k は、押しっぱなしで続けて動く。消費するのは keyAction の側
        #expect(keyAction("j", ctx(isRepeat: true)) == .move(1))
        #expect(!swallowsRepeat("j", ctx(isRepeat: true)))
        #expect(!swallowsRepeat("k", ctx(isRepeat: true)))
    }

    // x や ? で確認やシートを出したあとも押し続けたときの続きは、ビープを鳴らさないように消費する
    @Test func heldKeySwallowedInModal() {
        let x: UInt16 = 7, ret: UInt16 = 36, esc: UInt16 = 53
        var held = HeldKey()
        #expect(!held.swallows(x, isRepeat: true, modalOpen: true)) // まだ何も押していない
        held.pressed(x, handled: true)
        #expect(held.swallows(x, isRepeat: true, modalOpen: true))
        #expect(!held.swallows(x, isRepeat: true, modalOpen: false)) // メインのウィンドウでは swallowsRepeat が決める
        #expect(!held.swallows(x, isRepeat: false, modalOpen: true)) // 押し直し

        // 確認の Return と Esc は、押したときも、押し続けたときも渡す
        for key in [ret, esc] {
            #expect(!held.swallows(key, isRepeat: false, modalOpen: true))
            held.pressed(key, handled: false)
            #expect(!held.swallows(key, isRepeat: true, modalOpen: true))
        }
        #expect(!held.swallows(x, isRepeat: true, modalOpen: true)) // 別のキーを押したら、前のキーは忘れる
    }

    // 1 回目でも処理しないキーと、入力の側に渡すときのキーは、押しっぱなしでも流す
    @Test func heldKeysPassThroughWhenNotHandled() {
        let closed = makeDetail(status: "answered", primaryAction: "approve", negativeAction: "reject")
        #expect(!swallowsRepeat("z", ctx(isRepeat: true)))
        #expect(!swallowsRepeat("3", ctx(isRepeat: true))) // 選択肢は 2 つ
        #expect(!swallowsRepeat("d", ctx(isRepeat: true))) // 未配達ではない
        #expect(!swallowsRepeat("a", ctx(isRepeat: true, detail: nil)))
        #expect(!swallowsRepeat("a", ctx(isRepeat: true, matches: false)))
        #expect(!swallowsRepeat("a", ctx(isRepeat: true, detail: closed)))
        // 文字の欄、変換中、シートやダイアログ、⌘・Ctrl・Option 付き、ボタンの上の Tab
        #expect(!swallowsRepeat("a", ctx(textFocused: true, isRepeat: true)))
        #expect(!swallowsRepeat("j", ctx(markedText: true, isRepeat: true)))
        #expect(!swallowsRepeat("a", ctx(markedText: true, isRepeat: true)))
        #expect(!swallowsRepeat("a", ctx(isRepeat: true, modalOpen: true)))
        #expect(!swallowsRepeat("]", ctx(modifiers: [.command], isRepeat: true)))
        #expect(!swallowsRepeat("]", ctx(modifiers: [.control], isRepeat: true)))
        #expect(!swallowsRepeat("]", ctx(modifiers: [.option], isRepeat: true)))
        #expect(!swallowsRepeat("Tab", ctx(controlFocused: true, isRepeat: true)))
        // 押しっぱなしでない 1 回目は、keyAction が処理する
        #expect(!swallowsRepeat("a", ctx()))
    }

    // ボードのキー（app.js:1302-1320）。カードに効くキーは、詳細を開いているときだけ受ける
    @Test func boardKeys() {
        func c(open: Bool, card: Bool = true, item: ItemDetail? = nil, request: RequestView? = nil,
               control: Bool = false, isRepeat: Bool = false, text: Bool = false, modal: Bool = false) -> KeyContext {
            KeyContext(view: .board, textFocused: text, controlFocused: control, isRepeat: isRepeat, modalOpen: modal, detail: item,
                       detailMatchesSelection: item != nil, request: request, boardCard: card, boardOpen: open)
        }
        let closed = c(open: false)
        #expect(keyAction("h", closed) == .moveColumn(-1))
        #expect(keyAction("l", closed) == .moveColumn(1))
        #expect(keyAction("j", closed) == .move(1))
        #expect(keyAction("Return", closed) == .boardEnter)
        #expect(keyAction("Tab", closed) == .toggleAll)
        #expect(keyAction("Escape", closed) == nil)
        #expect(keyAction("Escape", c(open: true)) == .boardEscape)
        #expect(keyAction("Return", c(open: false, card: false)) == nil)
        #expect(keyAction("x", closed) == nil)

        // 項目を開いていればキューと同じ、依頼を開いていれば進行中と同じ
        let item = c(open: true, item: makeDetail(options: ["x"], primaryAction: "approve"))
        #expect(keyAction("a", item) == .primary)
        #expect(keyAction("1", item) == .choose(1))
        #expect(keyAction("x", item) == nil)
        let request = c(open: true, request: makeRequestView())
        #expect(keyAction("x", request) == .closeRequest)
        #expect(keyAction("y", request) == .copyAttach)
        #expect(keyAction("a", request) == nil)

        // ボタンの上の Enter はボタンに、文字の欄と確認のあいだは入力の側に渡す
        #expect(keyAction("Return", c(open: true, control: true)) == nil)
        for k in ["h", "Return", "Escape"] {
            #expect(keyAction(k, c(open: true, text: true)) == nil)
            #expect(keyAction(k, c(open: true, modal: true)) == nil)
        }
        // 移動だけ、押しっぱなしで続ける。Enter が続くと、依頼を開いたあと、そのまま項目まで開く
        #expect(keyAction("l", c(open: true, isRepeat: true)) == .moveColumn(1))
        #expect(keyAction("h", c(open: true, isRepeat: true)) == .moveColumn(-1))
        for k in ["Return", "Escape"] {
            #expect(keyAction(k, c(open: true, isRepeat: true)) == nil)
            #expect(swallowsRepeat(k, c(open: true, isRepeat: true)))
        }
    }

    @Test func boardKeysOnlyOnBoard() {
        for view in [AppView.queue, .requests, .plans] {
            for k in ["h", "l", "Return", "Escape"] {
                for held in [false, true] {
                    #expect(keyAction(k, KeyContext(view: view, isRepeat: held, boardCard: true, boardOpen: true)) == nil)
                }
            }
        }
    }
}
