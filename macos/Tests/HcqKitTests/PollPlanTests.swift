import Testing
@testable import HcqKit

@Suite(.timeLimit(.minutes(1))) struct PollPlanTests {
    @Test func queueEveryThreeSeconds() {
        #expect(PollPlan.due(at: 3, view: .queue) == [.items])
        #expect(PollPlan.due(at: 1, view: .queue).isEmpty)
    }

    @Test func requestsEveryTenSecondsOutsideBoard() {
        let d = PollPlan.due(at: 10, view: .queue)
        #expect(d.contains(.requests))
        #expect(!d.contains(.board))
    }

    @Test func everythingAtThirty() {
        #expect(PollPlan.due(at: 30, view: .queue) == [.items, .requests, .board, .plans])
    }

    @Test func boardEveryTenSecondsOnBoard() {
        let d = PollPlan.due(at: 10, view: .board)
        #expect(d.contains(.board))
        #expect(!d.contains(.requests))
        #expect(PollPlan.due(at: 30, view: .board).isSuperset(of: [.board, .requests, .plans]))
    }

    @Test func plansOnlyAtThirty() {
        #expect(!PollPlan.due(at: 10, view: .plans).contains(.plans))
        #expect(PollPlan.due(at: 30, view: .plans).contains(.plans))
    }
}
