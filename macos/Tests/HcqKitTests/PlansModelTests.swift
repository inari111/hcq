import Foundation
import os
import Testing
@testable import HcqKit

private final class Box<T: Sendable>: @unchecked Sendable {
    private let lock: OSAllocatedUnfairLock<T>
    init(_ v: T) { lock = OSAllocatedUnfairLock(initialState: v) }
    var value: T { get { lock.withLock { $0 } } set { lock.withLock { $0 = newValue } } }
}

private func scope(org: String? = nil, view: AppView = .plans) -> LoadGate.Scope {
    LoadGate.Scope(generation: 1, org: org, view: view, showAll: false)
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

    @Test func staleOrgResultIsDropped() async {
        let m = makeModel()
        let entered = TestGate(), gate = TestGate()
        stub.plansHandler = { org, _ in
            if org == "beta" { return .success(makePlansResponse([makePlanJSON("/new.md")])) }
            await entered.open()
            await gate.wait()
            return .success(makePlansResponse([makePlanJSON("/old.md")]))
        }
        let old = Task { await m.load(scope: scope()) }
        await entered.wait()
        current.value = scope(org: "beta")
        await m.load(scope: current.value)
        await gate.open()
        await old.value
        #expect(m.plans.map(\.path) == ["/new.md"])
    }
}
