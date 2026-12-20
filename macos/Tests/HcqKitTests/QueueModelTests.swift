import Foundation
import os
import Testing
@testable import HcqKit

private func scope(org: String? = nil, showAll: Bool = false) -> LoadGate.Scope {
    LoadGate.Scope(generation: 1, org: org, view: .queue, showAll: showAll)
}

private let k1 = ItemKey(org: "alpha", id: "i1")
private let k2 = ItemKey(org: "alpha", id: "i2")

private final class Box<T: Sendable>: @unchecked Sendable {
    private let lock: OSAllocatedUnfairLock<T>
    init(_ v: T) { lock = OSAllocatedUnfairLock(initialState: v) }
    var value: T { get { lock.withLock { $0 } } set { lock.withLock { $0 = newValue } } }
}

/// 一覧に i1・i2 があり、詳細は key ごとに返す stub と、それをつないだ model。
@MainActor
private struct Harness {
    let stub = StubAPI()
    let toasts = ToastCenter(duration: .seconds(60))
    let model: QueueModel
    let currentScope = Box(scope())

    init(thread: Int = 0, listItems: [String] = ["i1", "i2"], delivery: (state: String, error: String, attempts: Int)? = nil) {
        let box = currentScope
        model = QueueModel(api: stub, toasts: toasts, currentScope: { box.value })
        let ids = Box(listItems)
        stub.itemsHandler = { _, _ in
            .success(makeItemsResponse(jsons: ids.value.map { makeItemJSON(id: $0) }))
        }
        stub.itemHandler = { key in
            let entries: [[String: Any]] = (0..<thread).map { _ in
                ["role": "agent", "text": "x", "at": "2026-11-12T09:00:00+09:00"]
            }
            return .success(makeDetail(id: key.id, primaryAction: "approve", negativeAction: "reject",
                                       extra: thread > 0 ? ["thread": entries] : [:]))
        }
        listIDs = ids
    }
    let listIDs: Box<[String]>

    /// 一覧と詳細を読み、i1 を選んだ状態にする。stub の記録は消さない。
    func load() async { await model.loadList(scope: scope()) }
}

@MainActor
@Suite struct QueueModelTests {
    @Test func selectClearsDetailMatch() async {
        let h = Harness()
        await h.load()
        #expect(h.model.selection == k1)
        #expect(h.model.detailMatchesSelection)
        h.model.select(k2)
        #expect(!h.model.detailMatchesSelection)
        await h.model.detailTask?.value
        #expect(h.model.detailMatchesSelection)
        #expect(h.model.detail?.key == k2)
    }

    @Test func sameDetailIsNotReplaced() async {
        let h = Harness()
        h.model.selection = k1
        await h.model.loadDetail(scope: scope())
        await h.model.loadDetail(scope: scope())
        #expect(h.stub.count("item") == 2)
        #expect(h.model.detailAssignments == 1)
    }

    @Test func answerSendsSeenAndDraft() async {
        let h = Harness(thread: 2, listItems: ["i1", "i2", "i3"])
        let sent = Box<[String]>([])
        h.stub.answerHandler = { key, action, choice, comment, seen in
            sent.value = [key.id, action, choice ?? "-", comment, String(seen)]
            return .success(makeItem(id: key.id, status: "answered"))
        }
        await h.load()
        h.model.select(k2)
        await h.model.detailTask?.value
        #expect(h.model.detail?.key == k2)
        h.model.drafts[k2] = "  理由 \n"
        h.listIDs.value = ["i1", "i3"] // i2 が消えた一覧。先頭の i1 ではなく、回答前の並びの次の i3 になる（app.js:423-427）
        let listsBefore = h.stub.count("items"), detailsBefore = h.stub.count("item")
        await h.model.answer(action: "approve", choice: nil)
        #expect(sent.value == ["i2", "approve", "-", "理由", "2"])
        #expect(h.model.drafts[k2] == nil)
        #expect(h.stub.count("items") == listsBefore + 1)
        #expect(h.stub.count("item") == detailsBefore + 1)
        #expect(h.model.selection == ItemKey(org: "alpha", id: "i3"))
        #expect(h.model.detail?.key == ItemKey(org: "alpha", id: "i3"))
        #expect(h.toasts.message == "回答した: approve")
    }

