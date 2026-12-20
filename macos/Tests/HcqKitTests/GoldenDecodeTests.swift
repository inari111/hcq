import Foundation
import Testing
@testable import HcqKit

@Suite struct GoldenDecodeTests {
    private func decode<T: Decodable>(_ type: T.Type, _ name: String) throws -> T {
        try JSONDecoder.hcq.decode(type, from: Golden.body(name))
    }

    @Test func itemsResponses() throws {
        for name in ["items", "items_all", "items_org"] {
            _ = try decode(ItemsResponse.self, name)
        }
        let all = try decode(ItemsResponse.self, "items_all")
        let states = Set(all.items.compactMap { $0.delivery?.state })
        #expect(states.contains("undelivered"))
        #expect(states.contains("no-target"))
        let notices = Set(all.items.map(\.notice))
        #expect(notices.contains("unread"))
        #expect(notices.contains("queued"))
    }

    @Test func itemDetailDecision() throws {
        let d = try decode(ItemDetail.self, "item_detail")
        #expect(d.options.filter(\.recommended).count == 1)
        #expect(d.primaryAction.isEmpty)
        #expect(d.key == ItemKey(org: d.org, id: d.id))
    }

    @Test func itemDetailAction() throws {
        let d = try decode(ItemDetail.self, "item_detail_action")
        #expect(d.primaryAction == "done")
        #expect(!d.primaryAction.isEmpty)
    }

    @Test func itemRoutes() throws {
        for name in ["answer", "brain", "reply", "snooze", "redeliver_item"] {
            _ = try decode(Item.self, name)
        }
        let brain = try decode(Item.self, "brain")
        #expect(brain.brain)
        let reply = try decode(Item.self, "reply")
        #expect(!reply.brain)
        #expect(reply.thread.count == 1)
        let snooze = try decode(Item.self, "snooze")
        #expect(snooze.snoozeUntil != nil)
    }

    @Test func requestRoutes() throws {
        for name in ["request_close", "request_redeliver"] {
            let r = try decode(Request.self, name)
            #expect(r.delivery?.state == "delivered")
            #expect(r.delivery?.to == "acme")
        }
        let r = try decode(RequestsResponse.self, "requests")
        #expect(r.enabled)
        #expect(!r.requests.isEmpty)
        #expect(r.requests[0].children.first?.address == "t1")
        #expect(r.requests[0].planProgress?.total == 2)
        #expect(r.unlinked.first?.name == "acme-forgot")
    }

    @Test func plans() throws {
        let p = try decode(PlansResponse.self, "plans")
        #expect(!p.plans.isEmpty)
    }

    @Test func board() throws {
        let b = try decode(BoardResponse.self, "board")
        #expect(b.cards.contains { $0.folded })
        let card = try #require(b.cards.first { $0.request != nil })
        let terminals: [Terminal] = try #require(card.request).children
        let children: [BoardChild] = card.children
        #expect(!terminals.isEmpty)
        #expect(!children.isEmpty)
        #expect(b.cards.contains { !$0.folded })
    }

    @Test func errorGoldenStatus() throws {
        #expect(try Golden.status("error_403_token") == 403)
        #expect(try Golden.status("error_404_queue") == 404)
        #expect(try Golden.status("error_409_answered") == 409)
    }
}
