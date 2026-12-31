import Foundation
import os
import Testing
@testable import HcqKit

private final class Box<T: Sendable>: @unchecked Sendable {
    private let lock: OSAllocatedUnfairLock<T>
    init(_ v: T) { lock = OSAllocatedUnfairLock(initialState: v) }
    var value: T { get { lock.withLock { $0 } } set { lock.withLock { $0 = newValue } } }
}

private func key(_ id: String) -> ItemKey { ItemKey(org: "alpha", id: id) }

/// 条件が成り立つまで、ほかの仕事を進める。成り立たなければ諦めて返す。止まり続けず、続く確かめで落とすため。
@MainActor
private func until(_ condition: () -> Bool) async {
    for _ in 0..<100_000 where !condition() { await Task.yield() }
}

/// ボードに項目 i1・i2 と依頼 r1（項目 l1 が紐づく）がある AppModel。キューの一覧は q1・i1・i2。
@MainActor
private struct Harness {
    let stub = StubAPI()
    let suite = FileManager.default.temporaryDirectory.appendingPathComponent("hcq-AppModelBoardTests-\(UUID().uuidString)").path
    let defaults: UserDefaults
    let toasts = ToastCenter(duration: .seconds(60))
    let model: AppModel
    let board = Box(Harness.standard())
    /// 詳細の題。読み直したことを、中身で見分けるため
    let title = Box("初め")

    nonisolated static func standard(i1Folded: Bool = false) -> BoardResponse {
        makeBoardResponse([
            makeCardJSON("i1", kind: "item", column: "your-turn", folded: i1Folded),
            makeCardJSON("i2", kind: "item", column: "your-turn"),
            makeCardJSON("r1", request: ["linked_items": [makeItemJSON(id: "l1")]]),
        ])
    }

    init() async {
        defaults = UserDefaults(suiteName: suite)!
        model = AppModel(defaults: defaults, toasts: toasts)
        let board = board, title = title
        stub.itemsHandler = { _, _ in .success(makeItemsResponse(jsons: ["q1", "i1", "i2"].map { makeItemJSON(id: $0) })) }
        stub.itemHandler = { key in
            .success(makeDetail(org: key.org, id: key.id, primaryAction: "approve", extra: ["title": title.value]))
        }
        stub.requestsHandler = { _, _ in .success(makeRequestsResponse([makeRequestJSON()])) }
        stub.boardHandler = { _ in .success(board.value) }
        await model.connected(stub, generation: 1)
        await model.setView(.board)
    }

    /// 詳細を先に待つ。詳細が 404 だと、その中でボードの読み直しが新しく始まるため
    func settle() async {
        await model.queue.detailTask?.value
        await model.boardTask?.value
    }

    func cleanUp() {
        defaults.removePersistentDomain(forName: suite)
        try? FileManager.default.removeItem(atPath: suite + ".plist")
    }
}