    @Test func answer409Reloads() async {
        let h = Harness()
        h.stub.answerHandler = { _, _, _, _, _ in .failure(.conflict("回答済み")) }
        await h.load()
        h.model.drafts[k1] = "理由"
        let listsBefore = h.stub.count("items"), detailsBefore = h.stub.count("item")
        await h.model.answer(action: "approve", choice: nil)
        #expect(h.toasts.message?.contains("回答済み") == true)
        #expect(h.stub.count("items") == listsBefore + 1)
        #expect(h.stub.count("item") == detailsBefore + 1)
        #expect(h.model.drafts[k1] == "理由")
    }

    @Test func detail404ClosesDetail() async {
        let h = Harness()
        await h.load()
        #expect(h.model.detail?.key == k1) // 先に詳細を出しておく。無いと、nil の確かめが何も確かめない
        h.stub.itemHandler = { _ in .failure(.notFound("項目が無い")) }
        let listsBefore = h.stub.count("items")
        await h.model.loadDetail(scope: scope())
        #expect(h.model.detail == nil)
        #expect(h.stub.count("items") == listsBefore + 1)
    }

    @Test func unknownResultKeepsDraft() async {
        let h = Harness()
        h.stub.answerHandler = { _, _, _, _, _ in .failure(.unknownResult) }
        await h.load()
        h.model.drafts[k1] = "理由"
        await h.model.answer(action: "approve", choice: nil)
        #expect(h.toasts.message?.contains("結果が分からない") == true)
        #expect(h.model.drafts[k1] == "理由")
        #expect(h.stub.count("answer") == 1)
        #expect(h.model.busy.isEmpty)
    }

    @Test func busyBlocksSecondPost() async {
        let h = Harness()
        let gate = TestGate()
        h.stub.answerHandler = { key, _, _, _, _ in
            await gate.wait()
            return .success(makeItem(id: key.id))
        }
        await h.load()
        let first = Task { await h.model.answer(action: "approve", choice: nil) }
        for _ in 0..<1000 where h.stub.count("answer") == 0 { await Task.yield() }
        #expect(h.model.busy.contains(k1))
        await h.model.snooze()
        #expect(h.stub.count("snooze") == 0)
        await gate.open()
        _ = await first.value
        #expect(h.model.busy.isEmpty)
    }

    @Test func replyEmptyToasts() async {
        let h = Harness()
        await h.load()
        h.model.drafts[k1] = " \n "
        await h.model.reply()
        #expect(h.toasts.message == "AI に返すコメントが空")
        #expect(h.stub.count("reply") == 0)
    }

    @Test func noTargetToast() async {
        let h = Harness()
        h.stub.replyHandler = { key, _ in
            .success(makeItem(id: key.id, delivery: (state: "no-target", error: "", attempts: 0)))
        }
        await h.load()
        h.model.drafts[k1] = "返事"
        await h.model.reply()
        #expect(h.toasts.message == "コメントを残した（from が空なので送っていない）")
        #expect(h.model.drafts[k1] == nil)
    }

    @Test func listOrg404FallsBackToAll() async {
        let h = Harness()
        h.stub.itemsHandler = { org, _ in
            org == "x" ? .failure(.notFound("キューが無い")) : .success(makeItemsResponse(jsons: [makeItemJSON()]))
        }
        h.currentScope.value = scope(org: "x")
        let called = Box(0)
        h.model.onOrgFallback = { called.value += 1; h.currentScope.value = scope(org: nil) }
        await h.model.loadList(scope: scope(org: "x"))
        #expect(called.value == 1)
        #expect(h.toasts.message == "org x のキューが無いので all に戻した")
        #expect(h.stub.count("items") == 2)
        #expect(h.model.items.count == 1)
    }

