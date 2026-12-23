import Testing
@testable import HcqKit

@Suite(.timeLimit(.minutes(1))) struct LoadGateTests {
    let a = ItemKey(org: "o", id: "a"), b = ItemKey(org: "o", id: "b")
    let scope = LoadGate.Scope(generation: 1, org: nil, view: .queue, showAll: false)

    // #expect の中では mutating な呼び出しができないので、結果を先に取る
    func begun(_ g: inout LoadGate, _ r: LoadGate.Resource, _ s: LoadGate.Scope) throws -> LoadGate.Ticket {
        let t = g.begin(r, scope: s)
        return try #require(t)
    }
    func canFinish(_ g: inout LoadGate, _ t: LoadGate.Ticket, _ s: LoadGate.Scope) -> Bool {
        g.finish(t, current: s)
    }
    func began(_ g: inout LoadGate, _ r: LoadGate.Resource) -> Bool {
        g.begin(r, scope: scope) != nil
    }

    @Test func acceptsWhenNothingChanged() throws {
        var g = LoadGate()
        let t = try begun(&g, .detail(a), scope)
        #expect(canFinish(&g, t, scope))
    }

    @Test func delayedResponseIsDiscarded() throws {
        var g = LoadGate()
        let t = try begun(&g, .detail(a), scope)
        var changed = scope
        changed.org = "beta"
        #expect(!canFinish(&g, t, changed))
    }

    @Test func viewAndShowAllChangesAreDiscarded() throws {
        var g = LoadGate()
        let t = try begun(&g, .items, scope)
        var changed = scope
        changed.showAll = true
        #expect(!canFinish(&g, t, changed))
        let u = try begun(&g, .items, scope)
        changed = scope
        changed.view = .board
        #expect(!canFinish(&g, u, changed))
    }

    @Test func abaIsDiscarded() throws {
        var g = LoadGate()
        let t1 = try begun(&g, .detail(a), scope)
        _ = try begun(&g, .detail(b), scope)
        let t2 = try begun(&g, .detail(a), scope)
        #expect(!canFinish(&g, t1, scope))
        #expect(canFinish(&g, t2, scope))
    }

    @Test func postInvalidatesGet() throws {
        var g = LoadGate()
        let t = try begun(&g, .detail(a), scope)
        g.invalidate(.detail(a))
        #expect(!canFinish(&g, t, scope))
        // 無効にしたあとは、新しく読める
        #expect(began(&g, .detail(a)))
    }

    @Test func invalidateOtherItemKeepsTicket() throws {
        var g = LoadGate()
        let t = try begun(&g, .detail(a), scope)
        g.invalidate(.detail(b))
        #expect(canFinish(&g, t, scope))
    }

    @Test func oldGenerationIsDiscarded() throws {
        var g = LoadGate()
        let old = LoadGate.Scope(generation: 1, org: nil, view: .queue, showAll: false)
        let t = try begun(&g, .items, old)
        var now = old
        now.generation = 2
        #expect(!canFinish(&g, t, now))
    }

    @Test func inFlightSkips() throws {
        var g = LoadGate()
        let t = try begun(&g, .items, scope)
        #expect(!began(&g, .items))
        #expect(canFinish(&g, t, scope))
        #expect(began(&g, .items))
    }

    @Test func differentScopeGetsNewTicket() throws {
        var g = LoadGate()
        var beta = scope
        beta.org = "beta"
        let old = try begun(&g, .items, scope)
        let new = try begun(&g, .items, beta)
        #expect(!canFinish(&g, old, beta))
        #expect(canFinish(&g, new, beta))
        // 同じ範囲で重ねて呼ぶと、今までどおり nil
        let first = try begun(&g, .items, beta)
        let second = g.begin(.items, scope: beta)
        #expect(second == nil)
        #expect(canFinish(&g, first, beta))
    }

    @Test func differentResourcesDoNotBlockEachOther() {
        var g = LoadGate()
        #expect(began(&g, .items))
        #expect(began(&g, .requests))
        #expect(began(&g, .plans))
        #expect(began(&g, .board))
        #expect(began(&g, .detail(a)))
    }

    @Test func staleFinishDoesNotFreeNewerRequest() throws {
        var g = LoadGate()
        let t1 = try begun(&g, .detail(a), scope)
        _ = try begun(&g, .detail(b), scope)
        #expect(!canFinish(&g, t1, scope))
        // b はまだ送り中なので、重ねない
        #expect(!began(&g, .detail(b)))
    }

    @Test func appViewRawValues() {
        #expect(AppView.allCases.map(\.rawValue) == ["queue", "requests", "plans", "board"])
    }
}
