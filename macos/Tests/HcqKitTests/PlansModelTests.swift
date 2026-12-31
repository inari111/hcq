import Foundation
import os
import Testing
@testable import HcqKit

private final class Box<T: Sendable>: @unchecked Sendable {
    private let lock: OSAllocatedUnfairLock<T>
    init(_ v: T) { lock = OSAllocatedUnfairLock(initialState: v) }
    var value: T { get { lock.withLock { $0 } } set { lock.withLock { $0 = newValue } } }
}

private func scope(org: String? = nil, view: AppView = .plans, showAll: Bool = false, generation: Int = 1) -> LoadGate.Scope {
    LoadGate.Scope(generation: generation, org: org, view: view, showAll: showAll)
}

@MainActor
@Suite(.timeLimit(.minutes(1))) struct PlansModelTests {
    private let stub = StubAPI()
    private let toasts = ToastCenter(duration: .seconds(60))
    private let current = Box(scope())

    private func makeModel() -> PlansModel {
        let current = current
        return PlansModel(api: stub, toasts: toasts, currentScope: { current.value })
    }

    @Test func readsGoldenAndKeepsSelection() async throws {
        let m = makeModel()
        let golden = try JSONDecoder.hcq.decode(PlansResponse.self, from: Golden.body("plans"))
        stub.plansHandler = { _, _ in .success(golden) }
        #expect(!m.loaded)
        await m.load(scope: scope())
        #expect(m.loaded)
        #expect(m.plans == golden.plans)
        #expect(m.selected == golden.plans[0])
        m.move(1)
        await m.load(scope: scope())
        #expect(m.selected == golden.plans[1])
        stub.plansHandler = { _, _ in .success(makePlansResponse([makePlanJSON("/p/z.md")])) }
        await m.load(scope: scope())
        #expect(m.selection == "/p/z.md")
    }

    @Test func failures() async {
        let m = makeModel()
        stub.plansHandler = { _, _ in .success(makePlansResponse([makePlanJSON()])) }
        await m.load(scope: scope())
        // 裏で読んでいるあいだの失敗は出さない（app.js:891）
        current.value = scope(view: .queue)
        stub.plansHandler = { _, _ in .failure(.transport("切れた")) }
        await m.load(scope: current.value)
        #expect(toasts.message == nil)
        #expect(m.plans.count == 1)
        current.value = scope()
        await m.load(scope: scope())
        #expect(toasts.message == "プランを読み込めない: つながらない: 切れた")

        stub.plansHandler = { _, _ in .failure(.notFound("使えない")) }
        await m.load(scope: scope())
        #expect(m.plans.isEmpty)
        #expect(m.selection == nil)
        #expect(m.loadError?.contains("使えない") == true)
    }

    // 表示を切り替えても、送り中の読み込みは使える。中身は表示で変わらない
    @Test func viewChangeKeepsInFlightResult() async {
        let m = makeModel()
        let entered = TestGate(), gate = TestGate()
        stub.plansHandler = { _, _ in
            await entered.open()
            await gate.wait()
            return .success(makePlansResponse([makePlanJSON("/a.md")]))
        }
        current.value = scope(view: .queue)
        let get = Task { await m.load(scope: scope(view: .queue)) }
        await entered.wait()
        current.value = scope(view: .plans)
        await gate.open()
        await get.value
        #expect(m.plans.map(\.path) == ["/a.md"])
    }

    // org・「終わったプランも表示」・再起動で範囲が変わったら、前の範囲で読んだ結果は使わない（設計 8.4 節）
    @Test(arguments: ["org", "showAll", "generation"])
    func staleScopeResultIsDropped(changed: String) async {
        let m = makeModel()
        let entered = TestGate(), gate = TestGate()
        let calls = Box(0)
        stub.plansHandler = { _, _ in
            calls.value += 1
            if calls.value > 1 { return .success(makePlansResponse([makePlanJSON("/new.md")])) }
            await entered.open()
            await gate.wait()
            return .success(makePlansResponse([makePlanJSON("/old.md")]))
        }
        let old = Task { await m.load(scope: scope()) }
        await entered.wait()
        switch changed {
        case "org": current.value = scope(org: "beta")
        case "showAll": current.value = scope(showAll: true)
        default: current.value = scope(generation: 2)
        }
        await m.load(scope: current.value)
        await gate.open()
        await old.value
        #expect(m.plans.map(\.path) == ["/new.md"])
    }
}
