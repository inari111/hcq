import Foundation
import Testing
@testable import HcqKit

@Suite(.timeLimit(.minutes(1))) struct GoldenDecodeTests {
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
        let card = try #require(b.cards.first { $0.request?.children.isEmpty == false })
        let terminals: [Terminal] = try #require(card.request).children
        let children: [BoardChild] = card.children
        #expect(!terminals.isEmpty)
        #expect(!children.isEmpty)
        #expect(b.cards.contains { !$0.folded })
        let item = try #require(b.cards.first { $0.title == "記事 API の移行方式" })
        #expect(item.requestTitle == "記事 API の移行")
        #expect(item.summary == "旧 API の利用者は 3 社")
        #expect(item.update == "要約を直した")
        let asking = try #require(b.crew.first)
        #expect(asking.name == "beta-ask")
        #expect(asking.stopReason == "質問への答えを待っている")
        #expect(asking.activity == "どちらの形式にしますか")
        let progress = try #require(b.progress.first { $0.title == "記事 API の移行" })
        #expect(progress.answered == 0)
        #expect(progress.items == 1)
        #expect(progress.planDone == 1)
        #expect(progress.planTotal == 2)
        #expect(progress.planNext == "段階 2 両方に書く")
    }

    // Rex で動く org の応答の形。キーの綴りが変わると、ここで読めなくなる
    @Test func rexOrgRequestsAndBoard() throws {
        let r = try decode(RequestsResponse.self, "requests")
        let view = try #require(r.requests.first { $0.org == "beta" && $0.title == "ログ基盤の整理" })
        #expect(view.childrenFrom == "rex")
        #expect(view.childrenError.isEmpty)
        #expect(!view.linkedChildren.isEmpty)
        let child = try #require(view.children.first)
        #expect(child.name == "beta-logger")
        #expect(child.status == "working")
        #expect(child.statusMS == 1_794_441_480_000)
        let rex = try #require(child.rex)
        #expect(rex.session == "beta")
        #expect(rex.tab == "beta-logger")
        #expect(rex.block == "block:l")
        #expect(rex.capture == "rex capture -s beta -w beta-logger --trim")
        #expect(r.unlinked.contains { $0.rex?.tab == "beta-forgot" })
        #expect(r.rexError.isEmpty)

        let b = try decode(BoardResponse.self, "board")
        let card = try #require(b.cards.first { $0.org == "beta" && $0.title == "ログ基盤の整理" })
        let boardChild = try #require(card.children.first)
        #expect(boardChild.name == "beta-logger")
        #expect(boardChild.statusAt != nil)
        #expect(boardChild.statusAt == Date(timeIntervalSince1970: 1_794_441_480))
        #expect(b.cards.contains { $0.dropped })
        #expect(card.waiting.contains { $0.snoozed })
    }

    @Test func rexErrorScene() throws {
        let r = try decode(RequestsResponse.self, "requests_rex_error")
        #expect(r.rexError == "サーバーにつながらない")
        let view = try #require(r.requests.first)
        #expect(view.childrenFrom == "rex")
        #expect(view.childrenError == "Rex から読めない: サーバーにつながらない")
        #expect(!view.linkedChildren.isEmpty)
        #expect(view.children.isEmpty)

        let b = try decode(BoardResponse.self, "board_rex_error")
        #expect(b.childErrors["beta"]?.contains("サーバーにつながらない") == true)
        let card = try #require(b.cards.first)
        #expect(card.request?.childrenError == "Rex から読めない: サーバーにつながらない")
    }

    @Test func errorGoldenStatus() throws {
        #expect(try Golden.status("error_403_token") == 403)
        #expect(try Golden.status("error_404_queue") == 404)
        #expect(try Golden.status("error_409_answered") == 409)
    }
}
