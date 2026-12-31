import Foundation
import Testing
@testable import HcqKit

@Suite struct RequestLabelsTests {
    private let tokyo = TimeZone(identifier: "Asia/Tokyo")!
    /// 2026-11-12 09:05:07 JST
    private let now = Date(timeIntervalSince1970: 1_794_441_907)
    private let live: [String: Any] = ["address": "t1", "name": "acme-migrate", "state": "live", "status": "working"]
    private let rexLive: [String: Any] = [
        "address": "block:l", "name": "beta-logger", "state": "live",
        "rex": ["session": "beta", "tab": "beta-logger", "block": "block:l", "capture": "rex capture -s beta -w beta-logger --trim"],
    ]

    @Test func viewTags() {
        func tag(_ view: String) -> (text: String, style: TagStyle) {
            RequestLabels.viewTag(makeRequestView(extra: ["view": view, "view_label": "L"]))
        }
        #expect(tag("your-turn") == ("L", .accent))
        #expect(tag("stale") == ("L", .warn))
        #expect(tag("done") == ("L", .ok))
        #expect(tag("working") == ("L", .plain))
    }

    @Test func bars() {
        #expect(RequestLabels.bar(done: 1, total: 3) == "[###-----] 1/3")
        #expect(RequestLabels.bar(done: 0, total: 0) == "[--------] 0/0")
        #expect(RequestLabels.bar(done: 3, total: 3) == "[########] 3/3")
        #expect(RequestLabels.bar(done: 1, total: 16) == "[#-------] 1/16") // 0.5 は切り上げる（Math.round）
    }

    @Test func sinceUnits() {
        func since(_ s: TimeInterval) -> String { RequestLabels.since(now.addingTimeInterval(-s), now: now) }
        #expect(since(59) == "今")
        #expect(since(-30) == "今")
        #expect(since(60) == "1 分前")
        #expect(since(5 * 60) == "5 分前")
        #expect(since(3 * 3600 + 59 * 60) == "3 時間前")
        #expect(since(2 * 86400) == "2 日前")
    }

    @Test func timelineTimes() {
        func t(_ d: Date) -> String { RequestLabels.timelineTime(d, now: now, timeZone: tokyo) }
        #expect(t(now) == "09:05")
        // 10 時間前は、東京では前の日
        #expect(t(now.addingTimeInterval(-10 * 3600)) == "11/11 23:05")
        // 日付が同じでも、年が違えば今日ではない
        #expect(t(now.addingTimeInterval(-365 * 86400)) == "11/12 09:05")
    }

