import Foundation
import os
import Testing
@testable import HcqKit

private final class Box<T: Sendable>: @unchecked Sendable {
    private let lock: OSAllocatedUnfairLock<T>
    init(_ v: T) { lock = OSAllocatedUnfairLock(initialState: v) }
    var value: T { get { lock.withLock { $0 } } set { lock.withLock { $0 = newValue } } }
}

private func scope(org: String? = nil, view: AppView = .requests, showAll: Bool = false, generation: Int = 1) -> LoadGate.Scope {
    LoadGate.Scope(generation: generation, org: org, view: view, showAll: showAll)
}

/// 一覧に r1・r2 がある stub と、それをつないだ model。
@MainActor
private struct Harness {
    let stub = StubAPI()
    let toasts = ToastCenter(duration: .seconds(60))
    let model: RequestsModel
    let current = Box(scope())
    let ids = Box(["r1", "r2"])

    init() {
        let current = current, ids = ids
        model = RequestsModel(api: stub, toasts: toasts, currentScope: { current.value })
        stub.requestsHandler = { _, _ in .success(makeRequestsResponse(ids.value.map { makeRequestJSON(id: $0) })) }
    }

    func load() async { await model.load(scope: current.value) }
}

@MainActor
@Suite(.timeLimit(.minutes(1))) struct RequestsModelTests {
    @Test func readsGolden() async throws {
        let h = Harness()
        let golden = try JSONDecoder.hcq.decode(RequestsResponse.self, from: Golden.body("requests"))
        h.stub.requestsHandler = { _, _ in .success(golden) }
        #expect(!h.model.loaded)
        await h.load()
        #expect(h.model.loaded)
        #expect(h.model.enabled)
        #expect(h.model.list == golden.requests)
        #expect(h.model.unlinked.map(\.name) == ["acme-forgot", "beta-forgot", "beta-ask"])
        #expect(h.model.hcError == nil)
        #expect(h.model.selection == "acme/20261112-0845-01")
        #expect(h.model.selected == golden.requests[0])

        let broken = try JSONDecoder.hcq.decode(RequestsResponse.self, from: Golden.body("requests_rex_error"))
        h.stub.requestsHandler = { _, _ in .success(broken) }
        await h.load()
        #expect(h.model.rexError == "サーバーにつながらない")
        #expect(h.model.hcError == nil)
    }

    @Test func readsHcErrorAndDisabled() async {
        let h = Harness()
        h.stub.requestsHandler = { _, _ in .success(makeRequestsResponse([], extra: ["hc_error": "hc が無い", "enabled": false])) }
        await h.load()
        #expect(h.model.hcError == "hc が無い")
        #expect(!h.model.enabled)
        #expect(h.model.selection == nil)
    }

    @Test func reloadKeepsSelectionUntilItDisappears() async {
        let h = Harness()
        await h.load()
        h.model.move(1)
        #expect(h.model.selection == "alpha/r2")
        await h.load()
        #expect(h.model.selection == "alpha/r2")
        h.ids.value = ["r1"]
        await h.load()
        #expect(h.model.selection == "alpha/r1")
    }

    // 応答の届けの状態で、文を 3 つに分ける（app.js:848）
    @Test(arguments: [
        ("undelivered", "閉じた（未配達: boom。d で送り直す）"),
        ("pending", "閉じた（司令塔には、待ち受けが知らせる）"),
        ("delivered", "閉じて、司令塔に知らせた"),
    ])
    func closeToasts(state: String, text: String) async {
        let h = Harness()
        let asked = Box<[String]>([])
        h.stub.closeHandler = { org, id in
            asked.value.append("\(org)/\(id)")
            return .success(makeRequest(org: org, id: id, delivery: requestDelivery(state, error: "boom")))
        }
        await h.load()
        await h.model.close(h.model.list[0])
        #expect(asked.value == ["alpha/r1"])
        #expect(h.toasts.message == text)
        #expect(h.stub.count("requests") == 2)
    }

    @Test(arguments: [
        ("delivered", "送り直した"),
        ("pending", "待ち受けがもう一度知らせるように戻した"),
        ("undelivered", "まだ届かない: boom"),
    ])
    func redeliverToasts(state: String, text: String) async {
        let h = Harness()
        h.stub.requestsHandler = { _, _ in
            .success(makeRequestsResponse([makeRequestJSON(state: "done", extra: ["delivery": requestDelivery("undelivered")])]))
        }
        h.stub.redeliverRequestHandler = { org, id in
            .success(makeRequest(org: org, id: id, delivery: requestDelivery(state, error: "boom")))
        }
        await h.load()
        await h.model.redeliver(h.model.list[0])
        #expect(h.toasts.message == text)
        #expect(h.stub.count("redeliverRequest") == 1)
        #expect(h.stub.count("requests") == 2)
    }

    @Test func operationsNeedMatchingState() async {
        let h = Harness()
        await h.load()
        await h.model.redeliver(makeRequestView()) // 未配達ではない
        await h.model.close(makeRequestView(state: "done"))
        await h.model.close(makeRequestView(state: "dropped"))
        #expect(h.stub.calls == ["requests"])
    }

    // 404 と 409 では、文を出して進行中を読み直す（設計 7.2 節）。読み直しも失敗しても、POST の文を残す
    @Test(arguments: [APIError.conflict("依頼はもう終わっている"), .notFound("依頼が無い"), .unknownResult])
    func failedCloseToastsAndReloads(error: APIError) async {
        let h = Harness()
        h.stub.closeHandler = { _, _ in .failure(error) }
        await h.load()
        h.ids.value = ["r2"]
        await h.model.close(h.model.list[0])
        #expect(h.toasts.message == error.localizedDescription)
        #expect(h.model.list.map(\.id) == ["r2"])

        h.stub.requestsHandler = { _, _ in .failure(.transport("切れた")) }
        await h.model.close(h.model.list[0])
        #expect(h.toasts.message == error.localizedDescription)
    }

    // 進行中とプランを出すもとが無い構成。トーストではなく、画面の文として残す（設計 7.2 節）
    @Test func notFoundEmptiesListAndKeepsText() async {
        let h = Harness()
        await h.load()
        h.stub.requestsHandler = { _, _ in .failure(.notFound("使えない")) }
        await h.load()
        #expect(h.model.list.isEmpty)
        #expect(h.model.selection == nil)
        #expect(h.model.loadError?.contains("使えない") == true)
        #expect(h.toasts.message == nil)

        h.stub.requestsHandler = { _, _ in .success(makeRequestsResponse([makeRequestJSON()])) }
        await h.load()
        #expect(h.model.loadError == nil)
    }

    // 裏で読んでいるあいだの失敗は出さない（app.js:652）。403 は、どの表示でも知らせる
    @Test func failureToastsOnlyWhenShown() async {
        let h = Harness()
        let forbidden = Box(0)
        h.model.onForbidden = { forbidden.value += 1 }
        await h.load()
        h.current.value = scope(view: .queue)
        h.stub.requestsHandler = { _, _ in .failure(.transport("切れた")) }
        await h.load()
        #expect(h.toasts.message == nil)
        #expect(h.model.list.count == 2)
        h.stub.requestsHandler = { _, _ in .failure(.forbidden("")) }
        await h.load()
        #expect(forbidden.value == 1)

        h.current.value = scope()
        h.stub.requestsHandler = { _, _ in .failure(.transport("切れた")) }
        await h.load()
        #expect(h.toasts.message == "進行中を読み込めない: つながらない: 切れた")
    }

    // 表示を切り替えても、送り中の読み込みは使える。中身は表示で変わらない
    @Test func viewChangeKeepsInFlightResult() async {
        let h = Harness()
        let entered = TestGate(), gate = TestGate()
        h.stub.requestsHandler = { _, _ in
            await entered.open()
            await gate.wait()
            return .success(makeRequestsResponse([makeRequestJSON()]))
        }
        h.current.value = scope(view: .queue)
        let get = Task { await h.load() }
        await entered.wait()
        h.current.value = scope(view: .requests)
        await gate.open()
        await get.value
        #expect(h.model.list.map(\.id) == ["r1"])
    }

    // 範囲を変えると、同じ経路の要求が 2 つ同時に走る。どちらが先に返っても、古い方の結果は使わない（設計 8.4 節）
    @Test(arguments: ["org", "showAll", "generation"], [true, false])
    func staleScopeResultIsDropped(changed: String, oldFirst: Bool) async {
        let h = Harness()
        let entered = TestGate(), oldGate = TestGate(), newEntered = TestGate(), newGate = TestGate()
        let calls = Box(0)
        h.stub.requestsHandler = { _, _ in
            calls.value += 1
            if calls.value == 1 {
                await entered.open()
                await oldGate.wait()
                return .success(makeRequestsResponse([makeRequestJSON(id: "old")]))
            }
            await newEntered.open()
            await newGate.wait()
            return .success(makeRequestsResponse([makeRequestJSON(id: "new")]))
        }
        let old = Task { await h.load() }
        await entered.wait()
        switch changed {
        case "org": h.current.value = scope(org: "beta")
        case "showAll": h.current.value = scope(showAll: true)
        default: h.current.value = scope(generation: 2)
        }
        let new = Task { await h.load() }
        await newEntered.wait()
        if oldFirst {
            await oldGate.open()
            await old.value
            #expect(h.model.list.isEmpty)
            await newGate.open()
            await new.value
        } else {
            await newGate.open()
            await new.value
            await oldGate.open()
            await old.value
        }
        #expect(h.model.list.map(\.id) == ["new"])
    }

    // POST の前に始めた読み込みは、閉じる前の中身を返すので使わない（設計 8.4 節）
    @Test func loadStartedBeforePostIsDropped() async {
        let h = Harness()
        await h.load()
        let entered = TestGate(), gate = TestGate()
        h.stub.requestsHandler = { _, _ in
            await entered.open()
            await gate.wait()
            return .success(makeRequestsResponse([makeRequestJSON(id: "stale")]))
        }
        let get = Task { await h.load() }
        await entered.wait()
        h.stub.requestsHandler = { _, _ in .success(makeRequestsResponse([makeRequestJSON(id: "r2")])) }
        h.stub.closeHandler = { org, id in .success(makeRequest(org: org, id: id, delivery: requestDelivery("delivered"))) }
        await h.model.close(h.model.list[0])
        await gate.open()
        await get.value
        #expect(h.model.list.map(\.id) == ["r2"])
    }

    // POST の途中に始めた読み込みも、閉じる前の中身を返しうるので使わない（設計 8.4 節）。
    // 捨てないと、POST の後の読み直しが「同じ範囲を送り中」で始まらず、閉じた依頼が次の回まで一覧に残る
    @Test func loadStartedDuringPostIsDropped() async {
        let h = Harness()
        await h.load()
        let postEntered = TestGate(), postGate = TestGate()
        h.stub.closeHandler = { org, id in
            await postEntered.open()
            await postGate.wait()
            return .success(makeRequest(org: org, id: id, delivery: requestDelivery("delivered")))
        }
        let post = Task { await h.model.close(h.model.list[0]) }
        await postEntered.wait()

        let getEntered = TestGate(), getGate = TestGate()
        h.stub.requestsHandler = { _, _ in
            await getEntered.open()
            await getGate.wait()
            return .success(makeRequestsResponse([makeRequestJSON(id: "stale")]))
        }
        let get = Task { await h.load() }
        await getEntered.wait()
        h.stub.requestsHandler = { _, _ in .success(makeRequestsResponse([makeRequestJSON(id: "r2")])) }

        // POST とその後の読み直しが終わってから、途中に始めた読み込みが返る順にする
        await postGate.open()
        await post.value
        #expect(h.model.list.map(\.id) == ["r2"])
        await getGate.open()
        await get.value
        #expect(h.model.list.map(\.id) == ["r2"])
    }

    // 閉じている途中に別の依頼へ移ったら、応答が返っても選択を動かさない。同じ依頼への 2 回目は送らない
    @Test func closeInFlightKeepsOtherSelectionAndSendsOnce() async {
        let h = Harness()
        h.ids.value = ["r1", "r2", "r3"]
        await h.load()
        let r1 = h.model.list[0]
        let entered = TestGate(), gate = TestGate()
        let sent = Box(0)
        h.stub.closeHandler = { org, id in
            sent.value += 1
            // 2 回目が送られても、待ち合わせで止めずに返す。止めると、下の回数の確かめまで進まない
            if sent.value > 1 { return .success(makeRequest(org: org, id: id)) }
            await entered.open()
            await gate.wait()
            return .success(makeRequest(org: org, id: id, delivery: requestDelivery("delivered")))
        }
        let post = Task { await h.model.close(r1) }
        await entered.wait()
        #expect(h.model.busy == ["alpha/r1"])
        #expect(!h.model.canClose(r1))
        await h.model.close(r1)
        h.model.select("alpha/r3")
        h.ids.value = ["r2", "r3"]
        await gate.open()
        await post.value
        #expect(h.stub.count("close") == 1)
        #expect(h.model.busy.isEmpty)
        #expect(h.model.selection == "alpha/r3")
        #expect(h.model.list.map(\.id) == ["r2", "r3"])
    }

    @Test func timelineToggles() {
        let h = Harness()
        h.model.toggleTimeline("alpha/r1")
        #expect(h.model.timelineExpanded == ["alpha/r1"])
        h.model.toggleTimeline("alpha/r1")
        #expect(h.model.timelineExpanded.isEmpty)
    }

    @Test func forgetDropsList() async {
        let h = Harness()
        await h.load()
        h.model.forget()
        #expect(h.model.list.isEmpty)
        #expect(h.model.selected == nil)
        #expect(!h.model.loaded)
    }

    // 閉じた直後は、一覧もボードも閉じる前の中身のまま。そのカードから、もう一度送らない
    @Test func closedRequestIsNotSentAgainFromOldContent() async {
        let h = Harness()
        await h.load()
        let old = h.model.list[0]
        #expect(h.model.canClose(old))
        h.stub.closeHandler = { org, id in .success(makeRequest(org: org, id: id, delivery: requestDelivery("delivered"))) }
        await h.model.close(old)
        #expect(!h.model.canClose(old))
        await h.model.close(old)
        #expect(h.stub.count("close") == 1)
        #expect(h.model.canClose(h.model.list[1]))
        // 司令塔が開き直した依頼は、閉じたときより新しいので、また閉じられる
        #expect(h.model.canClose(makeRequestView(id: "r1", extra: ["updated_at": "2026-11-12T09:00:01+09:00"])))
    }

    @Test func canCloseNeedsConnectionAndOpenRequest() async {
        let h = Harness()
        await h.load()
        #expect(!h.model.canClose(makeRequestView(state: "done")))
        #expect(!h.model.canClose(makeRequestView(state: "dropped")))
        h.model.api = nil
        #expect(!h.model.canClose(makeRequestView()))
    }

    // 閉じられなかったら、また閉じられる
    @Test func failedCloseCanBeRetried() async {
        let h = Harness()
        await h.load()
        h.stub.closeHandler = { _, _ in .failure(.transport("切れた")) }
        await h.model.close(h.model.list[0])
        #expect(h.model.canClose(h.model.list[0]))
    }
}
