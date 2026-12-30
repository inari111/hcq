import Testing
@testable import HcqKit

@Suite(.timeLimit(.minutes(1))) struct QueueGroupingTests {
    @Test func firstAppearanceOrder() {
        let a1 = makeItem(org: "alpha", id: "1", priority: "P1")
        let b2 = makeItem(org: "beta", id: "2", priority: "P2")
        let a3 = makeItem(org: "alpha", id: "3", priority: "P3")
        let groups = groupByOrg([a1, b2, a3])
        #expect(groups == [OrgGroup(org: "alpha", items: [a1, a3]), OrgGroup(org: "beta", items: [b2])])
    }

    @Test func emptyIsEmpty() {
        #expect(groupByOrg([]).isEmpty)
    }
}
