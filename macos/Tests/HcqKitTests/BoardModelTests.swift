import Foundation
import os
import Testing
@testable import HcqKit

private final class Box<T: Sendable>: @unchecked Sendable {
    private let lock: OSAllocatedUnfairLock<T>
    init(_ v: T) { lock = OSAllocatedUnfairLock(initialState: v) }
    var value: T { get { lock.withLock { $0 } } set { lock.withLock { $0 = newValue } } }
}

private func scope(org: String? = nil, view: AppView = .board, showAll: Bool = false, generation: Int = 1) -> LoadGate.Scope {
    LoadGate.Scope(generation: generation, org: org, view: view, showAll: showAll)
}

private func key(_ id: String) -> ItemKey { ItemKey(org: "alpha", id: id) }

/// あなたの番に項目 i1・i2、作業中に依頼 r1（項目 l1・l2 が紐づく）、完了に依頼 d1 がある stub と、それをつないだ model。
@MainActor
private struct Harness {
    let stub = StubAPI()
    let toasts = ToastCenter(duration: .seconds(60))
    let model: BoardModel
    let current = Box(scope())
    let board = Box(Harness.standard())
    let shown = Box<[ItemKey?]>([])

    nonisolated static func standard(i1Folded: Bool = false, linked: [String] = ["l1", "l2"]) -> BoardResponse {
        makeBoardResponse([
            makeCardJSON("i1", kind: "item", column: "your-turn", folded: i1Folded),
            makeCardJSON("i2", kind: "item", column: "your-turn"),
            r1(linked: linked),
            makeCardJSON("d1", column: "done", state: "done"),
        ])
    }

    nonisolated static func r1(linked: [String] = ["l1", "l2"], state: String = "working", column: String = "working") -> [String: Any] {
        makeCardJSON("r1", column: column, state: state, request: ["linked_items": linked.map { makeItemJSON(id: $0) }],
                     extra: ["waiting": [["id": "l1", "priority": "P1", "type": "decision", "title": "t"]]])
    }

    init() {
        let current = current, board = board, shown = shown
        model = BoardModel(api: stub, toasts: toasts, currentScope: { current.value })
        model.onShownItemChange = { shown.value.append($0) }
        stub.boardHandler = { _ in .success(board.value) }
    }

    func load() async { await model.load(scope: current.value) }
}

