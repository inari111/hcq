import Foundation
import os
import Testing
@testable import HcqKit

private final class Box<T: Sendable>: @unchecked Sendable {
    private let lock: OSAllocatedUnfairLock<T>
    init(_ v: T) { lock = OSAllocatedUnfairLock(initialState: v) }
    var value: T { get { lock.withLock { $0 } } set { lock.withLock { $0 = newValue } } }
}

/// テストごとに別の UserDefaults の suite を使う。ふだんの設定（lastOrg など）を読み書きしないため。
/// suite の名前を一時ディレクトリの絶対パスにする。名前だけの suite は ~/Library/Preferences に plist を残すため。
@MainActor
private struct Harness {
    let stub = StubAPI()
    let suite = FileManager.default.temporaryDirectory.appendingPathComponent("hcq-AppModelTests-\(UUID().uuidString)").path
    let defaults: UserDefaults
    let model: AppModel

    init(saved: [String: Any] = [:]) {
        defaults = UserDefaults(suiteName: suite)!
        for (k, v) in saved { defaults.set(v, forKey: k) }
        model = AppModel(defaults: defaults, toasts: ToastCenter(duration: .seconds(60)))
        stub.itemsHandler = { _, _ in .success(makeItemsResponse(jsons: [makeItemJSON(org: "acme", id: "i1")], orgs: ["acme"])) }
        stub.itemHandler = { key in .success(makeDetail(org: key.org, id: key.id)) }
    }

    func cleanUp() {
        defaults.removePersistentDomain(forName: suite)
        // 中身を消しても、空の plist が一時ディレクトリに残るため
        try? FileManager.default.removeItem(atPath: suite + ".plist")
    }
}

