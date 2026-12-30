import Foundation
@testable import HcqKit

/// 最小の JSON を JSONDecoder.hcq で読んで、Item / ItemDetail を作る。
/// 本番の型に、テスト用の init を足さないため。書かなかった欄は、読み込みの既定の値になる。
func makeItemJSON(
    org: String = "alpha", id: String = "i1", priority: String = "P1", type: String = "decision",
    status: String = "open", turn: String? = nil, notice: String? = nil,
    delivery: (state: String, error: String, attempts: Int)? = nil,
    options: [String] = [], evidence: [String] = [], copy: String? = nil,
    extra: [String: Any] = [:]
) -> [String: Any] {
    var j: [String: Any] = [
        "id": id, "org": org, "type": type, "priority": priority, "area": "web",
        "from": "agent", "title": "t-\(id)", "created_at": "2026-11-12T09:00:00+09:00",
        "status": status,
    ]
    if let turn { j["turn"] = turn }
    if let notice { j["notice"] = notice }
    if let delivery {
        j["delivery"] = ["state": delivery.state, "error": delivery.error,
                         "attempts": delivery.attempts, "at": "2026-11-12T09:05:07+09:00"] as [String: Any]
    }
    if !options.isEmpty { j["options"] = options.map { ["key": $0, "label": $0] } }
    if !evidence.isEmpty { j["evidence"] = evidence }
    if let copy { j["copy"] = copy }
    for (k, v) in extra { j[k] = v }
    return j
}

private func decode<T: Decodable>(_ type: T.Type, _ json: [String: Any]) -> T {
    let data = try! JSONSerialization.data(withJSONObject: json)
    return try! JSONDecoder.hcq.decode(T.self, from: data)
}

func makeItem(
    org: String = "alpha", id: String = "i1", priority: String = "P1", type: String = "decision",
    status: String = "open", turn: String? = nil, notice: String? = nil,
    delivery: (state: String, error: String, attempts: Int)? = nil,
    options: [String] = [], evidence: [String] = [], copy: String? = nil,
    extra: [String: Any] = [:]
) -> Item {
    decode(Item.self, makeItemJSON(
        org: org, id: id, priority: priority, type: type, status: status, turn: turn,
        notice: notice, delivery: delivery, options: options, evidence: evidence, copy: copy, extra: extra))
}

func makeDetail(
    org: String = "alpha", id: String = "i1", priority: String = "P1", type: String = "decision",
    status: String = "open", turn: String? = nil, notice: String? = nil,
    delivery: (state: String, error: String, attempts: Int)? = nil,
    options: [String] = [], evidence: [String] = [], copy: String? = nil,
    primaryAction: String = "", negativeAction: String = "",
    extra: [String: Any] = [:]
) -> ItemDetail {
    var j = makeItemJSON(
        org: org, id: id, priority: priority, type: type, status: status, turn: turn,
        notice: notice, delivery: delivery, options: options, evidence: evidence, copy: copy, extra: extra)
    if !primaryAction.isEmpty { j["primary_action"] = primaryAction }
    if !negativeAction.isEmpty { j["negative_action"] = negativeAction }
    return decode(ItemDetail.self, j)
}

/// GET /api/items の応答を、最小の JSON から作る。
func makeItemsResponse(
    jsons: [[String: Any]], orgs: [String] = ["alpha"], queueOrgs: [String]? = nil, waitStopped: [String] = []
) -> ItemsResponse {
    decode(ItemsResponse.self, [
        "items": jsons, "orgs": orgs, "queue_orgs": queueOrgs ?? orgs,
        "wait_stopped": waitStopped, "now": "2026-11-12T09:00:00+09:00",
    ])
}
