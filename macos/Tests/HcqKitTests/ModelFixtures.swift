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

/// 依頼の delivery。at は 2026-11-12 09:05:07（JST）。
func requestDelivery(_ state: String, error: String = "", attempts: Int = 1) -> [String: Any] {
    ["to": "alpha", "state": state, "error": error, "attempts": attempts, "at": "2026-11-12T09:05:07+09:00"]
}

func makeRequestJSON(
    org: String = "alpha", id: String = "r1", state: String = "working", extra: [String: Any] = [:]
) -> [String: Any] {
    var j: [String: Any] = [
        "id": id, "org": org, "title": "t-\(id)", "state": state, "view": "working", "view_label": "作業中",
        "created_at": "2026-11-12T08:00:00+09:00", "updated_at": "2026-11-12T09:00:00+09:00",
        "children": [] as [Any], "children_from": "hc", "linked_items": [] as [Any],
    ]
    for (k, v) in extra { j[k] = v }
    return j
}

func makeRequestView(
    org: String = "alpha", id: String = "r1", state: String = "working", extra: [String: Any] = [:]
) -> RequestView {
    decode(RequestView.self, makeRequestJSON(org: org, id: id, state: state, extra: extra))
}

/// POST（閉じる・知らせ直す）の素の応答。
func makeRequest(org: String = "alpha", id: String = "r1", delivery: [String: Any]? = nil) -> Request {
    decode(Request.self, makeRequestJSON(org: org, id: id, state: "done", extra: delivery.map { ["delivery": $0] } ?? [:]))
}

func makeRequestsResponse(_ jsons: [[String: Any]], extra: [String: Any] = [:]) -> RequestsResponse {
    var j: [String: Any] = ["requests": jsons, "unlinked": [] as [Any], "enabled": true]
    for (k, v) in extra { j[k] = v }
    return decode(RequestsResponse.self, j)
}

func makeTerminal(_ extra: [String: Any] = [:]) -> Terminal {
    var j: [String: Any] = ["address": "t1", "state": "live"]
    for (k, v) in extra { j[k] = v }
    return decode(Terminal.self, j)
}

func makePlanJSON(_ path: String = "/p/a.md", _ extra: [String: Any] = [:]) -> [String: Any] {
    var j: [String: Any] = [
        "org": "alpha", "path": path, "repo": "web", "folder": "f", "name": "n", "has_todo": true, "done": 1, "total": 3,
    ]
    for (k, v) in extra { j[k] = v }
    return j
}

func makePlan(_ path: String = "/p/a.md", _ extra: [String: Any] = [:]) -> PlanView {
    decode(PlanView.self, makePlanJSON(path, extra))
}

func makePlansResponse(_ jsons: [[String: Any]]) -> PlansResponse {
    decode(PlansResponse.self, ["plans": jsons])
}

/// ボードのカード。kind が request なら、同じ org と id の依頼を付ける。`request` は、その依頼の JSON に足す欄。
func makeCardJSON(
    _ id: String, kind: String = "request", org: String = "alpha", column: String = "working", folded: Bool = false,
    state: String = "working", request: [String: Any] = [:], extra: [String: Any] = [:]
) -> [String: Any] {
    var j: [String: Any] = ["kind": kind, "org": org, "id": id, "title": "t-\(id)", "column": column, "folded": folded]
    if kind == "request" { j["request"] = makeRequestJSON(org: org, id: id, state: state, extra: request) }
    for (k, v) in extra { j[k] = v }
    return j
}

func makeBoardResponse(
    _ jsons: [[String: Any]], crew: [[String: Any]] = [], progress: [[String: Any]] = [],
    hiddenDone: Int = 0, childErrors: [String: String] = [:]
) -> BoardResponse {
    decode(BoardResponse.self, [
        "cards": jsons, "crew": crew, "progress": progress, "hidden_done": hiddenDone, "child_errors": childErrors,
    ])
}

func makeCard(
    _ id: String, kind: String = "request", org: String = "alpha", column: String = "working", folded: Bool = false,
    state: String = "working", request: [String: Any] = [:], extra: [String: Any] = [:]
) -> BoardCard {
    makeBoardResponse([makeCardJSON(id, kind: kind, org: org, column: column, folded: folded, state: state, request: request, extra: extra)]).cards[0]
}