    @Test func timelineKinds() {
        let table = ["created": "作成", "note": "メモ", "notified": "知らせ", "item": "項目", "comment": "打ち返し",
                     "reply": "返事", "answer": "回答", "child": "子", "other": "other"]
        for (kind, text) in table { #expect(RequestLabels.timelineKind(kind) == text) }
    }

    @Test func timelineLimit() {
        func r(_ n: Int) -> RequestView {
            makeRequestView(extra: ["timeline": (0..<n).map { ["at": "2026-11-12T08:00:00+09:00", "kind": "note", "text": "\($0)"] }])
        }
        #expect(RequestLabels.timeline(r(12), expanded: false).map(\.text) == (0..<10).map(String.init))
        #expect(RequestLabels.timeline(r(12), expanded: true).count == 12)
        #expect(RequestLabels.timelineMore(r(12), expanded: false) == "ほか 2 件を表示")
        #expect(RequestLabels.timelineMore(r(12), expanded: true) == "古いものを隠す")
        #expect(RequestLabels.timelineMore(r(10), expanded: false) == nil)
    }

    @Test func childSummaries() {
        func text(_ extra: [String: Any]) -> String { RequestLabels.childSummary(makeRequestView(extra: extra)) }
        #expect(text([:]) == "子なし")
        #expect(text(["children_error": "x"]) == "子: hc から読めない")
        #expect(text(["children_error": "x", "children_from": "rex"]) == "子: Rex から読めない")
        #expect(text(["children": [live, ["address": "t2", "state": "live"]]]) == "acme-migrate working · t2 live")
        #expect(text(["children": [["address": "t2", "state": "exited", "status": "done"]]]) == "t2 exited（生きている子なし）")
    }

    @Test func childDetails() {
        #expect(RequestLabels.childLine(makeTerminal(["name": "n", "status": "idle", "title": "題", "cwd": "/w"])) == "n  idle  題  /w")
        #expect(RequestLabels.childLine(makeTerminal()) == "t1  live")

        func note(_ extra: [String: Any]) -> String? { RequestLabels.childrenNote(makeRequestView(extra: extra)) }
        #expect(note(["children_error": "読めない"]) == "（読めない）")
        #expect(note([:]) == "なし（子を起こすときに hc run --label hcq.req=r1 を付ける）")
        #expect(note(["children_from": "rex"]) == "なし（Rex で動く org の子は、hcq req child r1 --name <タブの名前> で紐づける）")
        #expect(note(["children": [live]]) == nil)
        #expect(note(["children": [rexLive], "children_from": "rex"]) == "Rex のセッション alpha のタブ（開くのは Rex.app で）")
    }

    @Test func attachCommands() {
        func command(_ children: [[String: Any]]) -> String? {
            RequestLabels.attachCommand(makeRequestView(extra: ["children": children]))
        }
        let dead: [String: Any] = ["address": "t0", "name": "dead", "state": "exited"]
        #expect(command([dead, live]) == "hc attach acme-migrate")
        #expect(command([["address": "t9", "state": "live"]]) == "hc attach t9")
        #expect(command([rexLive]) == "rex capture -s beta -w beta-logger --trim")
        #expect(command([dead]) == nil)
        #expect(command([]) == nil)
    }

    @Test func closeNotes() {
        func r(_ d: [String: Any]?, notice: String = "") -> RequestView {
            var extra: [String: Any] = ["notice": notice]
            if let d { extra["delivery"] = d }
            return makeRequestView(state: "done", extra: extra)
        }
        let undelivered = r(requestDelivery("undelivered", error: "boom"), notice: "undelivered")
        #expect(RequestLabels.closeNote(undelivered) == "閉じたことを司令塔に知らせられていない: boom（d で送り直す）")
        #expect(RequestLabels.closeNoteWarns(undelivered))
        #expect(RequestLabels.noticeTag(undelivered)?.text == "未配達")

        let delivered = r(requestDelivery("delivered"))
        #expect(RequestLabels.closeNote(delivered) == "閉じたことを司令塔（alpha）に知らせた")
        #expect(!RequestLabels.closeNoteWarns(delivered))
        #expect(RequestLabels.noticeTag(delivered) == nil)

        let unread = r(requestDelivery("pending", attempts: 3), notice: "unread")
        #expect(RequestLabels.closeNote(unread, timeZone: tokyo)
            == "閉じたことを司令塔に知らせたが、司令塔がまだ片付けていない（知らせ 3 回 · 最後は 9:05:07）")
        #expect(RequestLabels.closeNoteWarns(unread))
        #expect(RequestLabels.noticeTag(unread)?.text == "司令塔が未読")

        let queued = r(requestDelivery("pending", attempts: 0), notice: "queued")
        #expect(RequestLabels.closeNote(queued) == "閉じたことは、待ち受け（hcq wait）がこれから司令塔に知らせる")
        #expect(!RequestLabels.closeNoteWarns(queued))
        #expect(RequestLabels.noticeTag(queued)?.text == "知らせる前")

        #expect(RequestLabels.closeNote(r(nil)) == nil)
    }

    @Test func keyHints() {
        #expect(RequestLabels.keyHints(makeRequestView()) == ["x 閉じる（司令塔に知らせる）"])
        #expect(RequestLabels.keyHints(makeRequestView(extra: ["children": [live]]))
            == ["x 閉じる（司令塔に知らせる）", "y 子に入るコマンドをコピー"])
        #expect(RequestLabels.keyHints(makeRequestView(
            state: "done", extra: ["children": [rexLive], "children_from": "rex", "delivery": requestDelivery("undelivered")]))
            == ["d 送り直す", "y 子の画面を読むコマンド（rex capture）をコピー"])
        #expect(RequestLabels.keyHints(makeRequestView(state: "dropped")).isEmpty)
    }

    @Test func countsAndEmptyTexts() {
        let list = ["working", "done", "dropped", "waiting"].map { makeRequestView(state: $0) }
        #expect(RequestLabels.activeCount(list) == 2)

        #expect(RequestLabels.emptyText(enabled: false, isEmpty: true, org: "acme")
            == "acme は進行中の依頼を記録していない（requests ディレクトリが無い）")
        #expect(RequestLabels.emptyText(enabled: false, isEmpty: true, org: nil) == "進行中の依頼を記録している org が無い")
        #expect(RequestLabels.emptyText(enabled: true, isEmpty: true, org: nil) == "進行中の依頼は無い")
        #expect(RequestLabels.emptyText(enabled: true, isEmpty: false, org: nil) == nil)
    }

    @Test func childErrorNotes() {
        #expect(RequestLabels.childErrorNote(hcError: nil, rexError: nil) == "")
        #expect(RequestLabels.childErrorNote(hcError: "x", rexError: nil) == "子の状態: hc から読めない")
        #expect(RequestLabels.childErrorNote(hcError: "x", rexError: "y") == "子の状態: hc・Rex から読めない")
    }

    @Test func linkedItemTags() {
        #expect(RequestLabels.linkedItemTag(makeItem(turn: "user")) == ("あなたの番", .accent))
        #expect(RequestLabels.linkedItemTag(makeItem(turn: "agent")) == ("AI 対応中", .plain))
        #expect(RequestLabels.linkedItemTag(makeItem(status: "answered")) == ("answered", .plain))
    }

    @Test func closeConfirmation() {
        #expect(RequestLabels.closeConfirmation(makeRequestView()) == "依頼「t-r1」を閉じて、司令塔（alpha）に知らせますか")
    }
}
