import Foundation
import Testing
@testable import HcqKit

@Suite(.timeLimit(.minutes(1))) struct ItemLabelsTests {
    @Test func undeliveredTag() {
        let it = makeItem(delivery: ("undelivered", "boom", 1))
        #expect(ItemLabels.deliveryTag(it) == "未配達")
    }

    @Test func deliveredTagAndNoDelivery() {
        #expect(ItemLabels.deliveryTag(makeItem(delivery: ("delivered", "", 1))) == "配達済み")
        #expect(ItemLabels.deliveryTag(makeItem()) == nil)
        // delivery が無い項目は、notice があっても印を出さない（app.js:164）
        #expect(ItemLabels.deliveryTag(makeItem(notice: "unread")) == nil)
    }

    @Test func noticeTags() {
        #expect(ItemLabels.deliveryTag(makeItem(notice: "unread", delivery: ("pending", "", 2))) == "司令塔が未読")
        #expect(ItemLabels.deliveryTag(makeItem(notice: "queued", delivery: ("pending", "", 0))) == "知らせる前")
        #expect(ItemLabels.deliveryTag(makeItem(notice: "", delivery: ("pending", "", 0))) == nil)
    }

    @Test func deliveryNotes() {
        let utc = TimeZone(identifier: "UTC")!
        #expect(ItemLabels.deliveryNote(makeItem(delivery: ("undelivered", "boom", 1)))
            == "届いていない: boom（d で送り直す）")
        #expect(ItemLabels.deliveryNote(makeItem(notice: "unread", delivery: ("pending", "", 3)), timeZone: utc)
            == "司令塔に知らせたが、まだ読まれていない（知らせ 3 回 · 最後は 0:05:07）")
        #expect(ItemLabels.deliveryNote(makeItem(notice: "queued", delivery: ("pending", "", 0)))
            == "司令塔には、待ち受け（hcq wait）がこれから知らせる")
        #expect(ItemLabels.deliveryNote(makeItem()) == nil)
    }

    @Test func changedNamesUsesTable() {
        #expect(ItemLabels.changedNames(["summary", "options"]) == "（要約・選択肢を直した）")
        #expect(ItemLabels.changedNames(["recommend", "body", "evidence", "links"])
            == "（推奨・本文・証跡・リンクを直した）")
        #expect(ItemLabels.changedNames(["unknown"]) == "（unknownを直した）")
        #expect(ItemLabels.changedNames([]) == "")
    }

    @Test func keyHintsForOpenDecision() {
        let d = makeDetail(primaryAction: "approve", negativeAction: "reject")
        #expect(ItemLabels.keyHints(d) == ["1〜9 選ぶ", "a approve", "r reject", "m AI に返す", "c コメント", "s 後回し"])
    }

    @Test func keyHintsOmitMissing() {
        let d = makeDetail(type: "report")
        #expect(ItemLabels.keyHints(d) == ["m AI に返す", "c コメント", "s 後回し"])
        #expect(ItemLabels.keyHints(makeDetail(status: "answered", primaryAction: "ack")).isEmpty)
    }

    @Test func queueCount() {
        let items = [makeItem(id: "1", turn: "user"), makeItem(id: "2", turn: "agent"),
                     makeItem(id: "3", turn: "user"), makeItem(id: "4")]
        let n = ItemLabels.queueCount(items)
        #expect(n.yours == 2 && n.agent == 1)
    }
}