@MainActor
@Suite(.timeLimit(.minutes(1))) struct BoardModelTests {
    @Test func readsGolden() async throws {
        let h = Harness()
        h.board.value = try JSONDecoder.hcq.decode(BoardResponse.self, from: Golden.body("board"))
        #expect(!h.model.loaded)
        await h.load()
        #expect(h.model.loaded)
        #expect(h.model.cards == h.board.value.cards)
        #expect(h.model.hiddenDone == h.board.value.hiddenDone)
        #expect(h.model.selection == "item/acme/20261112-0800-blog-01")
        #expect(h.model.crew == h.board.value.crew)
        #expect(h.model.progress == h.board.value.progress)
        #expect(!h.model.open)

        h.board.value = try JSONDecoder.hcq.decode(BoardResponse.self, from: Golden.body("board_rex_error"))
        await h.load()
        #expect(h.model.childErrors == ["beta": "サーバーにつながらない"])
        // 前に選んでいたカードが無いので、左から最初のカード
        #expect(h.model.selection == "request/beta/20261112-0900-01")
        h.board.value = makeBoardResponse([], hiddenDone: 4)
        await h.load()
        #expect(h.model.hiddenDone == 4)
        #expect(h.model.selection == nil)
    }

    /// 依頼に紐づいた項目（linked）は、自分のカードと、子が動いている依頼のカードの両方に出る
    nonisolated private static func waitingBoard(item: [String] = ["i1"], linked: [String]) -> BoardResponse {
        makeBoardResponse((item + linked).map { makeCardJSON($0, kind: "item", column: "your-turn") } + [
            makeCardJSON("r1", column: "working", request: ["linked_items": linked.map { makeItemJSON(id: $0) }], extra: [
                "waiting": linked.map { ["id": $0, "priority": "P2", "type": "decision", "title": "t-\($0)"] },
            ]),
        ])
    }

    @Test func boardMarksNewLinkedItems() async {
        let h = Harness()
        h.board.value = Self.waitingBoard(linked: ["l1"])
        await h.load()
        // 開いたときからあるものは、新しくない
        #expect(h.model.newItems.isEmpty)
        h.board.value = Self.waitingBoard(linked: ["l1", "l2"])
        await h.load()
        #expect(h.model.newItems == [key("l2")])
        // 見ないうちに次の読み直しが来ても、印は残る。紐づいていない項目にも付く
        h.board.value = Self.waitingBoard(item: ["i1", "i2"], linked: ["l1", "l2"])
        await h.load()
        #expect(h.model.newItems == [key("l2"), key("i2")])
        // 依頼の詳細を見ただけでは、項目の印は消えない
        h.model.openCard("request/alpha/r1")
        #expect(h.model.newItems == [key("l2"), key("i2")])
        // 開いた項目の印だけが消え、読み直しても戻らない
        h.model.openItem(key("l2"))
        #expect(h.model.newItems == [key("i2")])
        await h.load()
        #expect(h.model.newItems == [key("i2")])
        // あなたの番でなくなった項目の印は残さない
        h.board.value = Self.waitingBoard(linked: ["l1", "l2"])
        await h.load()
        #expect(h.model.newItems.isEmpty)
    }

    // 絞る org を変えて増えた項目は、新しく来たものではない。つなぎ直すあいだに来た項目には、印を付ける
    @Test func newMarksSurviveReconnectButNotOrgChange() async {
        let h = Harness()
        h.board.value = Self.waitingBoard(linked: ["l1"])
        await h.load()
        h.model.forget()
        h.board.value = Self.waitingBoard(linked: ["l1", "l2"])
        h.current.value = scope(generation: 2)
        await h.load()
        #expect(h.model.newItems == [key("l2")])
        h.board.value = Self.waitingBoard(item: ["i1", "i9"], linked: ["l1", "l2"])
        h.current.value = scope(org: "alpha", generation: 2)
        await h.load()
        #expect(h.model.newItems.isEmpty)
    }

    @Test func asksForScopeOrg() async {
        let h = Harness()
        let asked = Box<[String?]>([])
        h.stub.boardHandler = { asked.value.append($0); return .success(Harness.standard()) }
        h.current.value = scope(org: "acme")
        await h.load()
        #expect(asked.value == ["acme"])
    }

    // j / k は同じ列の中、h / l は隣の列（空の列は飛ばす）
    @Test func moves() async {
        let h = Harness()
        await h.load()
        h.model.move(1)
        #expect(h.model.selection == "item/alpha/i2")
        h.model.move(1)
        #expect(h.model.selection == "item/alpha/i2")
        h.model.moveColumn(1)
        #expect(h.model.selection == "request/alpha/r1")
        h.model.moveColumn(1)
        #expect(h.model.selection == "request/alpha/d1")
        h.model.moveColumn(1)
        #expect(h.model.selection == "request/alpha/d1")
        h.model.moveColumn(-1)
        h.model.move(-1)
        #expect(h.model.selection == "request/alpha/r1")
        // 詳細を開いていないので、項目を読みに行かない
        #expect(h.shown.value.isEmpty)
    }

    @Test func enterAndEscapeOnItem() async {
        let h = Harness()
        await h.load()
        #expect(h.model.shownItem == nil)
        h.model.enter()
        #expect(h.model.open)
        #expect(h.model.shownItem == key("i1"))
        // もう一度押しても、読み直しを知らせない。知らせると、書きかけのコメント欄が作り直される
        h.model.enter()
        #expect(h.shown.value == [key("i1")])
        // 詳細を開いたまま動くと、詳細も選んだカードに替わる
        h.model.move(1)
        #expect(h.shown.value == [key("i1"), key("i2")])
        h.model.escape()
        #expect(!h.model.open)
        #expect(h.shown.value == [key("i1"), key("i2"), nil])
        h.model.escape()
        #expect(h.shown.value.count == 3)
    }

    // 依頼の詳細で Enter を押すと、待っている項目をボードの中で開く。Esc は依頼に戻り、もう一度で閉じる
    @Test func enterOnRequestOpensTarget() async {
        let h = Harness()
        await h.load()
        h.model.moveColumn(1)
        h.model.enter()
        #expect(h.model.shownItem == nil)
        #expect(h.model.shownRequest?.key == "alpha/r1")
        h.model.enter()
        #expect(h.model.openedItem == key("l1"))
        #expect(h.model.shownItem == key("l1"))
        #expect(h.model.shownRequest == nil)
        // 項目を開いているときの Enter は、別の項目へ移らない
        h.model.openItem(key("l2"))
        h.model.enter()
        #expect(h.model.shownItem == key("l2"))
        h.model.escape()
        #expect(h.model.open)
        #expect(h.model.shownRequest?.key == "alpha/r1")
        h.model.escape()
        #expect(!h.model.open)
        #expect(h.model.shownRequest == nil)

        // 「閉じる」は、依頼に戻らずに閉じる
        h.model.enter()
        h.model.enter()
        h.model.closeDetail()
        #expect(!h.model.open)
        #expect(h.model.openedItem == nil)
    }

    // 紐づいていない項目は開かない。詳細が「読み込み中…」のまま残るため
    @Test func unlinkedItemIsNotOpened() async {
        let h = Harness()
        await h.load()
        h.model.openCard("request/alpha/r1")
        h.model.openItem(key("other"))
        #expect(h.model.openedItem == nil)
        #expect(h.model.shownRequest != nil)
    }

    @Test func clickOpensCard() async {
        let h = Harness()
        await h.load()
        h.model.openCard("request/alpha/r1")
        h.model.openItem(key("l1"))
        // 同じカードを押すと、依頼に戻る（app.js:1065-1069）
        h.model.openCard("request/alpha/r1")
        #expect(h.model.shownRequest?.key == "alpha/r1")
        h.model.openCard("item/alpha/i2")
        #expect(h.model.shownItem == key("i2"))
        h.model.openCard("item/alpha/none")
        #expect(h.model.selection == "item/alpha/i2")
    }

    // 読み直しても、カードが残っていれば選択も詳細も変えず、項目が替わったとも知らせない
    @Test func reloadKeepsOpenDetail() async {
        let h = Harness()
        await h.load()
        h.model.openCard("request/alpha/r1")
        h.model.openItem(key("l2"))
        h.shown.value = []
        // カードが別の列に移っても同じ
        h.board.value = makeBoardResponse([makeCardJSON("n", kind: "item", column: "your-turn"), Harness.r1(column: "check")])
        await h.load()
        #expect(h.model.selection == "request/alpha/r1")
        #expect(h.model.shownItem == key("l2"))
        #expect(h.shown.value.isEmpty)
        // 開いていた項目の紐づけが外れたら、依頼に戻る
        h.board.value = Harness.standard(linked: ["l1"])
        await h.load()
        #expect(h.model.shownRequest?.key == "alpha/r1")
        #expect(h.shown.value == [nil])
        #expect(h.model.openedItem == nil)
        // 次の Esc は、詳細を閉じる
        h.model.escape()
        #expect(!h.model.open)
    }

    @Test func reloadWithoutCardClosesDetail() async {
        let h = Harness()
        await h.load()
        h.model.openCard("item/alpha/i2")
        h.board.value = makeBoardResponse([makeCardJSON("w"), makeCardJSON("i1", kind: "item", column: "your-turn")])
        await h.load()
        #expect(h.model.selection == "item/alpha/i1")
        #expect(!h.model.open)
        #expect(h.model.shownItem == nil)
    }

    // s で後回しにして畳まれたら、同じ高さのカードを選び、詳細を閉じる。開いたままだと、続くキーが見えない項目に効く
    @Test func snoozedCardClosesDetail() async {
        let h = Harness()
        await h.load()
        h.model.enter()
        h.board.value = Harness.standard(i1Folded: true)
        await h.load()
        #expect(h.model.selection == "item/alpha/i2")
        #expect(!h.model.open)
    }

    @Test func toggleFoldReselects() async {
        let h = Harness()
        h.board.value = Harness.standard(i1Folded: true)
        await h.load()
        h.model.toggleFold()
        #expect(h.model.foldOpen)
        h.model.openCard("item/alpha/i1")
        h.model.toggleFold()
        #expect(!h.model.foldOpen)
        #expect(h.model.selection == "item/alpha/i2")
        #expect(!h.model.open)
        // 見えているカードの詳細は、畳んでも閉じない
        h.model.enter()
        h.model.toggleFold()
        h.model.toggleFold()
        #expect(h.model.shownItem == key("i2"))
    }

    // ドラッグ中は、読み直しても元のカードを動かさない。描き直すとドラッグが途切れる
    @Test func dragHoldsCards() async {
        let h = Harness()
        await h.load()
        h.model.beginDrag("request/alpha/r1")
        #expect(h.model.dragging == "request/alpha/r1")
        h.board.value = makeBoardResponse([makeCardJSON("n")])
        await h.load()
        #expect(h.model.cards == Harness.standard().cards)
        h.model.endDrag()
        #expect(h.model.dragging == nil)
        #expect(h.model.cards.map(\.id) == ["n"])
        #expect(h.model.selection == "request/alpha/n")
    }

    // ドラッグ中に org が替わったら、前の org の中身を、終わったあとに出さない
    @Test func dragDropsHeldCardsOfOldScope() async {
        let h = Harness()
        await h.load()
        h.model.beginDrag("request/alpha/r1")
        h.board.value = makeBoardResponse([makeCardJSON("old")])
        await h.load()
        h.current.value = scope(org: "beta")
        h.model.endDrag()
        #expect(h.model.cards == Harness.standard().cards)
    }

    @Test func onlyClosableCardsDrag() async {
        let h = Harness()
        await h.load()
        for k in ["item/alpha/i1", "request/alpha/d1", "none"] {
            h.model.beginDrag(k)
            #expect(h.model.dragging == nil)
        }
    }

    @Test func dropOnDoneChecksAgain() async {
        let h = Harness()
        await h.load()
        h.model.beginDrag("request/alpha/r1")
        #expect(h.model.dropOnDone("request/alpha/r1")?.id == "r1")
        #expect(h.model.dragging == nil)
        #expect(h.model.dropOnDone("request/alpha/d1") == nil)
        #expect(h.model.dropOnDone("item/alpha/i1") == nil)
        #expect(h.model.dropOnDone("none") == nil)

        // ドラッグ中に司令塔が閉じていたら、確認を出さない
        h.model.beginDrag("request/alpha/r1")
        h.board.value = makeBoardResponse([Harness.r1(state: "done", column: "done")])
        await h.load()
        #expect(h.model.dropOnDone("request/alpha/r1") == nil)
        #expect(h.model.cards.count == 1)
    }

    // 範囲を変えると、同じ経路の要求が 2 つ同時に走る。どちらが先に返っても、古い方の結果は使わない（設計 8.4 節）
    @Test(arguments: ["org", "generation"], [true, false])
    func staleScopeResultIsDropped(changed: String, oldFirst: Bool) async throws {
        let h = Harness()
        let entered = TestGate(), oldGate = TestGate(), newGate = TestGate()
        let calls = Box(0)
        h.stub.boardHandler = { _ in
            calls.value += 1
            if calls.value == 1 {
                await entered.open()
                await oldGate.wait()
                return .success(makeBoardResponse([makeCardJSON("old")]))
            }
            await newGate.wait()
            return .success(makeBoardResponse([makeCardJSON("new")]))
        }
        let old = Task { await h.load() }
        await entered.wait()
        h.current.value = changed == "org" ? scope(org: "beta") : scope(generation: 2)
        let new = Task { await h.load() }
        // 範囲が違うのに読みに行かなければ、待ち続けずに、ここで落とす
        for _ in 0..<100_000 where calls.value < 2 { await Task.yield() }
        try #require(calls.value == 2)
        if oldFirst {
            await oldGate.open()
            await old.value
            #expect(h.model.cards.isEmpty)
            await newGate.open()
            await new.value
        } else {
            await newGate.open()
            await new.value
            await oldGate.open()
            await old.value
        }
        #expect(h.model.cards.map(\.id) == ["new"])
    }

    // ボードの中身は表示で変わらない。切り替えた直後の画面が「読み込み中…」のまま残らないように、送り中の結果を使う
    @Test func viewChangeKeepsInFlightResult() async {
        let h = Harness()
        let entered = TestGate(), gate = TestGate()
        h.stub.boardHandler = { _ in
            await entered.open()
            await gate.wait()
            return .success(Harness.standard())
        }
        h.current.value = scope(view: .queue)
        let get = Task { await h.load() }
        await entered.wait()
        h.current.value = scope(view: .board)
        await gate.open()
        await get.value
        #expect(h.model.loaded)
    }

    // POST の前の中身を返しうる読み込みは、送り中のものも、ドラッグ中に持っているものも捨てる
    @Test func invalidateDropsOldContent() async {
        let h = Harness()
        await h.load()
        let entered = TestGate(), gate = TestGate()
        h.stub.boardHandler = { _ in
            await entered.open()
            await gate.wait()
            return .success(makeBoardResponse([makeCardJSON("stale")]))
        }
        let get = Task { await h.load() }
        await entered.wait()
        h.model.invalidateLoads()
        await gate.open()
        await get.value
        #expect(h.model.cards == Harness.standard().cards)

        h.model.beginDrag("request/alpha/r1")
        await h.load()
        h.model.invalidateLoads()
        h.model.endDrag()
        #expect(h.model.cards == Harness.standard().cards)
    }

    @Test func failures() async {
        let h = Harness()
        await h.load()
        h.stub.boardHandler = { _ in .failure(.transport("切れた")) }
        await h.model.load(scope: h.current.value, toastFailures: false)
        #expect(h.toasts.message == nil)
        h.current.value = scope(view: .queue)
        await h.load()
        #expect(h.toasts.message == nil)
        h.current.value = scope()
        await h.load()
        #expect(h.toasts.message == "ボードを読み込めない: つながらない: 切れた")
        #expect(h.model.cards.count == 4)

        // 403 は起動し直す案内、404 はボードの場所に文を出す（設計 7.2 節）
        var forbidden = false
        h.model.onForbidden = { forbidden = true }
        h.stub.boardHandler = { _ in .failure(.forbidden("")) }
        await h.load()
        #expect(forbidden)
        h.model.enter()
        h.stub.boardHandler = { _ in .failure(.notFound("無い")) }
        await h.load()
        #expect(h.model.loadError != nil)
        #expect(h.model.cards.isEmpty)
        #expect(!h.model.open)
        h.stub.boardHandler = { _ in .success(Harness.standard()) }
        await h.load()
        #expect(h.model.loadError == nil)
    }

    // 開いていた項目が無くなった（404）。依頼の中なら依頼に戻り、項目のカードなら詳細を閉じる（設計 7.2 節）
    @Test func missingItemClosesDetail() async {
        let h = Harness()
        await h.load()
        h.model.openCard("request/alpha/r1")
        h.model.openItem(key("l1"))
        h.model.itemMissing(key("l2"))
        #expect(h.model.shownItem == key("l1"))
        h.model.itemMissing(key("l1"))
        #expect(h.model.shownRequest != nil)
        h.model.openCard("item/alpha/i1")
        h.model.itemMissing(key("i1"))
        #expect(!h.model.open)
    }

    // 切れているあいだは、前のプロセスで読んだカードを操作させない。つなぎ直したら、選んだカードと詳細に戻す（設計 6.6 節）
    @Test func forgetKeepsSelection() async {
        let h = Harness()
        await h.load()
        h.model.openCard("request/alpha/r1")
        h.model.openItem(key("l2"))
        h.model.beginDrag("request/alpha/r1")
        h.model.forget()
        #expect(!h.model.loaded)
        #expect(h.model.cards.isEmpty)
        #expect(h.model.dragging == nil)
        #expect(h.model.shownItem == nil)
        #expect(h.shown.value.last == .some(nil))
        await h.load()
        #expect(h.model.shownItem == key("l2"))
        #expect(h.shown.value.last == key("l2"))
    }
}