@MainActor
@Suite(.timeLimit(.minutes(1))) struct AppModelTests {
    @Test func hiddenSkipsTick() async {
        let h = Harness()
        defer { h.cleanUp() }
        await h.model.connected(h.stub, generation: 1)
        // 見えているあいだは、同じ秒で一覧を読む。読まないなら、下の確かめが何も確かめない
        await h.model.tick(second: 3)
        #expect(h.stub.count("items") == 2)
        h.model.visible = false
        let before = h.stub.calls.count
        await h.model.tick(second: 3)
        await h.model.tick(second: 30)
        #expect(h.stub.calls.count == before)
    }

    @Test func becameVisibleLoadsNow() async {
        let h = Harness()
        defer { h.cleanUp() }
        h.model.visible = false
        // 隠れているあいだにつながったときは読まず、見えたときに読む
        await h.model.connected(h.stub, generation: 1)
        #expect(h.stub.count("items") == 0)
        await h.model.becameVisible()
        #expect(h.model.visible)
        #expect(h.stub.count("items") == 1)
    }

    @Test func orgChangeLoadsAll() async {
        let h = Harness()
        defer { h.cleanUp() }
        await h.model.connected(h.stub, generation: 1)
        let asked = Box<[String?]>([])
        h.stub.itemsHandler = { org, _ in
            asked.value.append(org)
            return .success(makeItemsResponse(jsons: [makeItemJSON(org: "acme", id: "a1")], orgs: ["acme", "beta"]))
        }
        await h.model.setOrg("acme")
        #expect(h.model.org == "acme")
        #expect(asked.value == ["acme"])
        #expect(h.model.queue.items.map(\.id) == ["a1"])
        #expect(h.defaults.string(forKey: "lastOrg") == "acme")
        // 段階 3、4 で、requests・plans・board も読むことを確かめる
    }

    @Test func savedOrgMissingFallsBackToAll() async {
        let missing = Harness(saved: ["lastOrg": "gone"])
        defer { missing.cleanUp() }
        missing.model.restoreSaved(orgs: ["acme"])
        #expect(missing.model.org == nil)

        let spelled = Harness(saved: ["lastOrg": "Acme"])
        defer { spelled.cleanUp() }
        spelled.model.restoreSaved(orgs: ["beta", "acme"])
        #expect(spelled.model.org == "acme")

        // つながったときは、最初の一覧が返した org の一覧で戻し、その org で読み直す
        let wired = Harness(saved: ["lastOrg": "ACME"])
        defer { wired.cleanUp() }
        let asked = Box<[String?]>([])
        wired.stub.itemsHandler = { org, _ in
            asked.value.append(org)
            return .success(makeItemsResponse(jsons: [], orgs: ["acme"]))
        }
        await wired.model.connected(wired.stub, generation: 1)
        #expect(asked.value == [nil, "acme"])
        #expect(wired.model.org == "acme")

        // 最初の一覧を読めなかったときは、org の一覧が分からないので戻さない。次に読めた回で戻す
        let retried = Harness(saved: ["lastOrg": "acme"])
        defer { retried.cleanUp() }
        retried.stub.itemsHandler = { _, _ in .failure(.transport("まだ起動中")) }
        await retried.model.connected(retried.stub, generation: 1)
        #expect(retried.model.org == nil)
        retried.stub.itemsHandler = { _, _ in .success(makeItemsResponse(jsons: [], orgs: ["acme"])) }
        await retried.model.tick(second: 3)
        #expect(retried.model.org == "acme")
    }

    @Test func connectedReloadsWithNewGeneration() async {
        let h = Harness()
        defer { h.cleanUp() }
        await h.model.connected(h.stub, generation: 1)
        // generation 1 の読み直しを、送り中のまま止めておく
        let entered = TestGate(), gate = TestGate()
        h.stub.itemsHandler = { _, _ in
            await entered.open()
            await gate.wait()
            return .success(makeItemsResponse(jsons: [makeItemJSON(id: "old")]))
        }
        let slow = Task { await h.model.tick(second: 3) }
        await entered.wait()

        let next = StubAPI()
        next.itemsHandler = { _, _ in .success(makeItemsResponse(jsons: [makeItemJSON(id: "new")])) }
        next.itemHandler = { key in .success(makeDetail(org: key.org, id: key.id)) }
        await h.model.connected(next, generation: 2)
        // 古い読み直しが送り中でも、新しいプロセスにすぐ読みに行く
        #expect(next.count("items") == 1)
        #expect(h.model.queue.items.map(\.id) == ["new"])

        await gate.open()
        await slow.value
        #expect(h.model.queue.items.map(\.id) == ["new"])
        #expect(h.model.queue.detail?.key.id == "new")
    }

    // 設計 6.6 節: 起動し直したら、新しいプロセスで詳細を読み直すまで、項目への操作を受け付けない
    @Test func reconnectDropsOldDetail() async {
        let h = Harness()
        defer { h.cleanUp() }
        await h.model.connected(h.stub, generation: 1)
        #expect(h.model.queue.detail?.key.id == "i1")
        h.model.disconnected()
        #expect(h.model.queue.detail == nil)
        #expect(h.model.queue.api == nil)

        let next = StubAPI()
        next.itemsHandler = { _, _ in .success(makeItemsResponse(jsons: [makeItemJSON(org: "acme", id: "i1")], orgs: ["acme"])) }
        next.itemHandler = { key in .success(makeDetail(org: key.org, id: key.id)) }
        await h.model.connected(next, generation: 2)
        #expect(next.count("item") == 1)
        #expect(h.model.queue.detailMatchesSelection)
    }

    // 切れたあとに届いた詳細は、前のプロセスで読んだもの。つながり直したら、読み直すまで操作を受け付けない（設計 6.6 節）
    @Test func detailArrivingAfterDisconnectIsDroppedOnReconnect() async {
        let h = Harness()
        defer { h.cleanUp() }
        await h.model.connected(h.stub, generation: 1)
        let entered = TestGate(), gate = TestGate()
        h.stub.itemHandler = { key in
            await entered.open()
            await gate.wait()
            return .success(makeDetail(org: key.org, id: key.id, extra: ["title": "前のプロセス"]))
        }
        let get = Task { await h.model.queue.loadDetail(scope: h.model.scope) }
        await entered.wait()
        h.model.disconnected()
        await gate.open()
        await get.value
        // generation はまだ変わっていないので、切れたあとに届いた詳細も入る。入らないなら、下の確かめが何も確かめない
        #expect(h.model.queue.detail?.item.title == "前のプロセス")

        // 隠れているあいだにつながると、見えるまで読み直さない。そのあいだも、前のプロセスの詳細に操作を受け付けない
        h.model.visible = false
        await h.model.connected(StubAPI(), generation: 2)
        #expect(h.model.queue.detail == nil)
        #expect(!h.model.queue.detailMatchesSelection)
    }

    // 設計 8.4 節: POST の途中で org を切り替えても、POST の後に出すのは新しい org の一覧と詳細
    @Test func orgChangeDuringPostShowsNewOrg() async {
        let h = Harness()
        defer { h.cleanUp() }
        let asked = Box<[String?]>([])
        h.stub.itemsHandler = { org, _ in
            asked.value.append(org)
            let all = [("acme", "a1"), ("acme", "a2"), ("beta", "b1")].filter { org == nil || $0.0 == org }
            return .success(makeItemsResponse(jsons: all.map { makeItemJSON(org: $0.0, id: $0.1) }, orgs: ["acme", "beta"]))
        }
        await h.model.connected(h.stub, generation: 1)
        let a1 = ItemKey(org: "acme", id: "a1"), b1 = ItemKey(org: "beta", id: "b1")
        #expect(h.model.queue.detail?.key == a1)

        let entered = TestGate(), gate = TestGate()
        h.stub.answerHandler = { key, _, _, _, _ in
            await entered.open()
            await gate.wait()
            return .success(makeItem(org: key.org, id: key.id, status: "answered"))
        }
        let post = Task { await h.model.queue.answer(action: "approve", choice: nil) }
        await entered.wait()
        // a1 への回答を送っている途中で、beta に切り替える
        #expect(h.model.queue.busy.contains(a1))
        await h.model.setOrg("beta")
        #expect(h.model.queue.detail?.key == b1)
        let assignments = h.model.queue.detailAssignments
        asked.value = []

        await gate.open()
        let answered = await post.value
        #expect(answered)
        // POST の後の読み直しも、切り替えた後の org で読む
        #expect(asked.value == ["beta"])
        #expect(h.model.org == "beta")
        #expect(h.model.queue.items.map(\.key) == [b1])
        #expect(h.model.queue.selection == b1)
        #expect(h.model.queue.detail?.key == b1)
        // b1 の詳細を一度も空にしていない。空にすると、b1 のコメント欄が作り直される
        #expect(h.model.queue.detailAssignments == assignments)
    }

    // 設計 7.2 節: 403 は token か Origin の誤り。hcq serve を起動し直す案内を出す
    @Test func forbiddenAsksForRestart() async {
        let h = Harness()
        defer { h.cleanUp() }
        h.stub.itemsHandler = { _, _ in .failure(.forbidden("token が合わない")) }
        await h.model.connected(h.stub, generation: 1)
        #expect(h.model.forbidden)

        // つながり直したら消える
        let next = StubAPI()
        next.itemsHandler = { _, _ in .success(makeItemsResponse(jsons: [makeItemJSON(id: "i1")])) }
        next.itemHandler = { key in .success(makeDetail(org: key.org, id: key.id)) }
        await h.model.connected(next, generation: 2)
        #expect(!h.model.forbidden)

        // POST の 403 でも出す
        next.answerHandler = { _, _, _, _, _ in .failure(.forbidden("Origin が合わない")) }
        await h.model.queue.answer(action: "approve", choice: nil)
        #expect(next.count("answer") == 1)
        #expect(h.model.forbidden)
    }

    // 設計 6.5 節: 終了の途中は読み直さず、送っている途中の POST は切らずに応答を待つ
    @Test func stopHaltsLoadsAndWaitsForPosts() async {
        let h = Harness()
        defer { h.cleanUp() }
        await h.model.connected(h.stub, generation: 1)
        // 止める前は、同じ秒で一覧を読む。読まないなら、下の確かめが何も確かめない
        await h.model.tick(second: 3)
        #expect(h.stub.count("items") == 2)

        let entered = TestGate(), gate = TestGate()
        h.stub.answerHandler = { key, _, _, _, _ in
            await entered.open()
            await gate.wait()
            return .success(makeItem(org: key.org, id: key.id, status: "answered"))
        }
        let post = Task { await h.model.queue.answer(action: "approve", choice: nil) }
        await entered.wait()

        h.model.stop()
        let waited = Box(false)
        let wait = Task { await h.model.waitForPosts(); waited.value = true }
        let before = h.stub.calls.count
        await h.model.tick(second: 3)
        await h.model.becameVisible()
        #expect(h.stub.calls.count == before)
        for _ in 0..<100 { await Task.yield() }
        #expect(!waited.value)

        await gate.open()
        _ = await post.value
        await wait.value
        #expect(waited.value)
        #expect(h.model.queue.busy.isEmpty)
    }

    // 「回答済み・後回しも表示」は、all を付けて読み直す（app.js:612-613）
    @Test func toggleShowAllReloadsWithAll() async {
        let h = Harness()
        defer { h.cleanUp() }
        await h.model.connected(h.stub, generation: 1)
        let asked = Box<[Bool]>([])
        h.stub.itemsHandler = { _, all in
            asked.value.append(all)
            return .success(makeItemsResponse(jsons: [makeItemJSON(org: "acme", id: "i1")], orgs: ["acme"]))
        }
        await h.model.toggleShowAll()
        #expect(asked.value == [true])
        #expect(h.model.queue.showAll)
    }

    // 一覧が 404（その org にキューが無い）なら、org を all に戻して読み直す（設計 7.2 節）
    @Test func org404FallsBackToAll() async {
        let h = Harness()
        defer { h.cleanUp() }
        await h.model.connected(h.stub, generation: 1)
        let asked = Box<[String?]>([])
        h.stub.itemsHandler = { org, _ in
            asked.value.append(org)
            if org == "gone" { return .failure(.notFound("キューが無い")) }
            return .success(makeItemsResponse(jsons: [makeItemJSON(id: "i1")]))
        }
        await h.model.setOrg("gone")
        #expect(h.model.org == nil)
        #expect(asked.value == ["gone", nil])
        #expect(h.model.queue.items.map(\.id) == ["i1"])
    }
}