    // 読んでいるあいだに選び直したら、前の項目の詳細を捨てる（設計 8.4）
    @Test func detailForUnselectedItemIsDropped() async {
        let h = Harness()
        let gate = TestGate()
        h.stub.itemHandler = { key in
            if key == k1 { await gate.wait() }
            return .success(makeDetail(id: key.id))
        }
        h.model.selection = k1
        let slow = Task { await h.model.loadDetail(scope: scope()) }
        for _ in 0..<1000 where h.stub.count("item") == 0 { await Task.yield() }
        h.model.select(nil)
        await gate.open()
        await slow.value
        #expect(h.model.detail == nil)
    }

    @Test func failedListLoadStillReloadsLater() async {
        let h = Harness()
        h.stub.itemsHandler = { _, _ in .failure(.transport("切れた")) }
        await h.model.loadList(scope: scope())
        #expect(h.toasts.message?.contains("読み込めない") == true)
        h.stub.itemsHandler = { _, _ in .success(makeItemsResponse(jsons: [makeItemJSON()])) }
        await h.model.loadList(scope: scope())
        #expect(h.model.items.count == 1)
    }

    @Test func detailGetStartedDuringPostIsDropped() async {
        let h = Harness()
        let gate = TestGate()
        h.stub.snoozeHandler = { key, _ in
            await gate.wait()
            return .success(makeItem(id: key.id))
        }
        await h.load()
        let post = Task { await h.model.snooze() }
        for _ in 0..<1000 where h.stub.count("snooze") == 0 { await Task.yield() }
        // POST の間に始めた詳細の GET は、POST の前の中身を返す
        let stale = makeDetail(id: "i1", extra: ["title": "古い"])
        let hold = TestGate()
        let first = Box(true)
        h.stub.itemHandler = { key in
            // 最初の 1 回（POST の間に始めた GET）だけ、古い中身を遅れて返す。POST の後の読み直しは新しい中身
            let isStale = first.value
            first.value = false
            if isStale { await hold.wait(); return .success(stale) }
            return .success(makeDetail(id: key.id))
        }
        let get = Task { await h.model.loadDetail(scope: scope()) }
        for _ in 0..<1000 where h.stub.count("item") < 2 { await Task.yield() }
        await gate.open()
        await post.value
        await hold.open()
        await get.value
        #expect(h.model.detail?.item.title != "古い")
    }

    @Test func answerIgnoredWhenNotOpenOrNotMatching() async {
        let h = Harness()
        h.stub.itemHandler = { key in .success(makeDetail(id: key.id, status: "answered")) }
        await h.load()
        await h.model.answer(action: "approve", choice: nil)
        #expect(h.stub.count("answer") == 0)
        h.stub.itemHandler = { key in .success(makeDetail(id: key.id)) }
        await h.model.loadDetail(scope: scope())
        h.model.select(k2) // 詳細は i1 のまま
        h.model.detailTask?.cancel()
        await h.model.answer(action: "approve", choice: nil)
        #expect(h.stub.count("answer") == 0)
    }

    @Test func answerResetsCommentTarget() async {
        let h = Harness()
        h.stub.answerHandler = { key, _, _, _, _ in .success(makeItem(id: key.id)) }
        await h.load()
        h.model.comment.mode = .reject
        await h.model.answer(action: "approve", choice: nil)
        #expect(h.model.comment.mode == .none)
    }

    @Test func answerTargetsShownDetailNotSelection() async {
        let h = Harness()
        let target = Box("")
        h.stub.answerHandler = { key, _, _, _, _ in target.value = key.id; return .success(makeItem(id: key.id)) }
        await h.load()
        h.model.detailTask?.cancel()
        h.model.selection = k2 // 選んだだけで、詳細はまだ i1
        await h.model.answer(action: "approve", choice: nil)
        #expect(h.stub.count("answer") == 0)
        h.model.selection = k1
        await h.model.answer(action: "approve", choice: nil)
        #expect(target.value == "i1")
    }