@MainActor
@Suite(.timeLimit(.minutes(1))) struct AppModelBoardTests {
    @Test func switchViewReachesBoard() async {
        let h = await Harness()
        defer { h.cleanUp() }
        #expect(h.model.view == .board)
        #expect(h.defaults.string(forKey: "lastView") == "board")
        await h.model.switchView(1)
        #expect(h.model.view == .queue)
        await h.model.switchView(-1)
        #expect(h.model.view == .board)
    }

    // 設計 8.7 節: 出しているあいだは 10 秒、ほかの表示では 30 秒ごと。表示を移ったときは、すぐ読む
    @Test func tickReadsBoard() async {
        let h = await Harness()
        defer { h.cleanUp() }
        #expect(h.stub.count("board") == 2)
        await h.model.tick(second: 10)
        #expect(h.stub.count("board") == 3)
        #expect(h.stub.count("requests") == 1)
        await h.model.setView(.requests)
        await h.model.tick(second: 10)
        #expect(h.stub.count("board") == 3)
        await h.model.tick(second: 30)
        #expect(h.stub.count("board") == 4)
        await h.model.setView(.board)
        h.model.stop()
        await h.model.tick(second: 30)
        #expect(h.stub.count("board") == 5)
    }

    @Test func moveAndToggleFollowBoard() async {
        let h = await Harness()
        defer { h.cleanUp() }
        h.model.move(1)
        #expect(h.model.board.selection == "item/alpha/i2")
        #expect(h.model.queue.selection == key("q1"))
        let calls = h.stub.calls.count
        await h.model.toggleShowAll()
        #expect(h.model.board.foldOpen)
        #expect(!h.model.queue.showAll)
        // 後回しの開け閉めは、手元の中身だけで描ける
        #expect(h.stub.calls.count == calls)
    }

    @Test func openedItemIsShown() async {
        let h = await Harness()
        defer { h.cleanUp() }
        // キューで出していた詳細に、ボードのキーを効かせない
        #expect(h.model.shownDetail == nil)
        h.model.board.enter()
        #expect(h.model.shownDetail == nil)
        await h.settle()
        #expect(h.model.shownDetail?.key == key("i1"))
        h.model.board.escape()
        #expect(h.model.shownDetail == nil)
        #expect(h.model.queue.detail == nil)
        // 閉じているあいだに読まれた詳細にも、キーを効かせない
        await h.model.queue.loadDetail(scope: h.model.scope)
        #expect(h.model.queue.detail != nil)
        #expect(h.model.shownDetail == nil)

        h.model.board.openCard("request/alpha/r1")
        #expect(h.model.shownRequest?.key == "alpha/r1")
        h.model.board.openItem(key("l1"))
        await h.settle()
        #expect(h.model.view == .board)
        #expect(h.model.shownDetail?.key == key("l1"))
        #expect(h.model.shownRequest == nil)
        // 進行中では、進行中で選んだ依頼
        await h.model.setView(.requests)
        #expect(h.model.shownDetail == nil)
        #expect(h.model.shownRequest == h.model.requests.selected)
        await h.model.setView(.plans)
        #expect(h.model.shownRequest == nil)
    }

    // j で選び直した直後は、新しい詳細が出るまで、項目への操作を受け付けない（設計 8.4 節）
    @Test func movingDropsOldDetailAtOnce() async {
        let h = await Harness()
        defer { h.cleanUp() }
        h.model.board.enter()
        await h.settle()
        h.model.queue.comment.mode = .reject
        h.model.move(1)
        #expect(h.model.shownDetail == nil)
        #expect(h.model.queue.comment.mode == CommentMode.none)
        await h.model.queue.answer(action: "approve", choice: nil)
        #expect(h.stub.count("answer") == 0)
        await h.settle()
        #expect(h.model.shownDetail?.key == key("i2"))
    }

    // 閉じたあとに届いた詳細は使わない。使うと、開き直したときに古い詳細が残る
    @Test func detailArrivingAfterCloseIsDropped() async {
        let h = await Harness()
        defer { h.cleanUp() }
        let entered = TestGate(), gate = TestGate()
        h.stub.itemHandler = { key in
            await entered.open()
            await gate.wait()
            return .success(makeDetail(org: key.org, id: key.id))
        }
        h.model.board.enter()
        let get = h.model.queue.detailTask
        await entered.wait()
        h.model.board.escape()
        await gate.open()
        await get?.value
        #expect(h.model.queue.detail == nil)
    }

    // ボードで開いた項目は、ボードの読み直しのときに読む。中身が同じなら置き換えない（設計 8.7 節）
    @Test func boardReloadRefreshesOpenedItem() async {
        let h = await Harness()
        defer { h.cleanUp() }
        h.model.board.enter()
        await h.settle()
        let assignments = h.model.queue.detailAssignments
        h.model.queue.comment.mode = .reply
        await h.model.tick(second: 10)
        #expect(h.model.queue.detailAssignments == assignments)
        #expect(h.model.queue.comment.mode == .reply)
        h.title.value = "直した"
        await h.model.tick(second: 10)
        #expect(h.model.shownDetail?.item.title == "直した")
    }

    // 回答したカードを選んだまま読み直す。カードは作業中か要確認の列に移る（app.js:421-422）
    @Test func answerKeepsCardAndReloadsBoard() async {
        let h = await Harness()
        defer { h.cleanUp() }
        h.model.board.enter()
        await h.settle()
        h.stub.answerHandler = { key, _, _, _, _ in .success(makeItem(org: key.org, id: key.id, status: "answered")) }
        h.title.value = "回答した後"
        h.board.value = makeBoardResponse([
            makeCardJSON("i2", kind: "item", column: "your-turn"), makeCardJSON("i1", kind: "item", column: "working"),
        ])
        let before = h.stub.count("board")
        await h.model.queue.answer(action: "approve", choice: nil)
        await h.settle()
        #expect(h.stub.count("board") == before + 1)
        #expect(h.model.board.selection == "item/alpha/i1")
        #expect(h.model.board.cards.last?.column == "working")
        #expect(h.model.queue.selection == key("i1"))
        #expect(h.model.shownDetail?.item.title == "回答した後")
    }

    // POST の応答を待つあいだに別のカードへ移ったら、出ている詳細とコメント欄に触らない
    @Test func postForOtherCardKeepsShownDetail() async {
        let h = await Harness()
        defer { h.cleanUp() }
        h.model.board.enter()
        await h.settle()
        let entered = TestGate(), gate = TestGate()
        h.stub.answerHandler = { key, _, _, _, _ in
            await entered.open()
            await gate.wait()
            return .success(makeItem(org: key.org, id: key.id, status: "answered"))
        }
        let post = Task { await h.model.queue.answer(action: "approve", choice: nil) }
        await entered.wait()
        h.model.move(1)
        await h.settle()
        h.model.queue.comment.mode = .reply
        h.model.queue.drafts[key("i2")] = "書きかけ"
        let assignments = h.model.queue.detailAssignments
        await gate.open()
        _ = await post.value
        await h.settle()
        #expect(h.model.shownDetail?.key == key("i2"))
        #expect(h.model.queue.detailAssignments == assignments)
        #expect(h.model.queue.comment.mode == .reply)
        #expect(h.model.queue.drafts[key("i2")] == "書きかけ")
        #expect(h.model.board.selection == "item/alpha/i2")
    }

    @Test func snoozeFoldsCardAndClosesDetail() async {
        let h = await Harness()
        defer { h.cleanUp() }
        h.model.board.enter()
        await h.settle()
        h.stub.snoozeHandler = { key, _ in .success(makeItem(org: key.org, id: key.id)) }
        h.board.value = Harness.standard(i1Folded: true)
        await h.model.queue.snooze()
        await h.settle()
        #expect(h.model.board.selection == "item/alpha/i2")
        #expect(!h.model.board.open)
        #expect(h.model.shownDetail == nil)
    }

    // POST の前と途中に始めたボードの読み込みは、POST の前の中身を返しうるので使わない（設計 8.4 節）
    @Test(arguments: ["item", "request"], [true, false])
    func boardLoadAroundPostIsDropped(target: String, beforePost: Bool) async {
        let h = await Harness()
        defer { h.cleanUp() }
        h.model.board.openCard(target == "item" ? "item/alpha/i1" : "request/alpha/r1")
        await h.settle()

        let postEntered = TestGate(), postGate = TestGate()
        h.stub.snoozeHandler = { key, _ in
            await postEntered.open()
            await postGate.wait()
            return .success(makeItem(org: key.org, id: key.id))
        }
        h.stub.closeHandler = { org, id in
            await postEntered.open()
            await postGate.wait()
            return .success(makeRequest(org: org, id: id, delivery: requestDelivery("delivered")))
        }
        let getEntered = TestGate(), getGate = TestGate()
        let slowLoad = { @MainActor () -> Task<Void, Never> in
            h.stub.boardHandler = { _ in
                await getEntered.open()
                await getGate.wait()
                return .success(makeBoardResponse([makeCardJSON("stale")]))
            }
            return Task { await h.model.tick(second: 10) }
        }
        let startPost = { @MainActor () -> Task<Void, Never> in
            let request = h.model.shownRequest
            return Task { if let request { await h.model.requests.close(request) } else { await h.model.queue.snooze() } }
        }
        let get: Task<Void, Never>, post: Task<Void, Never>
        if beforePost {
            get = slowLoad()
            await getEntered.wait()
            post = startPost()
            await postEntered.wait()
        } else {
            post = startPost()
            await postEntered.wait()
            get = slowLoad()
            await getEntered.wait()
        }
        h.stub.boardHandler = { _ in .success(makeBoardResponse([makeCardJSON("fresh")])) }
        if beforePost {
            // POST の途中に返っても使わない
            await getGate.open()
            await get.value
            #expect(h.model.board.cards.count == 3)
        }
        await postGate.open()
        await post.value
        await h.settle()
        #expect(h.model.board.cards.map(\.id) == ["fresh"])
        await getGate.open()
        await get.value
        #expect(h.model.board.cards.map(\.id) == ["fresh"])
    }

    // ボードは hc か rex を呼ぶので遅い。回答の終わりを待たせると、コメント欄を出るのが遅れ、続けて押した j が欄に入る
    @Test func slowBoardDoesNotDelayAnswer() async {
        let h = await Harness()
        defer { h.cleanUp() }
        h.model.board.enter()
        await h.settle()
        h.stub.answerHandler = { key, _, _, _, _ in .success(makeItem(org: key.org, id: key.id, status: "answered")) }
        let gate = TestGate()
        h.stub.boardHandler = { _ in
            await gate.wait()
            return .success(Harness.standard())
        }
        #expect(await h.model.queue.answer(action: "approve", choice: nil))
        // 詳細も、ボードを待たずに読み直す
        await until { h.model.shownDetail != nil }
        #expect(h.model.shownDetail != nil)
        await gate.open()
        await h.settle()
    }

    // 依頼を閉じたら、進行中とボードを読み直す（app.js:1118-1122）。失敗でも読み直す
    @Test(arguments: [true, false])
    func closeReloadsBoard(succeeds: Bool) async {
        let h = await Harness()
        defer { h.cleanUp() }
        h.model.board.openCard("request/alpha/r1")
        h.stub.closeHandler = { org, id in
            succeeds ? .success(makeRequest(org: org, id: id, delivery: requestDelivery("delivered"))) : .failure(.conflict("もう終わっている"))
        }
        let boards = h.stub.count("board"), requests = h.stub.count("requests")
        await h.model.requests.close(h.model.shownRequest!)
        await h.settle()
        #expect(h.stub.count("board") == boards + 1)
        #expect(h.stub.count("requests") == requests + 1)
        #expect(h.model.board.open)

        // ほかの表示では、ボードは次の回に読む
        await h.model.setView(.requests)
        let after = h.stub.count("board")
        await h.model.requests.close(makeRequestView(id: "r2"))
        await h.settle()
        #expect(h.stub.count("board") == after)
    }

    // 終了の途中は、POST の応答が返ってもボードを読み直さない（設計 6.5 節）
    @Test func stopHaltsReloadAfterPost() async {
        let h = await Harness()
        defer { h.cleanUp() }
        h.model.board.enter()
        await h.settle()
        let entered = TestGate(), gate = TestGate()
        h.stub.snoozeHandler = { key, _ in
            await entered.open()
            await gate.wait()
            return .success(makeItem(org: key.org, id: key.id))
        }
        let post = Task { await h.model.queue.snooze() }
        await entered.wait()
        h.model.stop()
        let boards = h.stub.count("board"), details = h.stub.count("item")
        await gate.open()
        await post.value
        await h.settle()
        #expect(h.stub.count("board") == boards)
        #expect(h.stub.count("item") == details)
    }

    // POST の後の読み直しの失敗で、POST の結果の文を消さない（設計 7.1 節）
    @Test func postToastSurvivesBoardFailure() async {
        let h = await Harness()
        defer { h.cleanUp() }
        h.model.board.enter()
        await h.settle()
        h.stub.snoozeHandler = { key, _ in .success(makeItem(org: key.org, id: key.id)) }
        h.stub.boardHandler = { _ in .failure(.transport("切れた")) }
        h.stub.itemHandler = { _ in .failure(.transport("切れた")) }
        await h.model.queue.snooze()
        await h.settle()
        #expect(h.toasts.message == "1 時間後回しにした")
    }

    // 開いた項目が無い（404）なら、詳細を閉じてボードを読み直す（設計 7.2 節）
    @Test func missingItemClosesDetailAndReloads() async {
        let h = await Harness()
        defer { h.cleanUp() }
        h.stub.itemHandler = { _ in .failure(.notFound("項目が無い")) }
        let before = h.stub.count("board")
        h.model.board.enter()
        await h.settle()
        #expect(!h.model.board.open)
        #expect(h.stub.count("board") == before + 1)
        #expect(h.toasts.message != nil)

        // 操作の 404 でも閉じる
        h.stub.itemHandler = { key in .success(makeDetail(org: key.org, id: key.id, primaryAction: "approve")) }
        h.model.board.enter()
        await h.settle()
        h.stub.answerHandler = { _, _, _, _, _ in .failure(.notFound("項目が無い")) }
        await h.model.queue.answer(action: "approve", choice: nil)
        await h.settle()
        #expect(!h.model.board.open)
    }

    // ほかの表示にいるあいだの読み直しで開いていた項目が無くなっても、キューの詳細に触らない
    @Test func boardReloadInQueueKeepsQueueDetail() async {
        let h = await Harness()
        defer { h.cleanUp() }
        h.model.board.enter()
        await h.settle()
        await h.model.setView(.queue)
        #expect(h.model.queue.detailMatchesSelection)
        h.model.queue.select(key("q1"))
        await h.settle()
        h.board.value = makeBoardResponse([makeCardJSON("n")])
        let assignments = h.model.queue.detailAssignments
        await h.model.board.load(scope: h.model.board.currentScope())
        #expect(!h.model.board.open)
        #expect(h.model.queue.detailAssignments == assignments)
        #expect(h.model.queue.selection == key("q1"))
        #expect(h.model.shownDetail?.key == key("q1"))
    }

    // 項目を開いたままほかの表示に移って戻ると、同じ項目を読み直して出す
    @Test func returningToBoardReloadsOpenedItem() async {
        let h = await Harness()
        defer { h.cleanUp() }
        h.model.board.openCard("item/alpha/i2")
        await h.settle()
        await h.model.setView(.queue)
        h.model.queue.select(key("q1"))
        await h.settle()
        let gate = TestGate()
        h.stub.boardHandler = { _ in
            await gate.wait()
            return .success(Harness.standard())
        }
        let back = Task { await h.model.setView(.board) }
        await until { h.model.shownDetail?.key == key("i2") }
        #expect(h.model.shownDetail?.key == key("i2"))
        await gate.open()
        await back.value
    }

    // つなぎ直しても、開いていた項目に戻る。読み直すまでは、項目にも依頼にも操作を受け付けない（設計 6.6 節）
    @Test func reconnectRestoresOpenedItem() async {
        let h = await Harness()
        defer { h.cleanUp() }
        h.model.board.openCard("item/alpha/i2")
        await h.settle()
        h.model.disconnected()
        #expect(h.model.board.api == nil)
        #expect(h.model.shownDetail == nil)
        #expect(!h.model.board.loaded)
        await h.model.connected(h.stub, generation: 2)
        await h.settle()
        #expect(h.model.shownDetail?.key == key("i2"))
    }
}