    // POST の後の読み直しが失敗しても、結果の文を消さない（設計 7.1）
    @Test func unknownResultToastSurvivesFailedReload() async {
        let h = Harness()
        h.stub.answerHandler = { _, _, _, _, _ in .failure(.unknownResult) }
        await h.load()
        h.stub.itemsHandler = { _, _ in .failure(.transport("接続できない")) }
        await h.model.answer(action: "approve", choice: nil)
        #expect(h.toasts.message?.contains("結果が分からない") == true)
    }

    @Test func successToastSurvivesFailedReload() async {
        let h = Harness()
        h.stub.snoozeHandler = { key, _ in .success(makeItem(id: key.id)) }
        await h.load()
        h.stub.itemsHandler = { _, _ in .failure(.transport("接続できない")) }
        await h.model.snooze()
        #expect(h.toasts.message == "1 時間後回しにした")
    }

    // 続けて選び直しても、詳細を空にせず、偽のエラーを出さない
    @Test func secondSelectBeforeFirstLoadStarts() async {
        let h = Harness(listItems: ["i1", "i2", "i3"])
        // APIClient と同じく、キャンセルされた Task の GET は失敗にする
        h.stub.itemHandler = { key in
            Task.isCancelled ? .failure(.transport("cancelled")) : .success(makeDetail(id: key.id))
        }
        await h.load()
        let k3 = ItemKey(org: "alpha", id: "i3")
        h.model.select(k2)
        let first = h.model.detailTask
        h.model.select(k3)
        // 2 つ目の Task は、1 つ目が送り中なら何もせず終わるので、両方を待つ
        await first?.value
        await h.model.detailTask?.value
        #expect(h.model.detail?.key == k3)
        #expect(h.toasts.message == nil)
    }

    @Test func selectABAEndsOnA() async {
        let h = Harness()
        h.stub.itemHandler = { key in
            Task.isCancelled ? .failure(.transport("cancelled")) : .success(makeDetail(id: key.id))
        }
        await h.load()
        h.model.select(k2)
        let first = h.model.detailTask
        h.model.select(k1)
        await first?.value
        await h.model.detailTask?.value
        #expect(h.model.detail?.key == k1)
        #expect(h.toasts.message == nil)
    }

    // 守りの行を外したら落ちる確かめ
    @Test func failedDetailLoadStillReloadsLater() async {
        let h = Harness()
        h.stub.itemHandler = { _ in .failure(.transport("切れた")) }
        h.model.selection = k1
        await h.model.loadDetail(scope: scope())
        h.stub.itemHandler = { key in .success(makeDetail(id: key.id)) }
        await h.model.loadDetail(scope: scope())
        #expect(h.model.detail?.key == k1)
    }

    @Test func detailGetInFlightWhenPostStartsIsDropped() async {
        let h = Harness()
        await h.load()
        let hold = TestGate(), gate = TestGate()
        let first = Box(true)
        h.stub.itemHandler = { key in
            let isStale = first.value
            first.value = false
            if isStale { await hold.wait(); return .success(makeDetail(id: key.id, extra: ["title": "古い"])) }
            return .success(makeDetail(id: key.id))
        }
        h.stub.snoozeHandler = { key, _ in await gate.wait(); return .success(makeItem(id: key.id)) }
        let get = Task { await h.model.loadDetail(scope: scope()) }
        for _ in 0..<1000 where h.stub.count("item") < 2 { await Task.yield() }
        let post = Task { await h.model.snooze() }
        for _ in 0..<1000 where h.stub.count("snooze") == 0 { await Task.yield() }
        // POST を送っている間に、POST の前に始めた GET が返る。使うと、古い中身が出る
        await hold.open()
        await get.value
        #expect(h.model.detail?.item.title != "古い")
        await gate.open()
        await post.value
    }
}
